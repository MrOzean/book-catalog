// Package content — файловый слой отдачи книг: по файловому локатору
// открывает физический файл (обычный файл folder-источника или запись
// внутри ZIP/7z-архива INPX-источника) и передаёт его HTTP-слою.
package content

import (
	"bytes"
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

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/catalog/metadata"
)

// ErrFileUnavailable — файл известен каталогу, но физически недоступен
// (архив отсутствует на диске или помечен missing).
var ErrFileUnavailable = errors.New("media file is unavailable")

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "content") }

// MediaFileRepository — доступ к media-файлам каталога и их происхождению.
type MediaFileRepository interface {
	GetMediaFile(ctx context.Context, fileID uuid.UUID) (catalog.MediaFile, uuid.UUID, error)
	GetFileOrigin(ctx context.Context, fileID uuid.UUID) (catalog.FileOrigin, error)
}

// LibraryRepository — доступ к библиотекам (нужен RootPath для построения
// полного пути к файлу на диске).
type LibraryRepository interface {
	Get(ctx context.Context, id uuid.UUID) (catalog.Library, error)
}

// Service — файловый слой отдачи: по fileID находит media-файл в каталоге
// и открывает его физический поток (файл или запись архива).
type Service struct {
	files         MediaFileRepository
	libraries     LibraryRepository
	comicCache    *ComicArchiveCache
	comicPreparer *ComicPreparer
}

// NewService создаёт файловый сервис отдачи книг.
func NewService(files MediaFileRepository, libraries LibraryRepository) *Service {
	return &Service{
		files:      files,
		libraries:  libraries,
		comicCache: NewComicArchiveCache(0, comics.DefaultLimits()),
	}
}

// SetComicLimits переопределяет лимиты индексации комикс-архивов.
func (service *Service) SetComicLimits(limits comics.Limits) {
	service.comicCache = NewComicArchiveCache(0, limits)
}

// Close освобождает открытые дескрипторы архивов кэша страниц комиксов.
func (service *Service) Close() error {
	if service.comicCache != nil {
		service.comicCache.Close()
	}
	return nil
}

// File — открытый поток книги. Seeker заполнен только для обычных файлов
// folder-источника; записи архивов читаются последовательно. ReaderAt
// заполнен там же, где Seeker, и нужен форматам со случайным доступом
// (EPUB — zip.Reader).
type File struct {
	Reader   io.ReadCloser
	Seeker   io.ReadSeeker
	ReaderAt io.ReaderAt
	Name     string
	Format   string
	Size     int64
	ModTime  time.Time
	// Hash — контентный хэш исходного файла (xxh64:<hex>) для проверки
	// целостности загрузок DownloadManager'ом (M3).
	Hash string
}

// Cover — изображение обложки публикации и его MIME-тип.
type Cover struct {
	Data        []byte
	ContentType string
}

// ArchiveOrigin — состояние архива файла на диске (для диагностики origin).
type ArchiveOrigin struct {
	Path    string    `json:"path"`
	Exists  bool      `json:"exists"`
	Size    int64     `json:"size,omitempty"`
	ModTime time.Time `json:"modTime,omitempty"`
}

// OriginInfo — полный ответ endpoint'а origin: файловый локатор, контекст
// библиотеки и публикации, состояние архива на диске и сведения самого
// документа (для FB2: document-info, язык оригинала, оглавление, статистика).
type OriginInfo struct {
	File        catalog.MediaFile     `json:"file"`
	Library     LibraryOrigin         `json:"library"`
	Publication PublicationOrigin     `json:"publication"`
	Archive     *ArchiveOrigin        `json:"archive,omitempty"`
	FB2         *metadata.FB2Details  `json:"fb2,omitempty"`
	EPUB        *metadata.EPUBDetails `json:"epub,omitempty"`
}

// LibraryOrigin — сведения о библиотеке в ответе endpoint'а origin.
type LibraryOrigin struct {
	ID         uuid.UUID           `json:"id"`
	Name       string              `json:"name"`
	Kind       catalog.LibraryKind `json:"kind"`
	SourceType catalog.SourceType  `json:"sourceType"`
	RootPath   string              `json:"rootPath"`
}

// PublicationOrigin — сведения о публикации в ответе endpoint'а origin.
type PublicationOrigin struct {
	ID    uuid.UUID `json:"id"`
	Title string    `json:"title"`
	LibID string    `json:"libid,omitempty"`
}

// Origin собирает диагностический снимок происхождения media-файла:
// локатор, библиотека, публикация и фактическое состояние архива на диске.
func (service *Service) Origin(ctx context.Context, fileID uuid.UUID) (OriginInfo, error) {
	origin, err := service.files.GetFileOrigin(ctx, fileID)
	if err != nil {
		return OriginInfo{}, err
	}
	info := OriginInfo{
		File: origin.File,
		Library: LibraryOrigin{
			ID:         origin.LibraryID,
			Name:       origin.LibraryName,
			Kind:       origin.LibraryKind,
			SourceType: origin.LibrarySourceType,
			RootPath:   origin.LibraryRootPath,
		},
		Publication: PublicationOrigin{
			ID:    origin.PublicationID,
			Title: origin.PublicationTitle,
			LibID: origin.PublicationLibID,
		},
	}
	if origin.File.ArchivePath != "" {
		archive := &ArchiveOrigin{Path: origin.File.ArchivePath}
		fullPath, err := safeJoin(origin.LibraryRootPath, origin.File.ArchivePath)
		if err == nil {
			if stat, statErr := os.Stat(fullPath); statErr == nil && !stat.IsDir() {
				archive.Exists = true
				archive.Size = stat.Size()
				archive.ModTime = stat.ModTime().UTC()
			}
		}
		info.Archive = archive
	}
	service.loadDocumentDetails(ctx, &info, fileID, origin.File)
	return info, nil
}

// maxOriginFileBytes ограничивает размер книги, читаемой для сведений
// документа (origin).
const maxOriginFileBytes = 64 << 20

// loadDocumentDetails извлекает сведения документа FB2 (document-info,
// оглавление, статистика) или EPUB (OPF-метаданные, манифест). Ошибки не
// прерывают origin-запрос: детали — необязательное дополнение ответа.
func (service *Service) loadDocumentDetails(
	ctx context.Context,
	info *OriginInfo,
	fileID uuid.UUID,
	mediaFile catalog.MediaFile,
) {
	if mediaFile.Availability == "missing" {
		return
	}
	if mediaFile.Format != "fb2" && mediaFile.Format != "epub" {
		return
	}
	var (
		opened File
		err    error
	)
	if mediaFile.ContainerKind == "" {
		opened, err = openPlainFile(info.Library.RootPath, mediaFile)
	} else {
		opened, err = openArchivedFile(info.Library.RootPath, mediaFile)
	}
	if err != nil {
		// Детали — необязательное дополнение ответа: ошибка глотается,
		// но оставляем диагностический след.
		logger().Debug("origin document details unavailable", "file_id", fileID, "error", err)
		return
	}
	// Раскрываем вложенную упаковку (epub-дерево в 7z и т.п.), иначе
	// сведения EPUB не соберутся из записи-контейнера. Sidecar-картинки
	// для деталей не нужны (парсится только OPF), coversPath не передаём.
	opened, err = normalizeBookFile(ctx, opened, mediaFile.Format, bookLocation{
		rootPath:    info.Library.RootPath,
		archivePath: mediaFile.ArchivePath,
		innerPath:   mediaFile.InnerPath,
	})
	if err != nil {
		logger().Debug("origin document details unavailable", "file_id", fileID, "error", err)
		return
	}
	defer opened.Reader.Close()

	if mediaFile.Format == "fb2" {
		data, err := io.ReadAll(io.LimitReader(opened.Reader, maxOriginFileBytes))
		if err != nil {
			return
		}
		details, err := metadata.ParseFB2Details(bytes.NewReader(data))
		if err != nil {
			return
		}
		info.FB2 = &details
		return
	}

	// EPUB требует случайного доступа: обычные файлы читаются напрямую,
	// потоковые записи архивов сбрасываются во временный файл.
	var readerAt io.ReaderAt = opened.ReaderAt
	size := opened.Size
	if readerAt == nil {
		temp, err := os.CreateTemp("", "bookcatalog-origin-*.epub")
		if err != nil {
			return
		}
		defer func() { _ = os.Remove(temp.Name()) }()
		written, err := io.Copy(temp, io.LimitReader(opened.Reader, maxOriginFileBytes))
		if err != nil {
			_ = temp.Close()
			return
		}
		if _, err := temp.Seek(0, io.SeekStart); err != nil {
			_ = temp.Close()
			return
		}
		defer func() { _ = temp.Close() }()
		readerAt, size = temp, written
	}
	details, err := metadata.ParseEPUBDetails(readerAt, size)
	if err != nil {
		return
	}
	info.EPUB = &details
}

// OpenFile открывает поток книги по fileID. Запрошенный format (если задан)
// сверяется с форматом media-файла; несовпадение — ошибка валидации.
// Горячий путь выдачи: логгирование открытия здесь отсутствует намеренно.
func (service *Service) OpenFile(
	ctx context.Context,
	fileID uuid.UUID,
	format string,
) (File, error) {
	mediaFile, libraryID, err := service.files.GetMediaFile(ctx, fileID)
	if err != nil {
		return File{}, err
	}
	if format = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")); format != "" && format != mediaFile.Format {
		return File{}, catalog.ValidationError(fmt.Sprintf(
			"format %q does not match media file format %q", format, mediaFile.Format,
		))
	}
	if mediaFile.Availability == "missing" {
		return File{}, fmt.Errorf("%w: %s", ErrFileUnavailable, mediaFile.SourceItemKey)
	}

	library, err := service.libraries.Get(ctx, libraryID)
	if err != nil {
		return File{}, err
	}

	if mediaFile.ContainerKind == "" {
		opened, err := openPlainFile(library.RootPath, mediaFile)
		if err != nil {
			return File{}, err
		}
		return normalizeBookFile(ctx, opened, mediaFile.Format, bookLocation{
			rootPath:    library.RootPath,
			coversPath:  library.CoversPath,
			archivePath: mediaFile.ArchivePath,
			innerPath:   mediaFile.InnerPath,
		})
	}
	opened, err := openArchivedFile(library.RootPath, mediaFile)
	if err != nil {
		return File{}, err
	}
	return normalizeBookFile(ctx, opened, mediaFile.Format, bookLocation{
		rootPath:    library.RootPath,
		coversPath:  library.CoversPath,
		archivePath: mediaFile.ArchivePath,
		innerPath:   mediaFile.InnerPath,
	})
}

// openPlainFile открывает обычный файл folder-источника. Полный путь
// строится через safeJoin (traversal-защита); отсутствие файла
// переводится в ErrFileUnavailable.
func openPlainFile(rootPath string, mediaFile catalog.MediaFile) (File, error) {
	fullPath, err := safeJoin(rootPath, mediaFile.RelativePath)
	if err != nil {
		return File{}, err
	}
	handle, err := os.Open(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return File{}, fmt.Errorf("%w: %s", ErrFileUnavailable, mediaFile.RelativePath)
		}
		return File{}, fmt.Errorf("open file %q: %w", fullPath, err)
	}
	info, err := handle.Stat()
	if err != nil {
		_ = handle.Close()
		return File{}, fmt.Errorf("stat file %q: %w", fullPath, err)
	}
	return File{
		Reader:   handle,
		Seeker:   handle,
		ReaderAt: handle,
		Name:     path.Base(filepath.ToSlash(mediaFile.RelativePath)),
		Format:   mediaFile.Format,
		Size:     info.Size(),
		ModTime:  info.ModTime().UTC(),
		Hash:     mediaFile.Hash,
	}, nil
}

// openArchivedFile открывает запись внутри ZIP/7z/RAR-архива INPX-источника.
// Архив держится открытым, пока жив поток записи: закрытие потока закрывает
// и архив (см. archiveEntryReadCloser).
func openArchivedFile(rootPath string, mediaFile catalog.MediaFile) (File, error) {
	archivePath, err := safeJoin(rootPath, mediaFile.ArchivePath)
	if err != nil {
		return File{}, err
	}
	archive, err := archives.Open(archivePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return File{}, fmt.Errorf("%w: archive %s", ErrFileUnavailable, mediaFile.ArchivePath)
		}
		return File{}, fmt.Errorf("open archive %q: %w", archivePath, err)
	}

	reader, err := archive.OpenEntry(mediaFile.InnerPath)
	if err != nil {
		_ = archive.Close()
		if errors.Is(err, os.ErrNotExist) {
			return File{}, fmt.Errorf("%w: entry %s", ErrFileUnavailable, mediaFile.InnerPath)
		}
		return File{}, fmt.Errorf("open archive entry %q: %w", mediaFile.InnerPath, err)
	}

	// Размер записи — из самого архива, а не из каталога: каталожный SIZE
	// приходит из метаданных коллекции (INPX) и может расходиться с реальной
	// распакованной записью. Тогда Content-Length врёт: клиент получает
	// усечённый файл, а сервер пишет в лог «http: wrote more than
	// the declared Content-Length».
	size := mediaFile.Size
	if entrySize, ok := archive.EntrySize(mediaFile.InnerPath); ok && entrySize > 0 {
		size = entrySize
	}

	// Запись архива читается потоково; закрытие потока закрывает и архив.
	return File{
		Reader:  &archiveEntryReadCloser{Reader: reader, closeArchive: archive.Close},
		Name:    path.Base(mediaFile.InnerPath),
		Format:  mediaFile.Format,
		Size:    size,
		ModTime: mediaFile.Mtime,
		Hash:    mediaFile.Hash,
	}, nil
}

type archiveEntryReadCloser struct {
	Reader       io.ReadCloser
	closeArchive func() error
}

// Read читает из потока записи архива.
func (closer *archiveEntryReadCloser) Read(p []byte) (int, error) {
	return closer.Reader.Read(p)
}

// Close закрывает поток записи и затем сам архив; обе ошибки объединяются.
func (closer *archiveEntryReadCloser) Close() error {
	err := closer.Reader.Close()
	if archiveErr := closer.closeArchive(); archiveErr != nil {
		return errors.Join(err, archiveErr)
	}
	return err
}

// safeJoin соединяет корень библиотеки с относительным путём из каталога
// и отклоняет пути, выходящие за пределы корня (traversal-защита).
func safeJoin(rootPath string, relativePath string) (string, error) {
	if relativePath == "" {
		return "", catalog.ValidationError("empty media file path")
	}
	cleaned := filepath.Clean(relativePath)
	if filepath.IsAbs(cleaned) || hasParentDirSegment(relativePath) {
		return "", catalog.ValidationError("unsafe media file path " + relativePath)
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
