// Package enrich — фоновая задача library.enrich: одним проходом по
// файлам библиотеки вычисляются контентные хэши (xxh64 сырых байтов,
// второй слой идентичности личных данных чтения) и извлекаются аннотации
// из метаданных книг (FB2 title-info/annotation, EPUB dc:description).
// Создан на замену пары library.hash_files + library.annotations: они
// распаковывали каждый архив дважды (по разу на задачу), а разбор FB2
// токенизировал всю книгу ради аннотации из первых килобайт.
//
// Устройство:
//   - пул воркеров (BOOKCATALOG_ENRICH_ARCHIVE_WORKERS): один воркер =
//     один открытый архив со своим декомпрессором. LZMA/RAR/PPMd
//     однопоточны на поток, поэтому параллелизм возможен только между
//     архивами — N воркеров дают до N ядер декомпрессии;
//   - архивы обходятся потоково (archives.WalkEntries): solid-7z и RAR
//     распаковываются ровно один раз на архив независимо от числа записей;
//   - файл читается один раз: хэш считается по потоку, аннотация
//     разбирается из тех же байтов (FB2 — ранний обрыв после description,
//     EPUB — буфер с пределом); «дважды упакованные» книги (packed EPUB
//     и обёрнутые FB2 коллекций lib.rus.ec — см. content/nested.go)
//     распознаются по magic bytes и разбираются из вложенного контейнера,
//     хэш при этом всегда считается по сырым байтам записи;
//   - результаты пишутся батчами (одна транзакция на архив/порцию) с
//     size/mtime-гардой от гонки с импортом;
//   - задача возобновляема бесплатно: обработанные файлы выпадают из
//     выборок (хэш заполнен, annotation_checked = 1).
package enrich

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/google/uuid"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/metadata"
	"bookcatalog/internal/content"
	"bookcatalog/internal/convert"
	"bookcatalog/internal/cpulimit"
	"bookcatalog/internal/kosync"
)

// HashPrefix — префикс алгоритма в сохранённом хэше: смена алгоритма в
// будущем не смешает несовместимые значения. Хэш — идентичность хранимых
// байтов, а не логической книги (packed EPUB и epub-zip одной книги имеют
// разные хэши) — обоснование см. ARCHITECTURE.md, «Двухслойная идентичность
// личных данных».
const HashPrefix = "xxh64:"

// plainFilesBatchSize — размер порции выборки обычных файлов (keyset по id).
const plainFilesBatchSize = 500

// maxEPUBInMemorySize — предел чтения EPUB из архива в память для разбора
// OPF (EPUB — zip, парсеру нужен io.ReaderAt; записи архивов — только
// поток). Книги больше предела хэшируются, но остаются без аннотации.
const maxEPUBInMemorySize = 128 << 20 // 128 MiB

// streamBufferSize — буфер потокового чтения при хэшировании.
const streamBufferSize = 1 << 20 // 1 MiB

// progressReportInterval — как часто воркеры сообщают прогресс наружу.
const progressReportInterval = 5 * time.Second

// progressLogInterval — как часто прогресс пишется в журнал (Info).
const progressLogInterval = 30 * time.Second

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "enrich") }

// Repository — выборки файлов для обогащения и батч-запись результатов
// (реализация — catalog/sqlite).
type Repository interface {
	ListArchivesMissingEnrich(ctx context.Context, libraryID uuid.UUID) ([]string, error)
	ListEnrichFilesInArchive(ctx context.Context, libraryID uuid.UUID, archivePath string) ([]catalog.EnrichFile, error)
	ListPlainEnrichFiles(ctx context.Context, libraryID uuid.UUID, afterID uuid.UUID, limit int) ([]catalog.EnrichFile, error)
	CountEnrichFiles(ctx context.Context, libraryID uuid.UUID) (int64, error)
	SetMediaFileHashes(ctx context.Context, updates []catalog.MediaFileHashUpdate) (int, error)
	SetMediaFileDigests(ctx context.Context, batches []catalog.MediaFileDigestBatch) (int, error)
	SetPublicationAnnotations(ctx context.Context, updates []catalog.PublicationAnnotationUpdate) (int, error)
}

// LibraryRepository — источник корня библиотеки.
type LibraryRepository interface {
	Get(ctx context.Context, id uuid.UUID) (catalog.Library, error)
}

// Result — итог прогона обогащения библиотеки.
type Result struct {
	// Hashed — файлов, для которых хэш вычислен и записан.
	Hashed int `json:"hashed"`
	// Digested — файлов, для которых вычислен и записан partialMD5 для KOSync.
	Digested int `json:"digested"`
	// Annotated — публикаций, для которых аннотация извлечена (включая
	// «аннотации в файле нет» — запись помечается проверенной).
	Annotated int `json:"annotated"`
	// Failed — файлов с ошибкой чтения/разбора (остались необработанными,
	// следующий прогон попробует снова).
	Failed int `json:"failed"`
	// Bytes — сколько байтов книг прочитано (распакованных).
	Bytes int64 `json:"bytes"`
}

// ProgressFunc — колбэк прогресса: обработано файлов, всего файлов к
// обработке, прочитано байт. Вызывается периодически из одной горутины.
type ProgressFunc func(processed, total, bytes int64)

// Service — фоновый обогатитель библиотеки (хэши + аннотации).
type Service struct {
	files     Repository
	libraries LibraryRepository
	// workers — сколько архивов распаковывается одновременно
	// (BOOKCATALOG_ENRICH_ARCHIVE_WORKERS). Одновременных прогонов не
	// бывает: задачи library.enrich сериализованы менеджером задач
	// (Serial-группа), поэтому пул одного прогона — это и есть вся
	// фоновая нагрузка распаковки. Пул отделён от интерактивного
	// лимитера обложек: выдача картинок не ждёт фон.
	workers int
	// throttle — регулятор CPU (BOOKCATALOG_BACKGROUND_MAX_CPU_PERCENT):
	// воркеры притормаживают, когда процесс выбирает бюджет процессора.
	// nil — без ограничения.
	throttle *cpulimit.Monitor
	// opener открывает файл тем же путём, что и HTTP-выдача (content.Service):
	// нужен только для редких nested-обёрток, где байты в архиве отличаются от
	// отдаваемых. nil в тестах — nested-файлы остаются для следующего прогона.
	opener BookFileOpener
}

// BookFileOpener открывает нормализованный отдаваемый файл (реализация —
// content.Service.OpenFile).
type BookFileOpener interface {
	OpenFile(ctx context.Context, fileID uuid.UUID, format string) (content.File, error)
}

// SetContentOpener подключает открыватель отдаваемых файлов для расчёта
// дайджестов nested-файлов по реальным отдаваемым байтам.
func (service *Service) SetContentOpener(opener BookFileOpener) {
	service.opener = opener
}

// NewService создаёт сервис обогащения; workers < 1 приводится к 1,
// throttle может быть nil (без CPU-лимита).
func NewService(files Repository, libraries LibraryRepository, workers int, throttle *cpulimit.Monitor) *Service {
	if workers < 1 {
		workers = 1
	}
	return &Service{files: files, libraries: libraries, workers: workers, throttle: throttle}
}

// runState — атомарные счётчики прогона, общие для воркеров.
type runState struct {
	processed atomic.Int64
	hashed    atomic.Int64
	digested  atomic.Int64
	annotated atomic.Int64
	failed    atomic.Int64
	bytes     atomic.Int64
}

// workTask — единица работы пула: архив целиком или порция обычных файлов.
type workTask struct {
	archivePath string
	plainFiles  []catalog.EnrichFile
}

// EnrichLibrary обогащает все доступные файлы библиотеки, которым нужен
// хэш и/или аннотация. Возобновляема: повторный запуск продолжает с того
// же места (обработанные файлы выпадают из выборок).
func (service *Service) EnrichLibrary(ctx context.Context, libraryID uuid.UUID, progress ProgressFunc) (Result, error) {
	startedAt := time.Now()
	library, err := service.libraries.Get(ctx, libraryID)
	if err != nil {
		return Result{}, err
	}

	total, countErr := service.files.CountEnrichFiles(ctx, libraryID)
	switch {
	case countErr != nil:
		// Прогресс без знаменателя — не повод отменять многочасовой прогон.
		logger().WarnContext(ctx, "count enrich files failed, progress total unknown",
			"library_id", libraryID, "error", countErr)
		total = 0
	case total == 0:
		logger().InfoContext(ctx, "library enrich: nothing to do", "library_id", libraryID)
		return Result{}, nil
	}

	state := &runState{}
	stopProgress := service.startProgressLoop(ctx, libraryID, state, total, progress, startedAt)
	runErr := service.runWorkers(ctx, library, state)
	stopProgress()

	result := Result{
		Hashed:    int(state.hashed.Load()),
		Digested:  int(state.digested.Load()),
		Annotated: int(state.annotated.Load()),
		Failed:    int(state.failed.Load()),
		Bytes:     state.bytes.Load(),
	}
	if runErr != nil {
		return result, runErr
	}

	logger().InfoContext(ctx, "library enriched",
		"library_id", libraryID,
		"hashed", result.Hashed,
		"digested", result.Digested,
		"annotated", result.Annotated,
		"failed", result.Failed,
		"bytes", result.Bytes,
		"duration", time.Since(startedAt),
	)
	return result, nil
}

// runWorkers запускает производителя задач и пул воркеров, ждёт
// остановки. Первая фатальная ошибка (база, отмена) останавливает прогон;
// ошибки отдельных файлов/архивов фатальными не являются.
func (service *Service) runWorkers(ctx context.Context, library catalog.Library, state *runState) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		waitGroup sync.WaitGroup
		fatalErr  error
		fatalOnce sync.Once
	)
	fail := func(err error) {
		fatalOnce.Do(func() {
			fatalErr = err
			cancel()
		})
	}

	tasks := make(chan workTask, service.workers*2)
	go service.produceTasks(ctx, library, tasks, fail)

	for range service.workers {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			for task := range tasks {
				var err error
				if task.archivePath != "" {
					err = service.enrichArchive(ctx, library, task.archivePath, state)
				} else {
					err = service.enrichPlainBatch(ctx, library, task.plainFiles, state)
				}
				if err != nil {
					fail(err)
					return
				}
			}
		}()
	}
	waitGroup.Wait()

	if fatalErr != nil {
		return fatalErr
	}
	return nil
}

// produceTasks отправляет воркерам архивы (по одному на задачу), затем
// порции обычных файлов. Ошибка выборки фатальна для прогона.
func (service *Service) produceTasks(
	ctx context.Context,
	library catalog.Library,
	tasks chan<- workTask,
	fail func(error),
) {
	defer close(tasks)

	send := func(task workTask) bool {
		select {
		case tasks <- task:
			return true
		case <-ctx.Done():
			return false
		}
	}

	archivePaths, err := service.files.ListArchivesMissingEnrich(ctx, library.ID)
	if err != nil {
		fail(err)
		return
	}
	for _, archivePath := range archivePaths {
		if !send(workTask{archivePath: archivePath}) {
			return
		}
	}

	afterID := uuid.Nil
	for {
		files, err := service.files.ListPlainEnrichFiles(ctx, library.ID, afterID, plainFilesBatchSize)
		if err != nil {
			fail(err)
			return
		}
		if len(files) == 0 {
			return
		}
		if !send(workTask{plainFiles: files}) {
			return
		}
		afterID = files[len(files)-1].ID
	}
}

// startProgressLoop запускает периодическую отправку прогресса (колбэк)
// и в журнал. Возвращает функцию остановки; она же шлёт финальный снимок.
func (service *Service) startProgressLoop(
	ctx context.Context,
	libraryID uuid.UUID,
	state *runState,
	total int64,
	progress ProgressFunc,
	startedAt time.Time,
) func() {
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		logProgress := func() {
			elapsed := time.Since(startedAt)
			var megabytesPerSecond float64
			if seconds := elapsed.Seconds(); seconds > 0 {
				megabytesPerSecond = float64(state.bytes.Load()) / (1 << 20) / seconds
			}
			logger().InfoContext(ctx, "library enrich progress",
				"library_id", libraryID,
				"processed", state.processed.Load(),
				"total", total,
				"failed", state.failed.Load(),
				"mb_per_second", fmt.Sprintf("%.1f", megabytesPerSecond),
				"elapsed", elapsed.Round(time.Second),
			)
		}
		reportProgress := func() {
			if progress != nil {
				progress(state.processed.Load(), total, state.bytes.Load())
			}
		}
		reportTicker := time.NewTicker(progressReportInterval)
		logTicker := time.NewTicker(progressLogInterval)
		defer reportTicker.Stop()
		defer logTicker.Stop()
		for {
			select {
			case <-done:
				reportProgress()
				logProgress()
				return
			case <-reportTicker.C:
				reportProgress()
			case <-logTicker.C:
				logProgress()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-stopped
		})
	}
}

// enrichArchive обогащает файлы одного архива за один потоковый проход
// (см. archives.WalkEntries). Ошибка одной записи не прерывает архив;
// ошибка базы — фатальна для прогона.
func (service *Service) enrichArchive(
	ctx context.Context,
	library catalog.Library,
	archivePath string,
	state *runState,
) error {
	files, err := service.files.ListEnrichFilesInArchive(ctx, library.ID, archivePath)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return nil
	}

	fullPath, err := safeJoin(library.RootPath, archivePath)
	if err != nil {
		state.failed.Add(int64(len(files)))
		state.processed.Add(int64(len(files)))
		return nil
	}
	archive, err := archives.Open(fullPath)
	if err != nil {
		// Недоступный/битый архив — не ошибка прогона: файлы останутся
		// необработанными до следующего раза.
		logger().WarnContext(ctx, "enrich archive open failed",
			"library_id", library.ID, "archive", archivePath, "error", err)
		state.failed.Add(int64(len(files)))
		state.processed.Add(int64(len(files)))
		return nil
	}
	defer func() { _ = archive.Close() }()

	// Нужные записи по нормализованному имени (Entries отдаёт имена уже
	// нормализованными, каталожный inner_path нормализуем так же).
	needed := make(map[string]catalog.EnrichFile, len(files))
	for _, file := range files {
		needed[normalizeEntryName(file.InnerPath)] = file
	}

	collector := &updateCollector{}
	walkErr := archive.WalkEntries(func(entry archives.Entry, reader io.Reader) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, ok := needed[normalizeEntryName(entry.Name)]
		if !ok {
			// Запись не нужна: пропуск без чтения (для solid-архивов
			// распаковка мимо неё всё равно неизбежна, но однократна).
			return nil
		}
		delete(needed, normalizeEntryName(entry.Name))
		// Точка троттлинга — перед каждой книгой: декомпрессия записи
		// занимает заметное время, регулятор успевает среагировать.
		if err := service.throttle.Throttle(ctx); err != nil {
			return err
		}
		service.enrichOne(ctx, library, file, reader, collector, state)
		return nil
	})
	if walkErr != nil {
		return walkErr
	}

	if len(needed) > 0 {
		// Записи не найдены в архиве (каталог расходится с диском):
		// availability пересчитает refresh-задача.
		state.failed.Add(int64(len(needed)))
		state.processed.Add(int64(len(needed)))
		logger().WarnContext(ctx, "archive entries missing for enrich",
			"library_id", library.ID, "archive", archivePath, "missing", len(needed))
	}
	if err := collector.flush(ctx, service.files, state); err != nil {
		return err
	}
	logger().DebugContext(ctx, "archive enriched",
		"library_id", library.ID, "archive", archivePath, "files", len(files))
	return nil
}

// enrichPlainBatch обогащает порцию обычных файлов folder-источника.
func (service *Service) enrichPlainBatch(
	ctx context.Context,
	library catalog.Library,
	files []catalog.EnrichFile,
	state *runState,
) error {
	collector := &updateCollector{}
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := service.throttle.Throttle(ctx); err != nil {
			return err
		}
		fullPath, err := safeJoin(library.RootPath, file.RelativePath)
		if err != nil {
			state.failed.Add(1)
			state.processed.Add(1)
			continue
		}
		diskFile, err := os.Open(fullPath)
		if err != nil {
			logger().WarnContext(ctx, "enrich plain file open failed",
				"library_id", library.ID, "path", file.RelativePath, "error", err)
			state.failed.Add(1)
			state.processed.Add(1)
			continue
		}
		service.enrichOne(ctx, library, file, diskFile, collector, state)
		_ = diskFile.Close()
	}
	return collector.flush(ctx, service.files, state)
}

// enrichOne читает один файл/запись один раз: хэш по потоку + аннотация
// из тех же байтов. Результаты складываются в collector; ошибки чтения и
// разбора фиксируются в state и не прерывают прогон.
func (service *Service) enrichOne(
	ctx context.Context,
	library catalog.Library,
	file catalog.EnrichFile,
	reader io.Reader,
	collector *updateCollector,
	state *runState,
) {
	location := file.RelativePath
	if location == "" {
		location = file.InnerPath
	}

	hasher := xxhash.New()
	writers := []io.Writer{hasher}
	var partialSampler *kosync.PartialMD5Sampler
	var txtBuf *cappedBuffer
	// «Двойная упаковка» (fb2/epub внутри zip/gzip/7z/rar-обёртки) — единственный
	// случай, когда OpenFile отдаёт не те байты, что лежат в записи архива.
	var isNestedWrapper bool
	input := reader
	if file.NeedDigests {
		// partialMD5 дайджеста для KOSync собирается в том же проходе потока.
		partialSampler = kosync.NewPartialMD5Sampler()
		writers = append(writers, partialSampler)
		if file.Format == "txt" || file.Format == "md" {
			// Для txt/md сервер дополнительно отдаёт сконвертированный FB2
			// (?convert=fb2) — буферизуем вход до лимита конвертера, чтобы
			// посчитать дайджест и этого варианта без повторного чтения.
			txtBuf = &cappedBuffer{limit: convert.MaxInputBytes}
			writers = append(writers, txtBuf)
		}
		buffered := bufio.NewReaderSize(reader, 4096)
		head, _ := buffered.Peek(sniffLen)
		isNestedWrapper = isNestedContainer(archives.DetectFormatHeader(head), file.Format)
		input = buffered
	}
	hashSink := io.MultiWriter(writers...)
	wantAnnotation := file.NeedAnnotation && isAnnotationExtractable(file.Format)

	readBytes, annotation, err := readAndExtract(input, hashSink, file.Format, wantAnnotation)
	state.bytes.Add(readBytes)
	if err != nil {
		logger().WarnContext(ctx, "enrich file failed",
			"library_id", library.ID, "file", location, "error", err)
		state.failed.Add(1)
		state.processed.Add(1)
		return
	}
	if annotation.err != nil {
		// Аннотация не разобралась, но файл прочитан: хэш записываем,
		// аннотацию повторит следующий прогон.
		logger().WarnContext(ctx, "extract annotation failed",
			"library_id", library.ID, "file", location, "error", annotation.err)
		state.failed.Add(1)
	}

	if file.NeedHash {
		collector.hashUpdates = append(collector.hashUpdates, catalog.MediaFileHashUpdate{
			FileID:        file.ID,
			Hash:          HashPrefix + hex.EncodeToString(hasher.Sum(nil)),
			ExpectedSize:  file.Size,
			ExpectedMtime: file.Mtime,
		})
	}
	if file.NeedDigests {
		if isNestedWrapper {
			// Отдача распакует обёртку в OpenFile — partialMD5 должен считаться
			// уже от распакованных байтов, а не от zip/gzip-обёртки. Файлов таких
			// немного, читаем через штатный OpenFile (один на файл, без цикла по
			// всему архиву).
			service.appendOpenedFileDigests(ctx, file, collector)
		} else {
			items := []catalog.MediaFileDigestItem{
				{Kind: catalog.DigestKindPartial, Digest: partialSampler.Hex()},
				{Kind: catalog.DigestKindFilename, Digest: kosync.FilenameMD5(location)},
			}
			if txtBuf != nil && !txtBuf.exceeded {
				baseName := path.Base(strings.ReplaceAll(location, "\\", "/"))
				converted, convErr := convertServedFB2(file.Format, txtBuf.buf.Bytes(), baseName)
				if convErr != nil {
					logger().DebugContext(ctx, "enrich converted FB2 digest skipped", "file", location, "error", convErr)
				} else {
					if fb2Partial, perr := kosync.PartialMD5(bytes.NewReader(converted)); perr == nil {
						items = append(items, catalog.MediaFileDigestItem{Kind: catalog.DigestKindPartialFB2, Digest: fb2Partial})
					}
					fb2Name := strings.TrimSuffix(baseName, path.Ext(baseName)) + ".fb2"
					items = append(items, catalog.MediaFileDigestItem{Kind: catalog.DigestKindFilenameFB2, Digest: kosync.FilenameMD5(fb2Name)})
				}
			}
			collector.digestUpdates = append(collector.digestUpdates, catalog.MediaFileDigestBatch{
				FileID:        file.ID,
				ExpectedSize:  file.Size,
				ExpectedMtime: file.Mtime,
				Items:         items,
			})
		}
	}
	if wantAnnotation && annotation.err == nil {
		collector.annotationUpdates = append(collector.annotationUpdates, catalog.PublicationAnnotationUpdate{
			PublicationID: file.PublicationID,
			FileID:        file.ID,
			Annotation:    annotation.text,
			ExpectedSize:  file.Size,
			ExpectedMtime: file.Mtime,
		})
	}
	state.processed.Add(1)
}

// convertServedFB2 повторяет точную конвертацию HTTP-слоя (?convert=fb2):
// тот же детерминированный конвертер и тот же заголовок из имени файла.
func convertServedFB2(format string, data []byte, baseName string) ([]byte, error) {
	title := convert.BookTitleFromFileName(baseName)
	switch format {
	case "txt":
		return convert.TXTToFB2(data, title)
	case "md":
		return convert.MDToFB2(data, title)
	default:
		return nil, fmt.Errorf("unsupported conversion format %q", format)
	}
}

// appendOpenedFileDigests считает дайджесты файла через content.OpenFile
// (ровно те байты, которые клиент скачивает) для nested-обёрток. При ReaderAt
// partialMD5 читает максимум 12 КиБ точечными чтениями. При ошибке батч не
// пишется — следующий прогон повторит файл.
func (service *Service) appendOpenedFileDigests(ctx context.Context, file catalog.EnrichFile, collector *updateCollector) {
	if service.opener == nil {
		return
	}
	opened, err := service.opener.OpenFile(ctx, file.ID, "")
	if err != nil {
		logger().WarnContext(ctx, "enrich open served file for digest failed", "file_id", file.ID, "error", err)
		return
	}
	defer opened.Reader.Close()

	var partial string
	if opened.ReaderAt != nil {
		partial, err = kosync.PartialMD5ReaderAt(opened.ReaderAt, opened.Size)
	} else {
		partial, err = kosync.PartialMD5(opened.Reader)
	}
	if err != nil {
		logger().WarnContext(ctx, "enrich served partialMD5 failed", "file_id", file.ID, "error", err)
		return
	}
	collector.digestUpdates = append(collector.digestUpdates, catalog.MediaFileDigestBatch{
		FileID:        file.ID,
		ExpectedSize:  file.Size,
		ExpectedMtime: file.Mtime,
		Items: []catalog.MediaFileDigestItem{
			{Kind: catalog.DigestKindPartial, Digest: partial},
			{Kind: catalog.DigestKindFilename, Digest: kosync.FilenameMD5(opened.Name)},
		},
	})
}

// cappedBuffer копит до limit+1 байт потока (для определения превышения
// лимита конвертера), не нарушая общий счётчик прочитанных байтов.
type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := b.limit + 1 - b.buf.Len()
	if remaining <= 0 {
		b.exceeded = true
		return n, nil
	}
	if len(p) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		b.exceeded = true
	} else {
		_, _ = b.buf.Write(p)
	}
	return n, nil
}

// extractedAnnotation — итог разбора аннотации одного файла.
type extractedAnnotation struct {
	text string
	err  error
}

// countingWriter считает байты, прошедшие в хэшер (учёт прогресса).
type countingWriter struct {
	writer io.Writer
	count  int64
}

func (writer *countingWriter) Write(value []byte) (int, error) {
	written, err := writer.writer.Write(value)
	writer.count += int64(written)
	return written, err
}

// readAndExtract дочитывает поток до конца, считая xxh64, и по пути
// извлекает аннотацию (если wantAnnotation): FB2 разбирается потоково с
// ранним обрывом после description, EPUB буферизуется с пределом. Книги
// в «двойной упаковке» (packed EPUB и обёрнутые FB2 коллекций lib.rus.ec —
// см. content/nested.go) распознаются по magic bytes и разбираются из
// вложенного контейнера. Возвращает число прочитанных байтов.
func readAndExtract(
	reader io.Reader,
	hasher io.Writer,
	format string,
	wantAnnotation bool,
) (int64, extractedAnnotation, error) {
	counter := &countingWriter{writer: hasher}
	var annotation extractedAnnotation
	buffer := make([]byte, streamBufferSize)

	switch {
	case wantAnnotation && format == "fb2":
		// Сниффинг первых байт: fb2 может оказаться завёрнутым в
		// zip/gzip/7z-обёртку — потоковый XML-разбор такого потока упал бы
		// навсегда (запись оставалась бы annotation_checked = 0).
		buffered := bufio.NewReader(reader)
		head, _ := buffered.Peek(sniffLen)
		if kind := archives.DetectFormatHeader(head); isNestedContainer(kind, "fb2") {
			data, err := readCapped(buffered, counter)
			if err != nil {
				return counter.count, annotation, err
			}
			if len(data) > maxEPUBInMemorySize {
				// Хэш обязан покрыть весь файл, даже если обёртка
				// слишком велика для разбора в память.
				if _, err := io.CopyBuffer(counter, buffered, buffer); err != nil {
					return counter.count, annotation, fmt.Errorf("hash stream: %w", err)
				}
			}
			annotation.err = extractNestedAnnotation(data, kind, "fb2", &annotation)
			return counter.count, annotation, nil
		}
		// Аннотация живёт в начале файла: парсер читает через tee в хэшер
		// и останавливается на конце description, остаток докапывается
		// в хэшер напрямую — тело книги не токенизируется.
		tee := io.TeeReader(buffered, counter)
		annotation.text, annotation.err = metadata.ParseFB2Annotation(tee)
		if _, err := io.CopyBuffer(counter, buffered, buffer); err != nil {
			return counter.count, annotation, fmt.Errorf("hash stream: %w", err)
		}
		return counter.count, annotation, nil

	case wantAnnotation && format == "epub":
		data, err := readCapped(reader, counter)
		if err != nil {
			return counter.count, annotation, err
		}
		if len(data) > maxEPUBInMemorySize {
			// Слишком большой для разбора в память: хэш досчитываем
			// потоково, аннотацию пропускаем.
			if _, err := io.CopyBuffer(counter, reader, buffer); err != nil {
				return counter.count, annotation, fmt.Errorf("hash stream: %w", err)
			}
			annotation.err = fmt.Errorf("EPUB entry exceeds %d bytes", maxEPUBInMemorySize)
			return counter.count, annotation, nil
		}
		parsed, err := metadata.ParseEPUB(bytes.NewReader(data), int64(len(data)))
		if err == nil {
			annotation.text = parsed.Annotation
			return counter.count, annotation, nil
		}
		// Обычный EPUB-zip не разобрался: возможно, это packed EPUB —
		// дерево книги или вложенная книга в контейнере 7z/rar/zip
		// (lib.rus.ec). Исходная ошибка ParseEPUB информативнее, если и
		// вложенный разбор не удался.
		if nestedErr := extractNestedAnnotation(data, archives.DetectFormatHeader(head(data)), "epub", &annotation); nestedErr != nil {
			annotation.err = err
		}
		return counter.count, annotation, nil

	default:
		if _, err := io.CopyBuffer(counter, reader, buffer); err != nil {
			return counter.count, annotation, fmt.Errorf("hash stream: %w", err)
		}
		return counter.count, annotation, nil
	}
}

// sniffLen — сколько первых байт читается для определения формата
// (см. archives.DetectFormatHeader).
const sniffLen = 8

// head возвращает первые sniffLen байт буфера.
func head(data []byte) []byte {
	if len(data) > sniffLen {
		return data[:sniffLen]
	}
	return data
}

// isNestedContainer — признак «двойной упаковки» по формату контейнера
// (логика content.normalizeBookFile): 7z/rar/gzip/bzip2/xz — всегда
// обёртка; zip — обёртка только для fb2 (EPUB сам является zip).
func isNestedContainer(kind archives.Format, format string) bool {
	switch kind {
	case archives.FormatSevenZIP, archives.FormatRAR,
		archives.FormatGzip, archives.FormatBzip2, archives.FormatXZ:
		return true
	case archives.FormatZIP:
		return format == "fb2"
	default:
		return false
	}
}

// readCapped читает поток в буфер с пределом maxEPUBInMemorySize+1,
// прогоняя прочитанное через counter (хэш).
func readCapped(reader io.Reader, counter *countingWriter) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxEPUBInMemorySize+1))
	if err != nil {
		return data, fmt.Errorf("read book: %w", err)
	}
	if _, err := counter.Write(data); err != nil {
		return data, fmt.Errorf("hash book buffer: %w", err)
	}
	return data, nil
}

// extractNestedAnnotation извлекает аннотацию из «дважды упакованной»
// книги: буфер сырых байтов записи (обёртка) открывается как архив, книга
// ищется внутри — одиночная запись нужного формата либо (для EPUB)
// распакованное дерево. ZIP разбирается в памяти, остальные контейнеры
// сбрасываются во временный файл (archives работает по путям).
func extractNestedAnnotation(data []byte, kind archives.Format, format string, annotation *extractedAnnotation) error {
	if len(data) > maxEPUBInMemorySize {
		return fmt.Errorf("nested container exceeds %d bytes", maxEPUBInMemorySize)
	}

	source, err := openNestedSource(data, kind)
	if err != nil {
		return err
	}
	defer source.cleanup()

	// 1) Обёртка с единственной книжной записью нужного формата.
	if entry, ok := singleNestedBookEntry(source.entries, format, kind); ok {
		reader, err := source.open(entry)
		if err != nil {
			return fmt.Errorf("open nested entry %q: %w", entry, err)
		}
		defer reader.Close()
		switch format {
		case "fb2":
			annotation.text, err = metadata.ParseFB2Annotation(reader)
			return err
		default:
			bookData, err := io.ReadAll(io.LimitReader(reader, maxEPUBInMemorySize+1))
			if err != nil {
				return fmt.Errorf("read nested book %q: %w", entry, err)
			}
			if len(bookData) > maxEPUBInMemorySize {
				return fmt.Errorf("nested book %q exceeds %d bytes", entry, maxEPUBInMemorySize)
			}
			parsed, err := metadata.ParseEPUB(bytes.NewReader(bookData), int64(len(bookData)))
			if err != nil {
				return err
			}
			annotation.text = parsed.Annotation
			return nil
		}
	}

	// 2) Дерево EPUB внутри контейнера (packed EPUB lib.rus.ec).
	if format == "epub" {
		annotation.text, err = metadata.ParseEPUBTreeAnnotation(source.entries, source.open)
		return err
	}
	return fmt.Errorf("no %s book found in nested container", format)
}

// nestedSource — доступ к содержимому вложенного контейнера: пути записей
// и функция открытия. cleanup освобождает ресурсы (временный файл).
type nestedSource struct {
	entries []string
	open    func(name string) (io.ReadCloser, error)
	cleanup func()
}

// openNestedSource открывает буфер обёртки как архив: ZIP — в памяти,
// остальные форматы — через временный файл (archives.Open работает
// по путям, а вложенный 7z/rar требует произвольного доступа).
func openNestedSource(data []byte, kind archives.Format) (*nestedSource, error) {
	if kind == archives.FormatZIP {
		reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("open nested ZIP: %w", err)
		}
		entries := make([]string, 0, len(reader.File))
		byName := make(map[string]*zip.File, len(reader.File))
		for _, file := range reader.File {
			if file.FileInfo().IsDir() {
				continue
			}
			entries = append(entries, file.Name)
			byName[file.Name] = file
		}
		return &nestedSource{
			entries: entries,
			open: func(name string) (io.ReadCloser, error) {
				file, ok := byName[name]
				if !ok {
					return nil, fmt.Errorf("nested entry %q not found", name)
				}
				return file.Open()
			},
			cleanup: func() {},
		}, nil
	}

	temp, err := os.CreateTemp("", "bookcatalog-enrich-nested-*")
	if err != nil {
		return nil, fmt.Errorf("create nested spool: %w", err)
	}
	tempPath := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	if _, err := temp.Write(data); err != nil {
		cleanup()
		return nil, fmt.Errorf("spool nested container: %w", err)
	}
	if err := temp.Close(); err != nil {
		cleanup()
		return nil, fmt.Errorf("close nested spool: %w", err)
	}

	archive, err := archives.Open(tempPath)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("open nested container: %w", err)
	}
	entries := make([]string, 0)
	for _, entry := range archive.Entries() {
		if !entry.IsDir {
			entries = append(entries, entry.Name)
		}
	}
	return &nestedSource{
		entries: entries,
		open:    archive.OpenEntry,
		cleanup: func() {
			_ = archive.Close()
			_ = os.Remove(tempPath)
		},
	}, nil
}

// singleNestedBookEntry ищет единственную книжную запись нужного формата
// в обёртке (логика content.singleBookEntry). Для потокового сжатия
// (gzip/bzip2/xz) имя записи формата не несёт — принимается единственная
// запись контейнера.
func singleNestedBookEntry(entries []string, format string, kind archives.Format) (string, bool) {
	suffix := "." + format
	found := ""
	for _, entry := range entries {
		if strings.HasSuffix(strings.ToLower(entry), suffix) {
			if found != "" {
				return "", false // книжных записей несколько — не обёртка
			}
			found = entry
		}
	}
	if found != "" {
		return found, true
	}
	switch kind {
	case archives.FormatGzip, archives.FormatBzip2, archives.FormatXZ:
		if len(entries) == 1 {
			return entries[0], true
		}
	}
	return "", false
}

// isAnnotationExtractable — форматы с разбираемыми метаданными.
func isAnnotationExtractable(format string) bool {
	return format == "fb2" || format == "epub"
}

// updateCollector копит батч обновлений одной порции (архив/пачка файлов).
type updateCollector struct {
	hashUpdates       []catalog.MediaFileHashUpdate
	digestUpdates     []catalog.MediaFileDigestBatch
	annotationUpdates []catalog.PublicationAnnotationUpdate
}

// flush пишет накопленное тремя транзакциями (хэши, дайджесты KOSync,
// аннотации) и наращивает счётчики применённых записей.
func (collector *updateCollector) flush(ctx context.Context, repository Repository, state *runState) error {
	if len(collector.hashUpdates) > 0 {
		applied, err := repository.SetMediaFileHashes(ctx, collector.hashUpdates)
		if err != nil {
			return err
		}
		state.hashed.Add(int64(applied))
		collector.hashUpdates = nil
	}
	if len(collector.digestUpdates) > 0 {
		applied, err := repository.SetMediaFileDigests(ctx, collector.digestUpdates)
		if err != nil {
			return err
		}
		state.digested.Add(int64(applied))
		collector.digestUpdates = nil
	}
	if len(collector.annotationUpdates) > 0 {
		applied, err := repository.SetPublicationAnnotations(ctx, collector.annotationUpdates)
		if err != nil {
			return err
		}
		state.annotated.Add(int64(applied))
		collector.annotationUpdates = nil
	}
	return nil
}

// normalizeEntryName повторяет нормализацию имён записей archives:
// обратные слэши Windows-упаковщиков заменяются на "/", путь очищается.
func normalizeEntryName(name string) string {
	return path.Clean(strings.ReplaceAll(name, "\\", "/"))
}

// safeJoin строит путь внутри корня библиотеки с traversal-защитой.
func safeJoin(rootPath, relativePath string) (string, error) {
	cleaned := path.Clean(strings.ReplaceAll(relativePath, "\\", "/"))
	if cleaned == "." || path.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("unsafe relative path %q", relativePath)
	}
	return filepath.Join(rootPath, filepath.FromSlash(cleaned)), nil
}
