package content

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/google/uuid"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/imgconvert"
)

// maxCachedComicArchives ограничивает число одновременно открытых
// архивов в кэше страниц: открытый ZIP/RAR держит файловый дескриптор,
// а индекс страниц хранит только метаданные (без байтов картинок).
const maxCachedComicArchives = 16

// maxComicPageReadBytes — максимальный размер одной страницы, читаемой
// в память для выдачи/транскодинга (128 МБ).
const maxComicPageReadBytes = 128 << 20

// ErrComicPageNotFound — запрошенный индекс страницы выходит за пределы
// индекса архива.
var ErrComicPageNotFound = errors.New("comic page not found")

type comicArchiveEntry struct {
	key     string
	archive archives.Archive
	index   *comics.PageIndex
}

// ComicArchiveCache — потокобезопасный ограниченный кэш открытых архивов
// и индексов страниц (LRU по ключу fileID+size+mtime). Не загружает
// изображения страниц в память.
type ComicArchiveCache struct {
	mu       sync.Mutex
	limit    int
	limits   comics.Limits
	preparer *ComicPreparer
	entries  map[uuid.UUID]*comicArchiveEntry
	order    []uuid.UUID // от старых к свежим
}

// NewComicArchiveCache создаёт кэш с указанным максимумом открытых архивов.
func NewComicArchiveCache(limit int, limits comics.Limits) *ComicArchiveCache {
	if limit <= 0 {
		limit = maxCachedComicArchives
	}
	return &ComicArchiveCache{
		limit:   limit,
		limits:  limits,
		entries: make(map[uuid.UUID]*comicArchiveEntry, limit),
	}
}

// GetIndex возвращает индекс страниц архива (открывая и индексируя его
// при промахе кэша или изменении size/mtime). Для RAR/7z при наличии
// preparer сначала готовится CBZ, чтобы страницы читались случайным
// доступом без повторной распаковки с начала архива.
func (cache *ComicArchiveCache) GetIndex(
	ctx context.Context,
	rootPath string,
	mediaFile catalog.MediaFile,
) (*comics.PageIndex, error) {
	fullPath, err := safeJoin(rootPath, mediaFile.RelativePath)
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("%s:%d:%d", fullPath, mediaFile.Size, mediaFile.Mtime.UnixNano())

	cache.mu.Lock()
	if entry, ok := cache.entries[mediaFile.ID]; ok && entry.key == key {
		cache.touchLocked(mediaFile.ID)
		index := entry.index
		cache.mu.Unlock()
		return index, nil
	}
	cache.mu.Unlock()

	openPath := fullPath
	if cache.preparer != nil && mediaFile.ContainerKind == "" {
		resolved, _, err := cache.preparer.Prepare(ctx, rootPath, mediaFile)
		if err != nil {
			return nil, err
		}
		openPath = resolved
	}

	archive, err := archives.Open(openPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrFileUnavailable, mediaFile.RelativePath)
		}
		return nil, fmt.Errorf("open comic archive %q: %w", openPath, err)
	}
	index, err := comics.IndexArchive(archive, cache.limits)
	if err != nil {
		_ = archive.Close()
		return nil, err
	}

	cache.mu.Lock()
	if old, exists := cache.entries[mediaFile.ID]; exists {
		_ = old.archive.Close()
		delete(cache.entries, mediaFile.ID)
	}
	cache.entries[mediaFile.ID] = &comicArchiveEntry{key: key, archive: archive, index: index}
	cache.order = append(cache.order, mediaFile.ID)
	cache.evictLocked()
	result := cache.entries[mediaFile.ID].index
	cache.mu.Unlock()
	return result, nil
}

// OpenEntry открывает поток записи страницы из кэшированного архива.
// Закрытие потока НЕ закрывает сам архив (он принадлежит LRU-кэшу).
func (cache *ComicArchiveCache) OpenEntry(
	ctx context.Context,
	rootPath string,
	mediaFile catalog.MediaFile,
	pageIndex int,
) (io.ReadCloser, catalog.ComicPage, error) {
	index, err := cache.GetIndex(ctx, rootPath, mediaFile)
	if err != nil {
		return nil, catalog.ComicPage{}, err
	}
	if pageIndex < 0 || pageIndex >= len(index.Pages) {
		return nil, catalog.ComicPage{}, fmt.Errorf("%w: index %d (pages %d)", ErrComicPageNotFound, pageIndex, len(index.Pages))
	}
	page := index.Pages[pageIndex]
	cache.mu.Lock()
	entry, ok := cache.entries[mediaFile.ID]
	cache.mu.Unlock()
	if !ok {
		return nil, catalog.ComicPage{}, errors.New("comic archive evicted")
	}
	reader, err := entry.archive.OpenEntry(page.Name)
	if err != nil {
		return nil, catalog.ComicPage{}, fmt.Errorf("open comic page %q: %w", page.Name, err)
	}
	return reader, page, nil
}

// ReadPage читает страницу целиком (с лимитом) и при необходимости
// транскодирует JXL/HEIC/BMP в JPEG для отображения в браузере.
func (cache *ComicArchiveCache) ReadPage(
	ctx context.Context,
	rootPath string,
	mediaFile catalog.MediaFile,
	pageIndex int,
) (data []byte, contentType string, page catalog.ComicPage, err error) {
	reader, page, err := cache.OpenEntry(ctx, rootPath, mediaFile, pageIndex)
	if err != nil {
		return nil, "", catalog.ComicPage{}, err
	}
	defer reader.Close()
	data, err = io.ReadAll(io.LimitReader(reader, maxComicPageReadBytes+1))
	if err != nil {
		return nil, "", catalog.ComicPage{}, fmt.Errorf("read comic page %q: %w", page.Name, err)
	}
	if len(data) > maxComicPageReadBytes {
		return nil, "", catalog.ComicPage{}, fmt.Errorf("comic page %q exceeds %d bytes", page.Name, maxComicPageReadBytes)
	}
	if err := ctx.Err(); err != nil {
		return nil, "", catalog.ComicPage{}, err
	}
	contentType = mimeByPageFormat(page.Format)
	if page.Format == "jxl" || page.Format == "heic" || imgconvert.NeedsTranscode(data) {
		converted, convErr := imgconvert.TranscodeToJPEG(data)
		if convErr != nil {
			return nil, "", catalog.ComicPage{}, fmt.Errorf("transcode comic page %q: %w", page.Name, convErr)
		}
		data = converted
		contentType = "image/jpeg"
	}
	return data, contentType, page, nil
}

func (cache *ComicArchiveCache) touchLocked(id uuid.UUID) {
	for i, existing := range cache.order {
		if existing == id {
			cache.order = append(cache.order[:i], cache.order[i+1:]...)
			break
		}
	}
	cache.order = append(cache.order, id)
}

func (cache *ComicArchiveCache) evictLocked() {
	for len(cache.order) > cache.limit {
		oldest := cache.order[0]
		cache.order = cache.order[1:]
		if entry, ok := cache.entries[oldest]; ok {
			_ = entry.archive.Close()
			delete(cache.entries, oldest)
		}
	}
}

// Close закрывает все открытые архивы кэша.
func (cache *ComicArchiveCache) Close() {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	for id, entry := range cache.entries {
		_ = entry.archive.Close()
		delete(cache.entries, id)
	}
	cache.order = nil
}

func mimeByPageFormat(format string) string {
	switch format {
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	case "avif":
		return "image/avif"
	case "bmp":
		return "image/bmp"
	case "jxl":
		return "image/jxl"
	default:
		return "image/jpeg"
	}
}

// SetComicPreparer подключает кэш подготовленных CBZ для RAR/7z-архивов.
func (service *Service) SetComicPreparer(preparer *ComicPreparer) {
	service.comicPreparer = preparer
	service.comicCache.preparer = preparer
}

// PrepareComicCBZ готовит CBZ для скачивания с convert=cbz: возвращает
// путь к файлу (исходный ZIP или кэшированный CBZ из RAR/7z).
func (service *Service) PrepareComicCBZ(
	ctx context.Context,
	fileID uuid.UUID,
) (path string, mediaFile catalog.MediaFile, converted bool, err error) {
	mediaFile, libraryID, err := service.files.GetMediaFile(ctx, fileID)
	if err != nil {
		return "", catalog.MediaFile{}, false, err
	}
	if mediaFile.Availability == "missing" {
		return "", catalog.MediaFile{}, false, fmt.Errorf("%w: %s", ErrFileUnavailable, mediaFile.SourceItemKey)
	}
	if !comics.IsComicArchiveFormat(mediaFile.Format) {
		return "", catalog.MediaFile{}, false, catalog.ValidationError("convert=cbz supports only comic archive formats")
	}
	if mediaFile.ContainerKind != "" {
		return "", catalog.MediaFile{}, false, catalog.ValidationError("convert=cbz supports only folder comic files")
	}
	library, err := service.libraries.Get(ctx, libraryID)
	if err != nil {
		return "", catalog.MediaFile{}, false, err
	}
	if service.comicPreparer == nil {
		service.comicPreparer = NewComicPreparer("", 0, comics.DefaultLimits(), nil)
	}
	resolved, converted, err := service.comicPreparer.Prepare(ctx, library.RootPath, mediaFile)
	return resolved, mediaFile, converted, err
}

// ComicPageOpener — открытие страниц и обложек комиксов для сервисов
// обложек и HTTP-слоя.
type ComicPageOpener interface {
	GetComicIndex(ctx context.Context, fileID uuid.UUID) (*comics.PageIndex, catalog.MediaFile, uuid.UUID, error)
	ReadComicPage(ctx context.Context, fileID uuid.UUID, pageIndex int) ([]byte, string, catalog.ComicPage, error)
}

// GetComicIndex возвращает индекс страниц комикс-архива по fileID.
func (service *Service) GetComicIndex(
	ctx context.Context,
	fileID uuid.UUID,
) (*comics.PageIndex, catalog.MediaFile, uuid.UUID, error) {
	mediaFile, libraryID, err := service.files.GetMediaFile(ctx, fileID)
	if err != nil {
		return nil, catalog.MediaFile{}, uuid.Nil, err
	}
	if mediaFile.Availability == "missing" {
		return nil, catalog.MediaFile{}, uuid.Nil, fmt.Errorf("%w: %s", ErrFileUnavailable, mediaFile.SourceItemKey)
	}
	if !comics.IsComicArchiveFormat(mediaFile.Format) {
		return nil, catalog.MediaFile{}, uuid.Nil, catalog.ValidationError("not a comic archive format: " + mediaFile.Format)
	}
	library, err := service.libraries.Get(ctx, libraryID)
	if err != nil {
		return nil, catalog.MediaFile{}, uuid.Nil, err
	}
	index, err := service.comicCache.GetIndex(ctx, library.RootPath, mediaFile)
	if err != nil {
		return nil, catalog.MediaFile{}, uuid.Nil, err
	}
	return index, mediaFile, libraryID, nil
}

// ReadComicPage читает одну страницу комикс-архива.
func (service *Service) ReadComicPage(
	ctx context.Context,
	fileID uuid.UUID,
	pageIndex int,
) ([]byte, string, catalog.ComicPage, error) {
	mediaFile, libraryID, err := service.files.GetMediaFile(ctx, fileID)
	if err != nil {
		return nil, "", catalog.ComicPage{}, err
	}
	if mediaFile.Availability == "missing" {
		return nil, "", catalog.ComicPage{}, fmt.Errorf("%w: %s", ErrFileUnavailable, mediaFile.SourceItemKey)
	}
	library, err := service.libraries.Get(ctx, libraryID)
	if err != nil {
		return nil, "", catalog.ComicPage{}, err
	}
	return service.comicCache.ReadPage(ctx, library.RootPath, mediaFile, pageIndex)
}

// ReadComicCover извлекает обложку комикса — первую страницу архива
// в естественном порядке.
func (service *Service) ReadComicCover(ctx context.Context, fileID uuid.UUID) (Cover, error) {
	data, contentType, _, err := service.ReadComicPage(ctx, fileID, 0)
	if err != nil {
		return Cover{}, err
	}
	if len(data) > maxOriginFileBytes {
		return Cover{}, fmt.Errorf("comic cover exceeds %d bytes", maxOriginFileBytes)
	}
	return Cover{Data: data, ContentType: contentType}, nil
}
