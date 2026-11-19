package bookimages

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/content"
)

// maxResourceBytes ограничивает размер одного внешнего ресурса.
const maxResourceBytes = 32 << 20

const imageIndexName = "FLibraryImageIndex.json"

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

func NewService(sources SourceStore, files FileOpener, cacheDir string, logger *slog.Logger) *Service {
	return &Service{sources: sources, files: files, cacheDir: cacheDir, logger: logger}
}

// Resource возвращает байты внешнего ресурса книги по id ссылки
// ("cover", "1", "coverpg.jpg", …).
func (service *Service) Resource(ctx context.Context, fileID uuid.UUID, id string) (content.Cover, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return content.Cover{}, catalog.ValidationError("resource id is required")
	}
	cacheKey := fileID.String() + "/" + safeCacheName(id)
	if cached, ok := service.readCache(cacheKey); ok {
		return cached, nil
	}
	value, err, _ := service.group.Do(cacheKey, func() (any, error) {
		if cached, ok := service.readCache(cacheKey); ok {
			return cached, nil
		}
		return service.loadResource(ctx, fileID, id, cacheKey)
	})
	if err != nil {
		return content.Cover{}, err
	}
	return value.(content.Cover), nil
}

// Index возвращает список внешних ресурсов книги (пустой для
// самодостаточных книг). Манифест packed EPUB кэшируется на диске.
func (service *Service) Index(ctx context.Context, fileID uuid.UUID) ([]ImageRef, error) {
	source, err := service.sources.GetCoverSource(ctx, fileID)
	if err != nil {
		return nil, err
	}
	if source.Availability == "missing" {
		return nil, fmt.Errorf("%w: %s", content.ErrFileUnavailable, source.SourceItemKey)
	}
	if source.Format != "fb2" && source.Format != "epub" {
		return []ImageRef{}, nil
	}

	opened, err := service.files.OpenFile(ctx, fileID, source.Format)
	if err != nil {
		return nil, err
	}
	defer opened.Reader.Close()

	book, err := openBook(opened, source.Format)
	if err != nil {
		return nil, err
	}
	defer book.Close()

	switch book.kind {
	case bookKindZipEPUB:
		// Самодостаточный EPUB: картинки внутри контейнера.
		return []ImageRef{}, nil
	case bookKindPackedEPUB:
		return service.packedIndex(book, source, fileID)
	default: // FB2
		return scanFB2Refs(book.reader)
	}
}

func (service *Service) loadResource(
	ctx context.Context,
	fileID uuid.UUID,
	id string,
	cacheKey string,
) (content.Cover, error) {
	source, err := service.sources.GetCoverSource(ctx, fileID)
	if err != nil {
		return content.Cover{}, err
	}
	if source.Availability == "missing" {
		return content.Cover{}, fmt.Errorf("%w: %s", content.ErrFileUnavailable, source.SourceItemKey)
	}

	opened, err := service.files.OpenFile(ctx, fileID, source.Format)
	if err != nil {
		return content.Cover{}, err
	}
	defer opened.Reader.Close()

	var num int
	book, err := openBook(opened, source.Format)
	if err != nil {
		return content.Cover{}, err
	}
	defer book.Close()

	switch book.kind {
	case bookKindPackedEPUB:
		refs, err := service.packedIndex(book, source, fileID)
		if err != nil {
			return content.Cover{}, err
		}
		found := false
		for _, ref := range refs {
			if ref.ID == id {
				num, found = ref.Num, true
				break
			}
		}
		if !found {
			return content.Cover{}, ErrNotFound
		}
	case bookKindFB2:
		num, err = fb2IDToNum(id)
		if err != nil {
			return content.Cover{}, err
		}
	default: // самодостаточный EPUB
		return content.Cover{}, ErrNotFound
	}

	data, err := service.readSidecar(source, num)
	if err != nil {
		return content.Cover{}, err
	}
	cover := content.Cover{Data: data, ContentType: detectContentType(data, id)}
	if err := service.writeCache(cacheKey, cover); err != nil {
		service.logger.Warn("write resource cache failed", "fileId", fileID, "id", id, "error", err)
	}
	return cover, nil
}

// readSidecar читает запись из images/ (num >= 0) или covers/ (num == -1)
// sidecar-ZIP библиотеки.
func (service *Service) readSidecar(source catalog.CoverSource, num int) ([]byte, error) {
	fileKey := strings.TrimSuffix(source.InnerPath, "."+source.Format)
	if fileKey == "" || fileKey == source.InnerPath {
		return nil, ErrNotFound
	}

	dir, _ := filepath.Split(source.CoversPath)
	folder := "images"
	if num < 0 {
		folder = "covers"
	}
	sidecarPath := filepath.Join(dir, folder)
	if !filepath.IsAbs(sidecarPath) {
		joined, err := safeJoin(source.RootPath, sidecarPath)
		if err != nil {
			return nil, err
		}
		sidecarPath = joined
	}

	archiveBase := strings.TrimSuffix(path.Base(filepath.ToSlash(source.ArchivePath)), path.Ext(source.ArchivePath))
	sidecarZip := filepath.Join(sidecarPath, archiveBase+".zip")
	info, err := os.Stat(sidecarZip)
	if err != nil || info.IsDir() {
		return nil, ErrNotFound
	}

	archive, err := archives.Open(sidecarZip)
	if err != nil {
		service.logger.Warn("open sidecar archive failed", "path", sidecarZip, "error", err)
		return nil, ErrNotFound
	}
	defer archive.Close()

	entryName := fileKey
	if num >= 0 {
		entryName = fileKey + "/" + strconv.Itoa(num)
	}
	cleaned := path.Clean(entryName)
	found := false
	for _, entry := range archive.Entries() {
		if entry.Name == cleaned && !entry.IsDir {
			found = true
			break
		}
	}
	if !found {
		return nil, ErrNotFound
	}
	reader, err := archive.OpenEntry(cleaned)
	if err != nil {
		return nil, ErrNotFound
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, maxResourceBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read sidecar entry %q: %w", cleaned, err)
	}
	if int64(len(data)) > maxResourceBytes {
		return nil, fmt.Errorf("resource %q exceeds %d bytes", cleaned, maxResourceBytes)
	}
	return data, nil
}

// packedIndex читает и разбирает FLibraryImageIndex.json packed EPUB;
// результат кэшируется на диске по (fileID, mtime книжного архива).
func (service *Service) packedIndex(book openedBook, source catalog.CoverSource, fileID uuid.UUID) ([]ImageRef, error) {
	if book.container == nil {
		return nil, fmt.Errorf("packed EPUB container is not available")
	}
	cacheName := fmt.Sprintf("%s.%d.index.json", fileID.String(), source.Mtime.Unix())
	if data, err := os.ReadFile(filepath.Join(service.cacheDir, cacheName)); err == nil {
		var refs []ImageRef
		if err := json.Unmarshal(data, &refs); err == nil {
			return refs, nil
		}
	}
	reader, err := book.container.OpenEntry(imageIndexName)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, imageIndexName)
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", imageIndexName, err)
	}
	var refs []ImageRef
	if err := json.Unmarshal(data, &refs); err != nil {
		return nil, fmt.Errorf("parse %s: %w", imageIndexName, err)
	}
	if refs == nil {
		refs = []ImageRef{}
	}
	if err := os.MkdirAll(service.cacheDir, 0o755); err == nil {
		temporary := filepath.Join(service.cacheDir, cacheName+".part")
		if err := os.WriteFile(temporary, data, 0o644); err == nil {
			_ = os.Rename(temporary, filepath.Join(service.cacheDir, cacheName))
		}
	}
	return refs, nil
}

// --- Открытие книги и определение вида ---

type bookKind int

const (
	bookKindFB2 bookKind = iota
	bookKindZipEPUB
	bookKindPackedEPUB
)

type openedBook struct {
	kind      bookKind
	reader    io.Reader        // FB2
	container archives.Archive // packed EPUB (вложенный 7z/ZIP)
	remove    func()           // cleanup временного spool-файла
}

func (book *openedBook) Close() {
	if book.container != nil {
		_ = book.container.Close()
	}
	if book.remove != nil {
		book.remove()
	}
}

// openBook определяет вид EPUB по magic bytes: обычный EPUB — самодостаточный
// zip-контейнер (внешних ресурсов нет); packed EPUB (7z/ZIP внутри записи
// .epub) требует spool'инга во временный файл. Для FB2 возвращается поток.
func openBook(opened content.File, format string) (openedBook, error) {
	if format == "fb2" {
		return openedBook{kind: bookKindFB2, reader: opened.Reader}, nil
	}
	if format != "epub" {
		return openedBook{}, ErrNotFound
	}

	header := make([]byte, 6)
	if opened.ReaderAt != nil {
		if _, err := opened.ReaderAt.ReadAt(header, 0); err != nil {
			return openedBook{}, err
		}
	} else if _, err := io.ReadFull(opened.Reader, header); err != nil {
		return openedBook{}, err
	}

	isPacked := bytes.Equal(header, []byte{0x37, 0x7a, 0xbc, 0xaf, 0x27, 0x1c})
	if !isPacked && !bytes.Equal(header[:4], []byte("PK\x03\x04")) {
		return openedBook{}, ErrNotFound
	}

	// 7z внутри записи .epub — точно packed EPUB. ZIP-магия неоднозначна:
	// это может быть и обычный EPUB, и packed-контейнер в ZIP-обёртке,
	// поэтому различаем по манифесту FLibraryImageIndex.json внутри.
	var prefix []byte
	if opened.ReaderAt == nil {
		prefix = header
	}
	spooled, cleanup, err := spoolToTemp(opened.Reader, prefix)
	if err != nil {
		return openedBook{}, err
	}
	archive, err := archives.Open(spooled)
	if err != nil {
		cleanup()
		if !isPacked {
			// Битый EPUB: отсутствие внешних ресурсов не должно ломать книгу.
			return openedBook{kind: bookKindZipEPUB}, nil
		}
		return openedBook{}, fmt.Errorf("open packed EPUB: %w", err)
	}
	if !isPacked && !archiveHasEntry(archive, imageIndexName) {
		_ = archive.Close()
		cleanup()
		return openedBook{kind: bookKindZipEPUB}, nil
	}
	return openedBook{kind: bookKindPackedEPUB, container: archive, remove: cleanup}, nil
}

func spoolToTemp(reader io.Reader, header []byte) (string, func(), error) {
	file, err := os.CreateTemp("", "bookcatalog-packed-*.bin")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.Remove(file.Name()) }
	if _, err := file.Write(header); err != nil {
		_ = file.Close()
		cleanup()
		return "", nil, err
	}
	if _, err := io.Copy(file, io.LimitReader(reader, 512<<20)); err != nil {
		_ = file.Close()
		cleanup()
		return "", nil, err
	}
	if err := file.Close(); err != nil {
		cleanup()
		return "", nil, err
	}
	return file.Name(), cleanup, nil
}

// --- FB2 ---

var fb2ImageRef = regexp.MustCompile(`<image[^>]*href\s*=\s*"#([^"]+)"`)

// scanFB2Refs извлекает внешние ссылки FB2 вида <image l:href="#id">
// из потока. Размер буфера ограничен: FB2 без binary-секций компактен.
func scanFB2Refs(reader io.Reader) ([]ImageRef, error) {
	data, err := io.ReadAll(io.LimitReader(reader, 64<<20))
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	var refs []ImageRef
	for _, match := range fb2ImageRef.FindAllSubmatch(data, -1) {
		id := string(match[1])
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		seen[id] = struct{}{}
		num, err := fb2IDToNum(id)
		if err != nil {
			continue
		}
		refs = append(refs, ImageRef{ID: id, Num: num})
	}
	if refs == nil {
		refs = []ImageRef{}
	}
	return refs, nil
}

// fb2IDToNum маппит id ссылки FB2 на номер внешнего ресурса:
// "cover" → обложка (-1), цифры → иллюстрация <FILE>/<n>.
func fb2IDToNum(id string) (int, error) {
	id = strings.TrimSpace(id)
	if strings.EqualFold(id, "cover") {
		return -1, nil
	}
	num, err := strconv.Atoi(id)
	if err != nil || num < 0 {
		return 0, fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	return num, nil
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

// --- Кэш ---

func (service *Service) readCache(cacheKey string) (content.Cover, bool) {
	target := filepath.Join(service.cacheDir, cacheKey)
	data, err := os.ReadFile(target)
	if err != nil {
		return content.Cover{}, false
	}
	contentType := "image/jpeg"
	if dot := strings.LastIndex(cacheKey, "."); dot >= 0 {
		if value := contentTypeByExtension(cacheKey[dot:]); value != "" {
			contentType = value
		}
	}
	return content.Cover{Data: data, ContentType: contentType}, true
}

func (service *Service) writeCache(cacheKey string, cover content.Cover) error {
	if err := os.MkdirAll(filepath.Dir(filepath.Join(service.cacheDir, cacheKey)), 0o755); err != nil {
		return err
	}
	temporary := filepath.Join(service.cacheDir, cacheKey+".part")
	if err := os.WriteFile(temporary, cover.Data, 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, filepath.Join(service.cacheDir, cacheKey))
}

// safeCacheName заменяет путь-опасные символы id на безопасные для кэша.
func safeCacheName(id string) string {
	var builder strings.Builder
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9':
			builder.WriteRune(r)
		case r == '.', r == '-', r == '_':
			builder.WriteRune(r)
		default:
			builder.WriteRune('_')
		}
	}
	return builder.String()
}

func detectContentType(data []byte, id string) string {
	if contentType := http.DetectContentType(data); strings.HasPrefix(contentType, "image/") {
		return contentType
	}
	if value := contentTypeByExtension(path.Ext(id)); value != "" {
		return value
	}
	return "image/jpeg"
}

var contentTypesByExtension = map[string]string{
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
}

func contentTypeByExtension(extension string) string {
	return contentTypesByExtension[strings.ToLower(extension)]
}

func safeJoin(rootPath, relativePath string) (string, error) {
	if relativePath == "" {
		return "", catalog.ValidationError("empty sidecar path")
	}
	cleaned := filepath.Clean(relativePath)
	if filepath.IsAbs(cleaned) || cleaned == ".." ||
		strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", catalog.ValidationError("unsafe sidecar path " + relativePath)
	}
	return filepath.Join(rootPath, cleaned), nil
}
