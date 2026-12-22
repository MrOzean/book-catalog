package importing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// PublicationRepository — доступ слоя импорта к хранилищу публикаций:
// сессии импорта, статистика, выборки и очистка истории поколений.
type PublicationRepository interface {
	BeginImport(ctx context.Context, libraryID uuid.UUID) (catalog.PublicationImportSession, error)
	FailImport(ctx context.Context, generation catalog.ImportGeneration, reason string) error
	SetImportSkipped(ctx context.Context, generationID uuid.UUID, skipped int) error
	RecoverInterruptedImports(ctx context.Context) (int, error)
	LibraryStats(ctx context.Context, libraryID uuid.UUID) (catalog.LibraryStats, error)
	ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error)
	// ListSeriesPublications — все доступные публикации серии в библиотеке
	// (выбор «следующего тома» для предзагрузки читалкой).
	ListSeriesPublications(ctx context.Context, libraryID uuid.UUID, sortSeriesName string) ([]catalog.Publication, error)
	GetMediaFile(ctx context.Context, fileID uuid.UUID) (catalog.MediaFile, uuid.UUID, error)
	UpdateAvailabilityByArchives(ctx context.Context, libraryID uuid.UUID, presentArchives []string) (catalog.AvailabilityRefreshResult, error)
	ListGenerations(ctx context.Context, query catalog.ImportGenerationQuery) (catalog.ImportGenerationPage, error)
	ListScanIssues(ctx context.Context, query catalog.ScanIssueQuery) (catalog.ScanIssuePage, error)
	CleanupImportGenerations(ctx context.Context, request catalog.ImportGenerationCleanupRequest) (int64, error)
	CleanupScanIssues(ctx context.Context, request catalog.ScanIssueCleanupRequest) (int64, error)
}

// FolderScanner обходит folder-источник библиотеки и публикует найденные
// книги и проблемы сканирования через колбэки emit-функций.
type FolderScanner interface {
	Scan(
		ctx context.Context,
		rootPath string,
		options catalog.ImportOptions,
		emitPublication func(publication catalog.Publication) error,
		emitIssue func(issue catalog.ScanIssue) error,
	) error
}

// ComicScanner обходит folder-источник комикс-библиотеки с учётом её
// parser-профиля (manga, comic, comic_vine).
type ComicScanner interface {
	Scan(
		ctx context.Context,
		library catalog.Library,
		options catalog.ImportOptions,
		emitPublication func(publication catalog.Publication) error,
		emitIssue func(issue catalog.ScanIssue) error,
	) error
}

// INPXScanner разбирает .inpx-каталог библиотеки. Физические книжные архивы
// при этом не открываются; ссылки на них сохраняются в файловом локаторе.
type INPXScanner interface {
	Scan(
		ctx context.Context,
		catalogPath string,
		rootPath string,
		options catalog.ImportOptions,
		emitPublication func(publication catalog.Publication) error,
		emitIssue func(issue catalog.ScanIssue) error,
	) (INPXScanSummary, error)
}

// SearchSync синхронизирует поисковый индекс библиотеки после импорта.
type SearchSync interface {
	SyncLibrary(ctx context.Context, libraryID uuid.UUID) error
}

// Service — прикладной сервис импорта библиотек: запускает сканирование
// источника, ведёт сессию поколения, публикует результат и обновляет
// поисковый индекс. Живое состояние импортов держит в памяти (tracker).
type Service struct {
	libraries    catalog.LibraryRepository
	publications PublicationRepository
	scanner      FolderScanner
	comicScanner ComicScanner
	inpxScanner  INPXScanner
	searchSync   SearchSync
	tracker      *importTracker
	logger       *slog.Logger
	// checkpointTrigger — внеочередной чекпоинт WAL после завершения
	// импорта (maintenance.Service.TriggerAsync): авточекпоинт на коммитах
	// отключён, и накопленный за импорт WAL сбрасывается сразу, а не по
	// расписанию. nil — без триггера.
	checkpointTrigger func()
}

// NewService собирает Service; searchSync опционален (varargs ради
// обратной совместимости конструктора). comicScanner обязателен для
// импорта библиотек с kind=comics (для книжных сценариев допускается nil).
func NewService(
	libraries catalog.LibraryRepository,
	publications PublicationRepository,
	scanner FolderScanner,
	comicScanner ComicScanner,
	inpxScanner INPXScanner,
	searchSync ...SearchSync,
) *Service {
	service := &Service{
		libraries:    libraries,
		publications: publications,
		scanner:      scanner,
		comicScanner: comicScanner,
		inpxScanner:  inpxScanner,
		tracker:      newImportTracker(),
		logger:       slog.Default(),
	}
	if len(searchSync) != 0 {
		service.searchSync = searchSync[0]
	}
	return service
}

// SetCheckpointTrigger регистрирует колбэк внеочередного чекпоинта WAL,
// вызываемый после завершения импорта (успешного или нет).
func (service *Service) SetCheckpointTrigger(trigger func()) {
	service.checkpointTrigger = trigger
}

// ImportLibrary импортирует библиотеку целиком: открывает сессию поколения,
// сканирует источник (folder или INPX), фиксирует результат коммитом либо
// откатывает его и помечает поколение failed.
func (service *Service) ImportLibrary(ctx context.Context, request catalog.ImportLibraryRequest) (catalog.ImportResult, error) {
	if request.LibraryID == uuid.Nil {
		return catalog.ImportResult{}, catalog.ValidationError("libraryId is required")
	}
	library, err := service.libraries.Get(ctx, request.LibraryID)
	if err != nil {
		return catalog.ImportResult{}, err
	}
	options, err := request.NormalizedOptionsForKind(library.Kind)
	if err != nil {
		return catalog.ImportResult{}, err
	}
	if !library.Enabled {
		return catalog.ImportResult{}, catalog.ValidationError("library is disabled")
	}
	if library.Kind != catalog.LibraryKindBooks && library.Kind != catalog.LibraryKindComics {
		return catalog.ImportResult{}, catalog.ValidationError("unsupported library kind " + string(library.Kind))
	}

	session, err := service.publications.BeginImport(ctx, library.ID)
	if err != nil {
		return catalog.ImportResult{}, fmt.Errorf("begin import: %w", err)
	}
	if service.checkpointTrigger != nil {
		// Импорт написал (или частично написал) поколение — WAL пора
		// чекпоинтить, не дожидаясь расписания maintenance.
		defer service.checkpointTrigger()
	}
	generation := session.Generation()
	service.tracker.begin(library.ID, generation)
	importStartedAt := time.Now()

	service.logger.Info("import started",
		"library_id", library.ID,
		"source_type", library.SourceType,
		"generation_id", generation.ID,
	)
	service.logger.Debug("import source",
		"library_id", library.ID,
		"path", library.RootPath,
		"catalog_path", library.CatalogPath,
		"formats", options.Formats,
	)

	emitPublication := func(publication catalog.Publication) error {
		publication.LibraryID = library.ID
		if err := session.AddPublication(ctx, publication); err != nil {
			return fmt.Errorf("import %q: %w", publication.SourceItemKey, err)
		}
		service.tracker.addPublication(library.ID)
		return nil
	}
	emitIssue := func(issue catalog.ScanIssue) error {
		issue.LibraryID = library.ID
		if issue.GenerationID == nil {
			issue.GenerationID = &generation.ID
		}
		if err := session.AddIssue(ctx, issue); err != nil {
			return fmt.Errorf("record issue for %q: %w", issue.Path, err)
		}
		service.tracker.addIssue(library.ID)
		return nil
	}

	skipped := 0
	var scanErr error
	if library.Kind == catalog.LibraryKindComics {
		if service.comicScanner == nil {
			scanErr = errors.New("comic scanner is not configured")
		} else {
			scanErr = service.comicScanner.Scan(ctx, library, options, emitPublication, emitIssue)
		}
	} else {
		switch library.SourceType {
		case catalog.SourceTypeFolder:
			scanErr = service.scanner.Scan(ctx, library.RootPath, options, emitPublication, emitIssue)
		case catalog.SourceTypeINPX:
			var summary INPXScanSummary
			summary, scanErr = service.inpxScanner.Scan(ctx, library.CatalogPath, library.RootPath, options, emitPublication, emitIssue)
			skipped = summary.Skipped
		default:
			scanErr = catalog.ValidationError("unsupported library source type " + string(library.SourceType))
		}
	}
	if scanErr != nil {
		rollbackErr := session.Rollback(ctx)
		generation.SkippedCount = skipped
		failErr := service.publications.FailImport(ctx, generation, scanErr.Error())
		service.tracker.finish(library.ID, catalog.GenerationStatusFailed, time.Now().UTC(),
			session.ImportedCount(), skipped, session.IssueCount(), scanErr.Error())
		service.logger.Error("import failed: scan source",
			"library_id", library.ID,
			"generation_id", generation.ID,
			"source_type", library.SourceType,
			"error", scanErr,
			"imported", session.ImportedCount(),
			"skipped", skipped,
			"issues", session.IssueCount(),
			"duration", time.Since(importStartedAt),
		)
		service.logger.Info("import rolled back",
			"library_id", library.ID,
			"generation_id", generation.ID,
		)
		return catalog.ImportResult{}, errors.Join(
			fmt.Errorf("scan %s source: %w", library.SourceType, scanErr),
			rollbackErr,
			failErr,
			service.syncLibraryIndex(ctx, library.ID),
		)
	}

	if err := session.Commit(ctx); err != nil {
		rollbackErr := session.Rollback(ctx)
		generation.SkippedCount = skipped
		failErr := service.publications.FailImport(ctx, generation, err.Error())
		service.tracker.finish(library.ID, catalog.GenerationStatusFailed, time.Now().UTC(),
			session.ImportedCount(), skipped, session.IssueCount(), err.Error())
		service.logger.Error("import failed: commit",
			"library_id", library.ID,
			"generation_id", generation.ID,
			"error", err,
			"imported", session.ImportedCount(),
			"skipped", skipped,
			"issues", session.IssueCount(),
			"duration", time.Since(importStartedAt),
		)
		service.logger.Info("import rolled back",
			"library_id", library.ID,
			"generation_id", generation.ID,
		)
		return catalog.ImportResult{}, errors.Join(
			fmt.Errorf("commit import: %w", err),
			rollbackErr,
			failErr,
			service.syncLibraryIndex(ctx, library.ID),
		)
	}

	// Транзакция сессии закрыта, writer-соединение свободно.
	if err := service.publications.SetImportSkipped(ctx, generation.ID, skipped); err != nil {
		service.logger.Error("set import skipped count",
			"library_id", library.ID,
			"generation_id", generation.ID,
			"error", err,
		)
	}

	result := catalog.ImportResult{
		Generation:    session.Generation(),
		ImportedCount: session.ImportedCount(),
		IssueCount:    session.IssueCount(),
		SkippedCount:  skipped,
	}
	service.tracker.finish(library.ID, catalog.GenerationStatusPublished, time.Now().UTC(),
		result.ImportedCount, result.SkippedCount, result.IssueCount, "")
	service.logger.Info("import finished",
		"library_id", library.ID,
		"generation_id", result.Generation.ID,
		"imported", result.ImportedCount,
		"skipped", result.SkippedCount,
		"issues", result.IssueCount,
		"duration", time.Since(importStartedAt),
	)
	service.logger.Info("import generation published",
		"library_id", library.ID,
		"generation_id", result.Generation.ID,
	)
	if err := service.syncLibraryIndex(ctx, library.ID); err != nil {
		return result, fmt.Errorf("sync search index: %w", err)
	}
	return result, nil
}

// syncLibraryIndex обновляет поисковый индекс библиотеки; без searchSync
// — no-op.
func (service *Service) syncLibraryIndex(ctx context.Context, libraryID uuid.UUID) error {
	if service.searchSync == nil {
		return nil
	}
	return service.searchSync.SyncLibrary(ctx, libraryID)
}

// ImportStatuses возвращает живое состояние последних импортов по библиотекам
// (сначала недавно начатые). Пока импорт идёт, счётчики растут; после
// завершения зафиксированы итоговые значения.
func (service *Service) ImportStatuses(_ context.Context) []catalog.ImportStatus {
	return service.tracker.list()
}

// RecoveryInterval — периодичность фоновой приборки прерванных импортов.
// Интервал не критичен: staging-остатки не мешают работе каталога,
// их приборка лишь возвращает строки к активному поколению и закрывает
// поколение статусом failed.
const RecoveryInterval = 10 * time.Minute

// RunRecoveryLoop запускает фоновый воркер, периодически прибирающий
// staging-поколения, оставшиеся от прерванных импортов (падение процесса,
// отмена задачи до FailImport): их строки перепривязываются к активному
// поколению, поколения помечаются failed. Живые импорты этого процесса
// воркер пропускает. Работает до отмены ctx; первый прогон — после первого
// тика, чтобы не замедлять старт сервера.
func (service *Service) RunRecoveryLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = RecoveryInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			recovered, err := service.publications.RecoverInterruptedImports(ctx)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					return
				}
				service.logger.Error("interrupted imports recovery failed", "error", err)
				continue
			}
			if recovered > 0 {
				service.logger.Warn("interrupted imports recovered", "count", recovered)
			}
		}
	}
}

// LibraryStats возвращает агрегированную статистику библиотеки.
func (service *Service) LibraryStats(ctx context.Context, libraryID uuid.UUID) (catalog.LibraryStats, error) {
	if libraryID == uuid.Nil {
		return catalog.LibraryStats{}, catalog.ValidationError("libraryId is required")
	}
	if _, err := service.libraries.Get(ctx, libraryID); err != nil {
		return catalog.LibraryStats{}, err
	}
	return service.publications.LibraryStats(ctx, libraryID)
}

// ListPublications возвращает страницу публикаций активного поколения
// с нормализацией параметров выборки.
func (service *Service) ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return catalog.PublicationPage{}, err
	}

	// Каждая запрошенная библиотека обязана существовать: 404 на любую
	// неизвестную, как и раньше для одиночного libraryId.
	for _, libraryID := range query.LibraryIDs {
		if _, err := service.libraries.Get(ctx, libraryID); err != nil {
			return catalog.PublicationPage{}, err
		}
	}
	return service.publications.ListPublications(ctx, query)
}

// GetPublication возвращает карточку одной публикации активного поколения.
func (service *Service) GetPublication(ctx context.Context, id uuid.UUID) (catalog.Publication, error) {
	if id == uuid.Nil {
		return catalog.Publication{}, catalog.ValidationError("publication id is required")
	}
	publications, err := service.publications.ListPublicationsByIDs(ctx, []uuid.UUID{id})
	if err != nil {
		return catalog.Publication{}, err
	}
	if len(publications) == 0 {
		return catalog.Publication{}, fmt.Errorf("%w: %s", catalog.ErrPublicationNotFound, id)
	}
	return publications[0], nil
}

// ListPublicationsByIDs возвращает карточки публикаций активного поколения
// по списку идентификаторов (обогащение списков чтения и т.п.). Отсутствующие
// публикации просто не попадают в результат.
func (service *Service) ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return service.publications.ListPublicationsByIDs(ctx, ids)
}

// NextInSeries возвращает следующий том серии после заданной публикации:
// та же библиотека, тот же sort_series_name, ближайший больший парсибельный
// series_number с доступным файлом. Серия без номера или непарсибельный
// номер текущего тома дают ErrNoNextInSeries — дальше серию не пролистать.
func (service *Service) NextInSeries(ctx context.Context, id uuid.UUID) (catalog.Publication, error) {
	if id == uuid.Nil {
		return catalog.Publication{}, catalog.ValidationError("publication id is required")
	}
	current, err := service.GetPublication(ctx, id)
	if err != nil {
		return catalog.Publication{}, err
	}
	if current.SeriesName == "" {
		return catalog.Publication{}, catalog.ErrNoNextInSeries
	}
	currentNumber, ok := catalog.ParseSeriesNumber(current.SeriesNumber)
	if !ok {
		return catalog.Publication{}, catalog.ErrNoNextInSeries
	}
	candidates, err := service.publications.ListSeriesPublications(
		ctx, current.LibraryID, strings.ToLower(strings.TrimSpace(current.SeriesName)))
	if err != nil {
		return catalog.Publication{}, err
	}
	var next *catalog.Publication
	nextNumber := 0.0
	for i := range candidates {
		candidate := &candidates[i]
		if candidate.ID == current.ID || candidate.File == nil {
			continue
		}
		number, ok := catalog.ParseSeriesNumber(candidate.SeriesNumber)
		if !ok || number <= currentNumber {
			continue
		}
		if next == nil || number < nextNumber {
			nextNumber = number
			next = candidate
		}
	}
	if next == nil {
		return catalog.Publication{}, catalog.ErrNoNextInSeries
	}
	return *next, nil
}

// GetMediaFile возвращает media-файл по идентификатору (резолв файлового
// локатора для личных данных чтения: publicationId, формат, контентный хэш).
func (service *Service) GetMediaFile(ctx context.Context, fileID uuid.UUID) (catalog.MediaFile, error) {
	if fileID == uuid.Nil {
		return catalog.MediaFile{}, catalog.ValidationError("fileId is required")
	}
	file, _, err := service.publications.GetMediaFile(ctx, fileID)
	return file, err
}

// RefreshAvailability сверяет индекс архивов библиотеки с каталогом и
// обновляет availability media-файлов: архив появился на диске → available,
// исчез → missing. Полезно после дозакачки архивов без полного импорта.
// Обрабатывает только архивные записи (container_kind != ”); файлы
// folder-источников не трогает.
func (service *Service) RefreshAvailability(ctx context.Context, libraryID uuid.UUID) (catalog.AvailabilityRefreshResult, error) {
	if libraryID == uuid.Nil {
		return catalog.AvailabilityRefreshResult{}, catalog.ValidationError("libraryId is required")
	}
	library, err := service.libraries.Get(ctx, libraryID)
	if err != nil {
		return catalog.AvailabilityRefreshResult{}, err
	}

	archiveIndex, err := indexLibraryArchives(library.RootPath)
	if err != nil {
		return catalog.AvailabilityRefreshResult{}, fmt.Errorf("index library archives: %w", err)
	}
	service.logger.Debug("availability refresh indexed archives",
		"library_id", library.ID,
		"path", library.RootPath,
		"count", len(archiveIndex),
	)
	present := make([]string, 0, len(archiveIndex))
	for _, ref := range archiveIndex {
		present = append(present, ref.relativePath)
	}
	result, err := service.publications.UpdateAvailabilityByArchives(ctx, library.ID, present)
	if err != nil {
		return catalog.AvailabilityRefreshResult{}, err
	}
	service.logger.Info("availability refreshed",
		"library_id", library.ID,
		"set_available", result.SetAvailable,
		"set_missing", result.SetMissing,
	)
	return result, nil
}

// ListGenerations возвращает страницу поколений импорта библиотеки.
func (service *Service) ListGenerations(ctx context.Context, query catalog.ImportGenerationQuery) (catalog.ImportGenerationPage, error) {
	if err := catalog.NormalizeImportGenerationQuery(&query); err != nil {
		return catalog.ImportGenerationPage{}, err
	}

	if query.LibraryID != uuid.Nil {
		library, err := service.libraries.Get(ctx, query.LibraryID)
		if err != nil {
			return catalog.ImportGenerationPage{}, err
		}
		query.LibraryID = library.ID
	}
	return service.publications.ListGenerations(ctx, query)
}

// ListScanIssues возвращает страницу проблем сканирования по библиотеке.
func (service *Service) ListScanIssues(ctx context.Context, query catalog.ScanIssueQuery) (catalog.ScanIssuePage, error) {
	if err := catalog.NormalizeScanIssueQuery(&query); err != nil {
		return catalog.ScanIssuePage{}, err
	}
	return service.publications.ListScanIssues(ctx, query)
}

// CleanupImportGenerations удаляет старые завершённые поколения импорта
// по правилам запроса и возвращает число удалённых записей.
func (service *Service) CleanupImportGenerations(
	ctx context.Context,
	request catalog.ImportGenerationCleanupRequest,
) (int64, error) {
	if request.LibraryID == uuid.Nil {
		return 0, catalog.ValidationError("libraryId is required")
	}
	if _, err := service.libraries.Get(ctx, request.LibraryID); err != nil {
		return 0, err
	}
	return service.publications.CleanupImportGenerations(ctx, request)
}

// CleanupScanIssues удаляет проблемы сканирования по правилам запроса
// и возвращает число удалённых записей.
func (service *Service) CleanupScanIssues(
	ctx context.Context,
	request catalog.ScanIssueCleanupRequest,
) (int64, error) {
	if err := request.Validate(); err != nil {
		return 0, err
	}
	return service.publications.CleanupScanIssues(ctx, request)
}
