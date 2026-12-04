// Package annotation — фоновое извлечение аннотаций публикаций из файлов
// книг (задача library.annotations). Аннотации появились в каталоге позже
// первых импортов, а INPX-записи вообще приходят без них — эта задача
// догоняет фоном то, что импорт не разбирал, и возобновляется бесплатно:
// признак необработанной записи — publications.annotation_checked = 0.
//
// Устройство повторяет filehash (задача library.hash_files): обычные файлы
// folder-источников читаются порциями с keyset-курсором, архивы — блочно
// (один архив открывается один раз, записи разбираются проходом в порядке
// архива — для solid-7z/RAR это единственный дешёвый порядок). Записи
// защищены size/mtime-гардой от гонки с импортом. Разбор — теми же
// парсерами метаданных, что и импорт (metadata.ParseFB2/ParseEPUB),
// поэтому аннотация совпадает с той, что дал бы переимпорт.
package annotation

import (
	"bytes"
	"context"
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
	"bookcatalog/internal/catalog/metadata"
	"bookcatalog/internal/iolimit"
)

// plainFilesBatchSize — размер порции выборки обычных файлов (keyset по id).
const plainFilesBatchSize = 500

// maxEPUBInMemorySize — предел чтения EPUB в память для разбора OPF
// (EPUB — zip, парсеру нужен io.ReaderAt; записи архивов — только поток).
// Книги больше предела пропускаются с ошибкой: аннотация того не стоит.
const maxEPUBInMemorySize = 128 << 20 // 128 MiB

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "annotation") }

// PublicationRepository — выборки файлов без аннотации и защищённая запись
// результата (реализация — catalog/sqlite).
type PublicationRepository interface {
	ListArchivesMissingAnnotation(ctx context.Context, libraryID uuid.UUID) ([]string, error)
	ListMediaFilesMissingAnnotationInArchive(ctx context.Context, libraryID uuid.UUID, archivePath string) ([]catalog.MediaFile, error)
	ListPlainMediaFilesMissingAnnotation(ctx context.Context, libraryID uuid.UUID, afterID uuid.UUID, limit int) ([]catalog.MediaFile, error)
	SetPublicationAnnotation(
		ctx context.Context,
		publicationID uuid.UUID,
		fileID uuid.UUID,
		annotation string,
		expectedSize int64,
		expectedMtime time.Time,
	) (bool, error)
}

// LibraryRepository — источник корня библиотеки.
type LibraryRepository interface {
	Get(ctx context.Context, id uuid.UUID) (catalog.Library, error)
}

// Result — итог прогона извлечения аннотаций библиотеки.
type Result struct {
	// Extracted — публикаций, для которых аннотация извлечена (включая
	// «аннотации в файле нет» — запись помечается проверенной).
	Extracted int `json:"extracted"`
	// Failed — файлов с ошибкой чтения/разбора (остались непроверенными,
	// следующий прогон попробует снова).
	Failed int `json:"failed"`
}

// Service — фоновый извлекатель аннотаций библиотеки.
type Service struct {
	publications PublicationRepository
	libraries    LibraryRepository
	// limiter — общий с обложками/ресурсами/хэшами лимитер распаковок:
	// прогон не должен конкурировать с интерактивной выдачей за диск.
	limiter *iolimit.Limiter
}

// NewService создаёт сервис извлечения аннотаций; limiter может быть nil.
func NewService(publications PublicationRepository, libraries LibraryRepository, limiter *iolimit.Limiter) *Service {
	return &Service{publications: publications, libraries: libraries, limiter: limiter}
}

// ExtractLibrary извлекает аннотации всех доступных публикаций библиотеки,
// чьи метаданные ещё не разбирались. Возобновляема: повторный запуск
// продолжает с того же места (обработанные записи выпадают из выборок).
func (service *Service) ExtractLibrary(ctx context.Context, libraryID uuid.UUID) (Result, error) {
	startedAt := time.Now()
	library, err := service.libraries.Get(ctx, libraryID)
	if err != nil {
		return Result{}, err
	}

	result := Result{}
	if err := service.extractPlainFiles(ctx, library, &result); err != nil {
		return result, err
	}
	if err := service.extractArchives(ctx, library, &result); err != nil {
		return result, err
	}

	logger().InfoContext(ctx, "library annotations extracted",
		"library_id", libraryID,
		"extracted", result.Extracted,
		"failed", result.Failed,
		"duration", time.Since(startedAt),
	)
	return result, nil
}

// extractPlainFiles разбирает обычные файлы folder-источников порциями с
// keyset-курсором по id. Folder-импорт разбирает метаданные сам, поэтому
// выборка непуста только у каталогов, импортированных до появления
// аннотаций.
func (service *Service) extractPlainFiles(ctx context.Context, library catalog.Library, result *Result) error {
	afterID := uuid.Nil
	for {
		files, err := service.publications.ListPlainMediaFilesMissingAnnotation(ctx, library.ID, afterID, plainFilesBatchSize)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			return nil
		}
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return err
			}
			fullPath, err := safeJoin(library.RootPath, file.RelativePath)
			if err != nil {
				result.Failed++
				continue
			}
			annotation, err := extractAnnotationFromFile(fullPath, file.Format)
			if err != nil {
				logger().WarnContext(ctx, "extract annotation from plain file failed",
					"library_id", library.ID, "path", file.RelativePath, "error", err)
				result.Failed++
				continue
			}
			if err := service.store(ctx, file, annotation, result); err != nil {
				return err
			}
		}
		afterID = files[len(files)-1].ID
	}
}

// extractArchives разбирает файлы архивных источников блочно: один архив —
// одно открытие, записи читаются в порядке архива.
func (service *Service) extractArchives(ctx context.Context, library catalog.Library, result *Result) error {
	archivePaths, err := service.publications.ListArchivesMissingAnnotation(ctx, library.ID)
	if err != nil {
		return err
	}
	for _, archivePath := range archivePaths {
		if err := ctx.Err(); err != nil {
			return err
		}
		files, err := service.publications.ListMediaFilesMissingAnnotationInArchive(ctx, library.ID, archivePath)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			continue
		}
		if err := service.extractArchive(ctx, library, archivePath, files, result); err != nil {
			return err
		}
	}
	return nil
}

// extractArchive извлекает аннотации нужных записей одного архива за один
// проход. Ошибка одной записи не прерывает архив.
func (service *Service) extractArchive(
	ctx context.Context,
	library catalog.Library,
	archivePath string,
	files []catalog.MediaFile,
	result *Result,
) error {
	release, err := service.acquire(ctx)
	if err != nil {
		return err
	}
	defer release()

	fullPath, err := safeJoin(library.RootPath, archivePath)
	if err != nil {
		result.Failed += len(files)
		return nil
	}
	archive, err := archives.Open(fullPath)
	if err != nil {
		// Недоступный/битый архив — не ошибка прогона: записи останутся
		// непроверенными до следующего раза.
		logger().WarnContext(ctx, "annotation archive open failed",
			"library_id", library.ID, "archive", archivePath, "error", err)
		result.Failed += len(files)
		return nil
	}
	defer func() { _ = archive.Close() }()

	// Нужные записи по нормализованному имени (см. filehash.hashArchive).
	needed := make(map[string]catalog.MediaFile, len(files))
	for _, file := range files {
		needed[normalizeEntryName(file.InnerPath)] = file
	}

	extractedBefore := result.Extracted
	for _, entry := range archive.Entries() {
		if entry.IsDir {
			continue
		}
		file, ok := needed[normalizeEntryName(entry.Name)]
		if !ok {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		delete(needed, normalizeEntryName(entry.Name))

		annotation, err := extractAnnotationFromArchive(archive, entry.Name, file.Format)
		if err != nil {
			logger().WarnContext(ctx, "extract annotation from archive entry failed",
				"library_id", library.ID, "archive", archivePath, "entry", entry.Name, "error", err)
			result.Failed++
			continue
		}
		if err := service.store(ctx, file, annotation, result); err != nil {
			return err
		}
	}

	if len(needed) > 0 {
		result.Failed += len(needed)
		logger().WarnContext(ctx, "archive entries missing for annotation extraction",
			"library_id", library.ID, "archive", archivePath, "missing", len(needed))
	}
	logger().DebugContext(ctx, "archive annotations extracted",
		"library_id", library.ID, "archive", archivePath, "extracted", result.Extracted-extractedBefore)
	return nil
}

// store записывает извлечённую аннотацию с защитой от гонки с импортом
// (size/mtime файла должны совпадать с прочитанными).
func (service *Service) store(
	ctx context.Context,
	file catalog.MediaFile,
	annotation string,
	result *Result,
) error {
	stored, err := service.publications.SetPublicationAnnotation(
		ctx, file.PublicationID, file.ID, annotation, file.Size, file.Mtime)
	if err != nil {
		return err
	}
	if stored {
		result.Extracted++
	}
	// !stored — запись изменилась импортом между чтением и записью:
	// аннотацию извлечёт следующий прогон.
	return nil
}

// acquire занимает слот общего лимитера распаковок (если он задан).
func (service *Service) acquire(ctx context.Context) (func(), error) {
	if service.limiter == nil {
		return func() {}, nil
	}
	return service.limiter.Acquire(ctx)
}

// extractAnnotationFromFile разбирает обычный файл книги. EPUB парсится
// с диска без чтения в память: *os.File реализует io.ReaderAt.
func extractAnnotationFromFile(fullPath string, format string) (string, error) {
	file, err := os.Open(fullPath)
	if err != nil {
		return "", fmt.Errorf("open file: %w", err)
	}
	defer file.Close()

	switch format {
	case "fb2":
		parsed, err := metadata.ParseFB2(file)
		if err != nil {
			return "", err
		}
		return parsed.Annotation, nil
	case "epub":
		info, err := file.Stat()
		if err != nil {
			return "", fmt.Errorf("stat file: %w", err)
		}
		parsed, err := metadata.ParseEPUB(file, info.Size())
		if err != nil {
			return "", err
		}
		return parsed.Annotation, nil
	default:
		return "", fmt.Errorf("unsupported format %q", format)
	}
}

// extractAnnotationFromArchive разбирает запись архива. Поток записи
// неслучайно-доступен, поэтому EPUB читается в память целиком (с пределом);
// FB2 разбирается потоково.
func extractAnnotationFromArchive(archive archives.Archive, name string, format string) (string, error) {
	reader, err := archive.OpenEntry(name)
	if err != nil {
		return "", fmt.Errorf("open archive entry: %w", err)
	}
	defer reader.Close()

	switch format {
	case "fb2":
		parsed, err := metadata.ParseFB2(reader)
		if err != nil {
			return "", err
		}
		return parsed.Annotation, nil
	case "epub":
		data, err := io.ReadAll(io.LimitReader(reader, maxEPUBInMemorySize+1))
		if err != nil {
			return "", fmt.Errorf("read EPUB entry: %w", err)
		}
		if len(data) > maxEPUBInMemorySize {
			return "", fmt.Errorf("EPUB entry exceeds %d bytes", maxEPUBInMemorySize)
		}
		parsed, err := metadata.ParseEPUB(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return "", err
		}
		return parsed.Annotation, nil
	default:
		return "", fmt.Errorf("unsupported format %q", format)
	}
}

// normalizeEntryName повторяет нормализацию имён записей archives:
// обратные слэши Windows-упаковщиков заменяются на "/", путь очищается.
func normalizeEntryName(name string) string {
	return path.Clean(strings.ReplaceAll(name, "\\", "/"))
}

// safeJoin строит путь внутри корня библиотеки с traversal-защитой
// (аналог filehash.safeJoin).
func safeJoin(rootPath, relativePath string) (string, error) {
	cleaned := path.Clean(strings.ReplaceAll(relativePath, "\\", "/"))
	if cleaned == "." || path.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("unsafe relative path %q", relativePath)
	}
	return filepath.Join(rootPath, filepath.FromSlash(cleaned)), nil
}
