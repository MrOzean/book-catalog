package covers

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/content"
	"bookcatalog/internal/imgconvert"
	"bookcatalog/internal/iolimit"
)

// maxCoverBytes ограничивает размер одной обложки (защита от повреждённых
// метаданных и деформации архивов).
const maxCoverBytes = 32 << 20

// SourceStore — доступ к источнику обложки (CoverSource каталога).
type SourceStore interface {
	GetCoverSource(ctx context.Context, fileID uuid.UUID) (catalog.CoverSource, error)
}

// FileOpener — открытие потока книги (content.Service).
type FileOpener interface {
	OpenFile(ctx context.Context, fileID uuid.UUID, format string) (content.File, error)
}

// ComicOpener — извлечение обложки из первой страницы комикс-архива.
type ComicOpener interface {
	ReadComicCover(ctx context.Context, fileID uuid.UUID) (content.Cover, error)
}

// Service — выдача обложек с дисковым кэшем и singleflight-дедупликацией.
type Service struct {
	sources  SourceStore
	files    FileOpener
	cacheDir string
	logger   *slog.Logger
	group    singleflight.Group
	// limiter ограничивает параллелизм распаковок (общий с сервисом
	// ресурсов): на медленном диске очередь ожидания слота деградирует
	// предсказуемо, а не превращает каждый запрос в минутное висение.
	limiter *iolimit.Limiter
	// extractTimeout ограничивает одно извлечение; <= 0 — без ограничения.
	extractTimeout time.Duration
}

// NewService создаёт сервис обложек; logger логгирует промахи кэша,
// fallback'и и проблемы записи кэша (используется как есть, nil не ожидается).
func NewService(
	sources SourceStore,
	files FileOpener,
	cacheDir string,
	logger *slog.Logger,
	limiter *iolimit.Limiter,
	extractTimeout time.Duration,
) *Service {
	return &Service{
		sources:        sources,
		files:          files,
		cacheDir:       cacheDir,
		logger:         logger,
		limiter:        limiter,
		extractTimeout: extractTimeout,
	}
}

// Cover возвращает обложку media-файла. Горячий путь — дисковый кэш;
// промахи объединяются singleflight'ом, чтобы один файл не распаковывался
// параллельно несколько раз. Ожидание результата привязано к контексту
// запроса: при быстрой навигации по каталогу клиент уходит раньше, чем
// книга распакуется, — HTTP-горутина освобождается сразу, а рабочий поток
// singleflight дорабатывает и публикует кэш для следующих запросов.
func (service *Service) Cover(ctx context.Context, fileID uuid.UUID) (content.Cover, error) {
	if cached, ok := service.readCache(fileID); ok {
		if cached.Data == nil {
			// Негативный маркер: обложки нет, распаковку не повторяем.
			return content.Cover{}, ErrNotFound
		}
		return cached, nil
	}
	// Промах кэша: логгируем на Debug с причиной извлечения. Повторная
	// проверка внутри singleflight закрывает гонку «кэш появился, пока
	// ждали своей очереди».
	service.logger.Debug("cover cache miss, extracting", "file_id", fileID)
	result := service.group.DoChan(fileID.String(), func() (any, error) {
		if cached, ok := service.readCache(fileID); ok {
			if cached.Data == nil {
				return nil, ErrNotFound
			}
			return cached, nil
		}
		// Извлечение оторвано от контекста запроса: ушедший клиент не
		// прерывает работу (кэш прогревается для следующих запросов),
		// но она ограничена таймаутом и слотом лимитера.
		workCtx := context.WithoutCancel(ctx)
		if service.extractTimeout > 0 {
			var cancel context.CancelFunc
			workCtx, cancel = context.WithTimeout(workCtx, service.extractTimeout)
			defer cancel()
		}
		release, err := service.limiter.Acquire(workCtx)
		if err != nil {
			service.logger.Debug("cover extraction slot wait aborted", "file_id", fileID, "error", err)
			return nil, err
		}
		defer release()
		return service.extractAndCache(workCtx, fileID)
	})
	select {
	case value := <-result:
		if value.Err != nil {
			return content.Cover{}, value.Err
		}
		return value.Val.(content.Cover), nil
	case <-ctx.Done():
		return content.Cover{}, ctx.Err()
	}
}

// extractAndCache — тело промаха кэша: внешняя обложка (covers/<архив>.zip)
// по приоритету дешевле встроенной, поэтому пробуется первой; результат
// публикуется в кэш. Ошибки кэша не прерывают выдачу обложки.
func (service *Service) extractAndCache(ctx context.Context, fileID uuid.UUID) (content.Cover, error) {
	source, err := service.sources.GetCoverSource(ctx, fileID)
	if err != nil {
		return content.Cover{}, err
	}
	if source.Availability == "missing" {
		return content.Cover{}, fmt.Errorf("%w: %s", content.ErrFileUnavailable, source.SourceItemKey)
	}

	cover, cacheMtime, err := service.externalCover(source)
	if err != nil {
		return content.Cover{}, err
	}
	if cover.Data == nil {
		// Fallback: внешней обложки нет — пробуем встроенную в книгу.
		service.logger.Warn(
			"external cover missing, trying embedded",
			"file_id", fileID,
			"path", source.ArchivePath,
			"entry", source.InnerPath,
		)
		cover, cacheMtime, err = service.embeddedCover(ctx, fileID, source)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				// Обложки нет ни внешней, ни встроенной: 404 уйдёт
				// вызывающему, здесь оставляем диагностический след.
				service.logger.Warn("cover not found", "file_id", fileID, "format", source.Format)
				// Негативный кэш: браузер перезапрашивает 204-ответы
				// волнами (keep-alive, SPA-навигация не рвёт соединение),
				// и без маркера каждая волна заново распаковывает книгу.
				service.writeNegativeCache(fileID, source.Mtime)
			}
			return content.Cover{}, err
		}
	}

	if err := service.writeCache(fileID, cacheMtime, cover); err != nil {
		// Кэш не обязателен: отдаём обложку, логируем проблему.
		service.logger.Warn("write cover cache failed, serving without cache", "file_id", fileID, "error", err)
	}
	return cover, nil
}

// externalCover ищет обложку в sidecar-ZIP библиотеки — формат
// FLibrary/Heimdall, используемый реальными коллекциями (Flibusta, Traum):
//
//	covers/<имя-книжного-архива>.zip
//	    <FILE>            — обложка (внутренний путь книги без расширения)
//
// Папка images/ той же структуры содержит внешние иллюстрации вида
// <ключ>/<n> и для обложек не используется.
// Возвращает пустую обложку без ошибки, если ZIP или запись отсутствуют —
// тогда пробуем встроенную обложку книги.
func (service *Service) externalCover(source catalog.CoverSource) (content.Cover, time.Time, error) {
	if source.CoversPath == "" || source.ArchivePath == "" {
		return content.Cover{}, time.Time{}, nil
	}
	coversDir := source.CoversPath
	if !filepath.IsAbs(coversDir) {
		joined, err := safeJoin(source.RootPath, coversDir)
		if err != nil {
			return content.Cover{}, time.Time{}, err
		}
		coversDir = joined
	}

	archiveBase := strings.TrimSuffix(path.Base(filepath.ToSlash(source.ArchivePath)), path.Ext(source.ArchivePath))
	coverZipPath := filepath.Join(coversDir, archiveBase+".zip")
	info, err := os.Stat(coverZipPath)
	if err != nil || info.IsDir() {
		return content.Cover{}, time.Time{}, nil
	}

	entryName := strings.TrimSuffix(source.InnerPath, "."+source.Format)
	if entryName == "" || entryName == source.InnerPath {
		return content.Cover{}, time.Time{}, nil
	}

	archive, err := archives.Open(coverZipPath)
	if err != nil {
		service.logger.Warn("open cover archive failed, trying embedded cover", "path", coverZipPath, "error", err)
		return content.Cover{}, time.Time{}, nil
	}
	defer archive.Close()

	if !archiveHasEntry(archive, entryName) {
		service.logger.Debug("external cover entry missing", "path", coverZipPath, "entry", entryName)
		return content.Cover{}, time.Time{}, nil
	}
	entry, err := archive.OpenEntry(entryName)
	if err != nil {
		service.logger.Warn("open cover entry failed, trying embedded cover", "path", coverZipPath, "entry", entryName, "error", err)
		return content.Cover{}, time.Time{}, nil
	}
	defer entry.Close()
	data, err := io.ReadAll(io.LimitReader(entry, maxCoverBytes+1))
	if err != nil {
		return content.Cover{}, time.Time{}, fmt.Errorf("read cover %q from %q: %w", entryName, coverZipPath, err)
	}
	if int64(len(data)) > maxCoverBytes {
		return content.Cover{}, time.Time{}, fmt.Errorf("cover %q exceeds %d bytes", entryName, maxCoverBytes)
	}
	// Внешние обложки коллекций могут лежать в JPEG XL (зеркала пережимают
	// их с сохранением имён .jpg): транскодируем в JPEG, иначе браузер
	// не отрисует. Не изображение (посторонняя запись) — промах, идём
	// дальше по цепочке (встроенная обложка).
	converted, contentType, ok := normalizeCoverData(data)
	if !ok {
		service.logger.Debug("external cover is not an image, trying embedded",
			"path", coverZipPath, "entry", entryName)
		return content.Cover{}, time.Time{}, nil
	}
	return content.Cover{Data: converted, ContentType: contentType}, info.ModTime().UTC(), nil
}

// archiveHasEntry проверяет наличие записи в архиве по очищенному пути.
func archiveHasEntry(archive archives.Archive, name string) bool {
	cleaned := path.Clean(name)
	for _, entry := range archive.Entries() {
		if entry.Name == cleaned && !entry.IsDir {
			return true
		}
	}
	return false
}

// embeddedCover извлекает обложку из самой книги. Для EPUB нужен
// io.ReaderAt: обычные файлы открываются напрямую, записи архивов
// сначала сбрасываются во временный файл, чтобы не держать книгу
// целиком в памяти.
func (service *Service) embeddedCover(
	ctx context.Context,
	fileID uuid.UUID,
	source catalog.CoverSource,
) (content.Cover, time.Time, error) {
	if comics.IsComicArchiveFormat(source.Format) {
		opener, ok := service.files.(ComicOpener)
		if !ok {
			return content.Cover{}, time.Time{}, ErrNotFound
		}
		cover, err := opener.ReadComicCover(ctx, fileID)
		return cover, source.Mtime, err
	}
	if source.Format != "fb2" && source.Format != "epub" {
		return content.Cover{}, time.Time{}, ErrNotFound
	}
	opened, err := service.files.OpenFile(ctx, fileID, source.Format)
	if err != nil {
		return content.Cover{}, time.Time{}, err
	}
	defer opened.Reader.Close()

	var data []byte
	var contentType string
	if source.Format == "fb2" {
		// Лимит потока в 8 раз выше лимита обложки: FB2 оборачивает
		// картинку в base64 (~4/3 размера) плюс XML-разметка вокруг;
		// сама ExtractFB2 обрежет результат по maxCoverBytes.
		data, contentType, err = ExtractFB2(io.LimitReader(opened.Reader, maxCoverBytes*8), maxCoverBytes)
		if err != nil {
			return content.Cover{}, time.Time{}, err
		}
	} else {
		readerAt, size, spoolErr := service.epubReaderAt(opened)
		if spoolErr != nil {
			return content.Cover{}, time.Time{}, spoolErr
		}
		archive, err := zip.NewReader(readerAt, size)
		if err != nil {
			return content.Cover{}, time.Time{}, fmt.Errorf("open EPUB: %w", err)
		}
		data, contentType, err = ExtractEPUB(archive, maxCoverBytes)
		if err != nil {
			return content.Cover{}, time.Time{}, err
		}
	}
	return content.Cover{Data: data, ContentType: contentType}, opened.ModTime, nil
}

// epubReaderAt возвращает ReaderAt для EPUB. Seeker уже есть у обычных
// файлов; потоковые записи архивов сбрасываются в временный файл рядом
// с кэшем обложек и удаляются после использования.
func (service *Service) epubReaderAt(opened content.File) (io.ReaderAt, int64, error) {
	if opened.ReaderAt != nil {
		return opened.ReaderAt, opened.Size, nil
	}
	if err := os.MkdirAll(service.cacheDir, 0o755); err != nil {
		return nil, 0, err
	}
	temp, err := os.CreateTemp(service.cacheDir, "epub-spool-*.part")
	if err != nil {
		return nil, 0, err
	}
	cleanup := func() { _ = os.Remove(temp.Name()) }
	written, copyErr := io.Copy(temp, io.LimitReader(opened.Reader, maxCoverBytes*32))
	if copyErr != nil {
		_ = temp.Close()
		cleanup()
		return nil, 0, copyErr
	}
	if _, err := temp.Seek(0, io.SeekStart); err != nil {
		_ = temp.Close()
		cleanup()
		return nil, 0, err
	}
	// Файл закроется через opened.Reader.Close на уровень выше — Reader
	// здесь не оборачиваем, временный файл живёт до конца запроса.
	return &cleanupReaderAt{File: temp, cleanup: cleanup}, written, nil
}

// cleanupReaderAt — временный spool-файл, удаляемый при закрытии.
type cleanupReaderAt struct {
	*os.File
	cleanup func()
}

// Close закрывает файл и удаляет его с диска (cleanup spool-файла).
func (reader *cleanupReaderAt) Close() error {
	err := reader.File.Close()
	reader.cleanup()
	return err
}

// negativeCacheExt — расширение маркера «обложки нет» в кэше.
const negativeCacheExt = ".none"

// negativeCacheTTL — срок жизни негативного маркера: по истечении обложка
// переизвлекается (вдруг sidecar или сама книга появились позже).
const negativeCacheTTL = 24 * time.Hour

// readCache ищет готовую обложку: <cacheDir>/<fileId>.<mtime>.<ext>.
// «Свежая» версия выбирается лексикографическим сравнением имён: Unix-время
// в имени фиксированной ширины, поэтому большему mtime соответствует большее
// имя. Маркер с расширением .none означает «обложки нет» (ok=true, Data=nil).
// Нечитаемый файл кэша и просроченный негативный маркер — промах с причиной
// (Debug).
func (service *Service) readCache(fileID uuid.UUID) (content.Cover, bool) {
	matches, err := filepath.Glob(filepath.Join(service.cacheDir, fileID.String()+".*"))
	if err != nil || len(matches) == 0 {
		return content.Cover{}, false
	}
	latest := matches[0]
	for _, match := range matches[1:] {
		if filepath.Base(match) > filepath.Base(latest) {
			latest = match
		}
	}
	if filepath.Ext(latest) == negativeCacheExt {
		info, err := os.Stat(latest)
		if err != nil || time.Since(info.ModTime()) > negativeCacheTTL {
			service.logger.Debug("negative cover cache stale, re-extracting", "file_id", fileID, "path", latest)
			return content.Cover{}, false
		}
		return content.Cover{}, true
	}
	data, err := os.ReadFile(latest)
	if err != nil {
		service.logger.Debug("cover cache unreadable, extracting", "file_id", fileID, "path", latest, "error", err)
		return content.Cover{}, false
	}
	// Кэш, записанный до появления транскодинга, может содержать JXL/HEIC
	// под именем .jpg: такая запись считается промахом, обложка
	// переизвлекается и перезаписывается уже транскодированной.
	if imgconvert.NeedsTranscode(data) {
		service.logger.Debug("cover cache holds untranscoded image, re-extracting", "file_id", fileID, "path", latest)
		return content.Cover{}, false
	}
	contentType := contentTypeByExtension(filepath.Ext(latest))
	if contentType == "" {
		contentType = "image/jpeg"
	}
	return content.Cover{Data: data, ContentType: contentType}, true
}

// writeCache атомарно публикует обложку (.part → rename) и удаляет
// устаревшие версии того же файла. Атомарность нужна, чтобы читатели
// никогда не видели частично записанный файл: полный файл появляется
// в кэше одним rename.
func (service *Service) writeCache(fileID uuid.UUID, mtime time.Time, cover content.Cover) error {
	return service.writeCacheEntry(fileID, mtime, extensionByContentType(cover.ContentType), cover.Data)
}

// writeNegativeCache публикует пустой маркер «обложки нет»: повторные
// запросы (браузер перезапрашивает 204 волнами) обслуживаются мгновенно,
// без повторной распаковки книги. Срок жизни маркера — negativeCacheTTL.
func (service *Service) writeNegativeCache(fileID uuid.UUID, mtime time.Time) {
	if err := service.writeCacheEntry(fileID, mtime, negativeCacheExt, nil); err != nil {
		service.logger.Debug("write negative cover cache failed", "file_id", fileID, "error", err)
	}
}

// writeCacheEntry атомарно публикует запись кэша с заданным расширением
// и удаляет устаревшие версии того же файла.
func (service *Service) writeCacheEntry(fileID uuid.UUID, mtime time.Time, extension string, data []byte) error {
	if err := os.MkdirAll(service.cacheDir, 0o755); err != nil {
		return err
	}
	target := filepath.Join(service.cacheDir,
		fmt.Sprintf("%s.%d%s", fileID.String(), mtime.Unix(), extension))

	temporary := target + ".part"
	if err := os.WriteFile(temporary, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(temporary, target); err != nil {
		_ = os.Remove(temporary)
		return err
	}

	matches, err := filepath.Glob(filepath.Join(service.cacheDir, fileID.String()+".*"))
	if err != nil {
		return nil
	}
	for _, match := range matches {
		if match != target {
			_ = os.Remove(match)
		}
	}
	return nil
}

// safeJoin соединяет корень библиотеки с относительным путём к covers/
// и отклоняет пути, выходящие за пределы корня (traversal-защита).
func safeJoin(rootPath, relativePath string) (string, error) {
	if relativePath == "" {
		return "", catalog.ValidationError("empty covers path")
	}
	cleaned := filepath.Clean(relativePath)
	if filepath.IsAbs(cleaned) || hasParentDirSegment(relativePath) {
		return "", catalog.ValidationError("unsafe covers path " + relativePath)
	}
	return filepath.Join(rootPath, cleaned), nil
}

// hasParentDirSegment проверяет наличие сегмента ".." с любым разделителем
// ('/' или '\'): путь приходит из БД и не должен зависеть от ОС сервера.
func hasParentDirSegment(path string) bool {
	for _, segment := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if segment == ".." {
			return true
		}
	}
	return false
}

// extensionByContentType возвращает расширение кэш-файла по MIME-типу
// обложки; неизвестные типы сохраняются как .jpg (умолчание совпадает с
// историческим поведением endpoint'а).
func extensionByContentType(contentType string) string {
	switch strings.ToLower(contentType) {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	case "image/jxl":
		return ".jxl"
	case "image/svg+xml":
		return ".svg"
	default:
		return ".jpg"
	}
}
