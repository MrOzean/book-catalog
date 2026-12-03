// Package filehash — фоновое вычисление контентных хэшей media-файлов
// (задача library.hash_files). Хэш — xxh64 сырых байтов книги: криптостойкость
// не нужна, нужна скорость (терабайты коллекций); xxh64 на порядки быстрее
// диска, поэтому узким местом остаётся только чтение.
//
// Хэш — второй слой идентичности личных данных чтения: по нему reconciler
// перепривязывает прогресс/статусы, осиротевшие после переименования файла
// или пересоздания библиотеки. Импорт хэши не считает (полное чтение файла
// как минимум удвоит I/O сканирования) — эта задача догоняет фоном и возобновляется
// бесплатно: признак невычисленного хэша — пустая колонка media_files.hash.
//
// Архивы обрабатываются блочно: архив на несколько гигабайт открывается
// один раз, записи хэшируются одним проходом в порядке архива (для solid-7z
// это единственный разумный способ — случайный доступ распаковывал бы
// блок с начала на каждую запись).
package filehash

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/google/uuid"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/iolimit"
)

// HashPrefix — префикс алгоритма в сохранённом хэше: смена алгоритма в
// будущем не смешает несовместимые значения.
const HashPrefix = "xxh64:"

// plainFilesBatchSize — размер порции выборки обычных файлов (keyset по id).
const plainFilesBatchSize = 500

// hashBufferSize — буфер потокового чтения файла при хэшировании.
const hashBufferSize = 1 << 20 // 1 MiB

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "filehash") }

// MediaFileRepository — выборки и запись хэшей (реализация — catalog/sqlite).
type MediaFileRepository interface {
	ListArchivesMissingHash(ctx context.Context, libraryID uuid.UUID) ([]string, error)
	ListMediaFilesMissingHashInArchive(ctx context.Context, libraryID uuid.UUID, archivePath string) ([]catalog.MediaFile, error)
	ListPlainMediaFilesMissingHash(ctx context.Context, libraryID uuid.UUID, afterID uuid.UUID, limit int) ([]catalog.MediaFile, error)
	SetMediaFileHash(ctx context.Context, fileID uuid.UUID, hash string, expectedSize int64, expectedMtime time.Time) (bool, error)
}

// LibraryRepository — источник корня библиотеки.
type LibraryRepository interface {
	Get(ctx context.Context, id uuid.UUID) (catalog.Library, error)
}

// Result — итог прогона хэширования библиотеки.
type Result struct {
	// Hashed — файлов, для которых хэш вычислен и записан.
	Hashed int `json:"hashed"`
	// Failed — файлов с ошибкой чтения/распаковки (остались без хэша,
	// следующий прогон попробует снова).
	Failed int `json:"failed"`
}

// Service — фоновый вычислитель контентных хэшей библиотеки.
type Service struct {
	files     MediaFileRepository
	libraries LibraryRepository
	// limiter — общий с обложками/ресурсами лимитер распаковок: прогон
	// хэширования не должен конкурировать с интерактивной выдачей за диск.
	limiter *iolimit.Limiter
}

// NewService создаёт сервис хэширования; limiter может быть nil.
func NewService(files MediaFileRepository, libraries LibraryRepository, limiter *iolimit.Limiter) *Service {
	return &Service{files: files, libraries: libraries, limiter: limiter}
}

// HashLibrary вычисляет и записывает хэши всех доступных файлов библиотеки,
// у которых они ещё не вычислены. Возобновляема: повторный запуск продолжает
// с того же места (обработанные файлы выпадают из выборок).
func (service *Service) HashLibrary(ctx context.Context, libraryID uuid.UUID) (Result, error) {
	startedAt := time.Now()
	library, err := service.libraries.Get(ctx, libraryID)
	if err != nil {
		return Result{}, err
	}

	result := Result{}
	if err := service.hashPlainFiles(ctx, library, &result); err != nil {
		return result, err
	}
	if err := service.hashArchives(ctx, library, &result); err != nil {
		return result, err
	}

	logger().InfoContext(ctx, "library files hashed",
		"library_id", libraryID,
		"hashed", result.Hashed,
		"failed", result.Failed,
		"duration", time.Since(startedAt),
	)
	return result, nil
}

// hashPlainFiles хэширует обычные файлы folder-источников порциями с
// keyset-курсором по id.
func (service *Service) hashPlainFiles(ctx context.Context, library catalog.Library, result *Result) error {
	afterID := uuid.Nil
	for {
		files, err := service.files.ListPlainMediaFilesMissingHash(ctx, library.ID, afterID, plainFilesBatchSize)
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
			hash, err := hashFile(fullPath)
			if err != nil {
				logger().WarnContext(ctx, "hash plain file failed",
					"library_id", library.ID, "path", file.RelativePath, "error", err)
				result.Failed++
				continue
			}
			if err := service.storeHash(ctx, file, hash, result); err != nil {
				return err
			}
		}
		afterID = files[len(files)-1].ID
	}
}

// hashArchives хэширует файлы архивных источников блочно: один архив —
// одно открытие, записи читаются в порядке архива.
func (service *Service) hashArchives(ctx context.Context, library catalog.Library, result *Result) error {
	archivePaths, err := service.files.ListArchivesMissingHash(ctx, library.ID)
	if err != nil {
		return err
	}
	for _, archivePath := range archivePaths {
		if err := ctx.Err(); err != nil {
			return err
		}
		files, err := service.files.ListMediaFilesMissingHashInArchive(ctx, library.ID, archivePath)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			continue
		}
		if err := service.hashArchive(ctx, library, archivePath, files, result); err != nil {
			return err
		}
	}
	return nil
}

// hashArchive хэширует нужные записи одного архива за один проход. Записи
// обходятся в порядке архива (Entries), что для solid-7z и RAR — единственный
// дешёвый порядок: случайный доступ распаковывал бы поток с начала на каждую
// запись. Ошибка одной записи не прерывает архив.
func (service *Service) hashArchive(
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
		// Недоступный/битый архив — не ошибка прогона: файлы останутся без
		// хэша до следующего раза.
		logger().WarnContext(ctx, "hash archive open failed",
			"library_id", library.ID, "archive", archivePath, "error", err)
		result.Failed += len(files)
		return nil
	}
	defer func() { _ = archive.Close() }()

	// Нужные записи по нормализованному имени: Entries отдаёт имена уже
	// нормализованными (см. archives), каталожный inner_path нормализуем
	// так же.
	needed := make(map[string]catalog.MediaFile, len(files))
	for _, file := range files {
		needed[normalizeEntryName(file.InnerPath)] = file
	}

	hashedBefore := result.Hashed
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

		hash, err := hashArchiveEntry(archive, entry.Name)
		if err != nil {
			logger().WarnContext(ctx, "hash archive entry failed",
				"library_id", library.ID, "archive", archivePath, "entry", entry.Name, "error", err)
			result.Failed++
			continue
		}
		if err := service.storeHash(ctx, file, hash, result); err != nil {
			return err
		}
	}

	// Записи, не найденные в архиве (каталог расходится с диском): считаем
	// ошибками, availability пересчитает refresh-задача.
	if len(needed) > 0 {
		result.Failed += len(needed)
		logger().WarnContext(ctx, "archive entries missing for hashing",
			"library_id", library.ID, "archive", archivePath, "missing", len(needed))
	}
	logger().DebugContext(ctx, "archive hashed",
		"library_id", library.ID, "archive", archivePath, "hashed", result.Hashed-hashedBefore)
	return nil
}

// storeHash записывает вычисленный хэш с защитой от гонки с импортом
// (size/mtime строки должны совпадать с прочитанными).
func (service *Service) storeHash(
	ctx context.Context,
	file catalog.MediaFile,
	hash string,
	result *Result,
) error {
	stored, err := service.files.SetMediaFileHash(ctx, file.ID, hash, file.Size, file.Mtime)
	if err != nil {
		return err
	}
	if stored {
		result.Hashed++
	}
	// !stored — файл изменился импортом между чтением и записью: хэш
	// пересчитает следующий прогон.
	return nil
}

// acquire занимает слот общего лимитера распаковок (если он задан).
func (service *Service) acquire(ctx context.Context) (func(), error) {
	if service.limiter == nil {
		return func() {}, nil
	}
	return service.limiter.Acquire(ctx)
}

// hashFile считает xxh64 обычного файла потоковым чтением.
func hashFile(fullPath string) (string, error) {
	file, err := os.Open(fullPath)
	if err != nil {
		return "", fmt.Errorf("open file: %w", err)
	}
	defer file.Close()
	return hashReader(file)
}

// hashArchiveEntry считает xxh64 записи архива.
func hashArchiveEntry(archive archives.Archive, name string) (string, error) {
	reader, err := archive.OpenEntry(name)
	if err != nil {
		return "", fmt.Errorf("open archive entry: %w", err)
	}
	defer reader.Close()
	return hashReader(reader)
}

// hashReader считает xxh64 потока с префиксом алгоритма.
func hashReader(reader io.Reader) (string, error) {
	hasher := xxhash.New()
	buffer := make([]byte, hashBufferSize)
	if _, err := io.CopyBuffer(hasher, reader, buffer); err != nil {
		return "", fmt.Errorf("hash stream: %w", err)
	}
	return HashPrefix + hex.EncodeToString(hasher.Sum(nil)), nil
}

// normalizeEntryName повторяет нормализацию имён записей archives:
// обратные слэши Windows-упаковщиков заменяются на "/", путь очищается.
func normalizeEntryName(name string) string {
	return path.Clean(strings.ReplaceAll(name, "\\", "/"))
}

// safeJoin строит путь внутри корня библиотеки с traversal-защитой
// (аналог content.safeJoin; корень и относительный путь — как в каталоге).
func safeJoin(rootPath, relativePath string) (string, error) {
	cleaned := path.Clean(strings.ReplaceAll(relativePath, "\\", "/"))
	if cleaned == "." || path.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("unsafe relative path %q", relativePath)
	}
	return filepath.Join(rootPath, filepath.FromSlash(cleaned)), nil
}
