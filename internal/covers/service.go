package covers

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/content"
)

// maxCoverBytes ограничивает размер одной обложки (защита от повреждённых
// метаданных и деформации архивов).
const maxCoverBytes = 32 << 20

type SourceStore interface {
	GetCoverSource(ctx context.Context, fileID uuid.UUID) (catalog.CoverSource, error)
}

type FileOpener interface {
	OpenFile(ctx context.Context, fileID uuid.UUID, format string) (content.File, error)
}

type Service struct {
	sources  SourceStore
	files    FileOpener
	cacheDir string
	logger   *slog.Logger
	group    singleflight.Group
}

func NewService(
	sources SourceStore,
	files FileOpener,
	cacheDir string,
	logger *slog.Logger,
) *Service {
	return &Service{sources: sources, files: files, cacheDir: cacheDir, logger: logger}
}

// Cover возвращает обложку media-файла. Горячий путь — дисковый кэш;
// промахи объединяются singleflight'ом, чтобы один файл не распаковывался
// параллельно несколько раз.
func (service *Service) Cover(ctx context.Context, fileID uuid.UUID) (content.Cover, error) {
	if cached, ok := service.readCache(fileID); ok {
		return cached, nil
	}
	value, err, _ := service.group.Do(fileID.String(), func() (any, error) {
		if cached, ok := service.readCache(fileID); ok {
			return cached, nil
		}
		return service.extractAndCache(ctx, fileID)
	})
	if err != nil {
		return content.Cover{}, err
	}
	return value.(content.Cover), nil
}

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
		cover, cacheMtime, err = service.embeddedCover(ctx, fileID, source)
		if err != nil {
			return content.Cover{}, err
		}
	}

	if err := service.writeCache(fileID, cacheMtime, cover); err != nil {
		// Кэш не обязателен: отдаём обложку, логируем проблему.
		service.logger.Warn("write cover cache failed", "fileId", fileID, "error", err)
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
		service.logger.Warn("open cover archive failed", "path", coverZipPath, "error", err)
		return content.Cover{}, time.Time{}, nil
	}
	defer archive.Close()

	if !archiveHasEntry(archive, entryName) {
		return content.Cover{}, time.Time{}, nil
	}
	entry, err := archive.OpenEntry(entryName)
	if err != nil {
		service.logger.Warn("open cover entry failed", "path", coverZipPath, "entry", entryName, "error", err)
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
	return content.Cover{Data: data, ContentType: detectImageContentType(data)}, info.ModTime().UTC(), nil
}

func archiveHasEntry(archive archives.Archive, name string) bool {
	cleaned := path.Clean(name)
	for _, entry := range archive.Entries() {
		if entry.Name == cleaned && !entry.IsDir {
			return true
		}
	}
	return false
}

// detectImageContentType определяет MIME-тип по magic bytes: записи
// sidecar-ZIP не имеют расширений, поэтому расширению доверять нельзя.
func detectImageContentType(data []byte) string {
	if contentType := http.DetectContentType(data); strings.HasPrefix(contentType, "image/") {
		return contentType
	}
	return "image/jpeg"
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

type cleanupReaderAt struct {
	*os.File
	cleanup func()
}

func (reader *cleanupReaderAt) Close() error {
	err := reader.File.Close()
	reader.cleanup()
	return err
}

// readCache ищет готовую обложку: <cacheDir>/<fileId>.<mtime>.<ext>.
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
	data, err := os.ReadFile(latest)
	if err != nil {
		return content.Cover{}, false
	}
	contentType := contentTypeByExtension(filepath.Ext(latest))
	if contentType == "" {
		contentType = "image/jpeg"
	}
	return content.Cover{Data: data, ContentType: contentType}, true
}

// writeCache атомарно публикует обложку (.part → rename) и удаляет
// устаревшие версии того же файла.
func (service *Service) writeCache(fileID uuid.UUID, mtime time.Time, cover content.Cover) error {
	if err := os.MkdirAll(service.cacheDir, 0o755); err != nil {
		return err
	}
	extension := extensionByContentType(cover.ContentType)
	target := filepath.Join(service.cacheDir,
		fmt.Sprintf("%s.%d%s", fileID.String(), mtime.Unix(), extension))

	temporary := target + ".part"
	if err := os.WriteFile(temporary, cover.Data, 0o644); err != nil {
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

func safeJoin(rootPath, relativePath string) (string, error) {
	if relativePath == "" {
		return "", catalog.ValidationError("empty covers path")
	}
	cleaned := filepath.Clean(relativePath)
	if filepath.IsAbs(cleaned) || cleaned == ".." ||
		strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", catalog.ValidationError("unsafe covers path " + relativePath)
	}
	return filepath.Join(rootPath, cleaned), nil
}

func extensionByContentType(contentType string) string {
	switch strings.ToLower(contentType) {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}
