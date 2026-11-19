package importing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

type PublicationRepository interface {
	BeginImport(ctx context.Context, libraryID uuid.UUID) (catalog.PublicationImportSession, error)
	FailImport(ctx context.Context, generation catalog.ImportGeneration, reason string) error
	SetImportSkipped(ctx context.Context, generationID uuid.UUID, skipped int) error
	LibraryStats(ctx context.Context, libraryID uuid.UUID) (catalog.LibraryStats, error)
	ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error)
	UpdateAvailabilityByArchives(ctx context.Context, libraryID uuid.UUID, presentArchives []string) (catalog.AvailabilityRefreshResult, error)
	ListGenerations(ctx context.Context, query catalog.ImportGenerationQuery) (catalog.ImportGenerationPage, error)
	ListScanIssues(ctx context.Context, query catalog.ScanIssueQuery) (catalog.ScanIssuePage, error)
	CleanupImportGenerations(ctx context.Context, request catalog.ImportGenerationCleanupRequest) (int64, error)
	CleanupScanIssues(ctx context.Context, request catalog.ScanIssueCleanupRequest) (int64, error)
}

type FolderScanner interface {
	Scan(
		ctx context.Context,
		rootPath string,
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

type SearchSync interface {
	SyncLibrary(ctx context.Context, libraryID uuid.UUID) error
}

type Service struct {
	libraries    catalog.LibraryRepository
	publications PublicationRepository
	scanner      FolderScanner
	inpxScanner  INPXScanner
	searchSync   SearchSync
	tracker      *importTracker
	logger       *slog.Logger
}

func NewService(
	libraries catalog.LibraryRepository,
	publications PublicationRepository,
	scanner FolderScanner,
	inpxScanner INPXScanner,
	searchSync ...SearchSync,
) *Service {
	service := &Service{
		libraries:    libraries,
		publications: publications,
		scanner:      scanner,
		inpxScanner:  inpxScanner,
		tracker:      newImportTracker(),
		logger:       slog.Default(),
	}
	if len(searchSync) != 0 {
		service.searchSync = searchSync[0]
	}
	return service
}

func (service *Service) ImportLibrary(ctx context.Context, request catalog.ImportLibraryRequest) (catalog.ImportResult, error) {
	if request.LibraryID == uuid.Nil {
		return catalog.ImportResult{}, catalog.ValidationError("libraryId is required")
	}
	options, err := request.NormalizedOptions()
	if err != nil {
		return catalog.ImportResult{}, err
	}

	library, err := service.libraries.Get(ctx, request.LibraryID)
	if err != nil {
		return catalog.ImportResult{}, err
	}
	if !library.Enabled {
		return catalog.ImportResult{}, catalog.ValidationError("library is disabled")
	}
	if library.Kind != catalog.LibraryKindBooks {
		return catalog.ImportResult{}, catalog.ValidationError(
			"import is supported only for book libraries",
		)
	}

	session, err := service.publications.BeginImport(ctx, library.ID)
	if err != nil {
		return catalog.ImportResult{}, fmt.Errorf("begin import: %w", err)
	}
	generation := session.Generation()
	service.tracker.begin(library.ID, generation)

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
	if scanErr != nil {
		rollbackErr := session.Rollback()
		generation.SkippedCount = skipped
		failErr := service.publications.FailImport(ctx, generation, scanErr.Error())
		service.tracker.finish(library.ID, catalog.GenerationStatusFailed, time.Now().UTC(),
			session.ImportedCount(), skipped, session.IssueCount(), scanErr.Error())
		return catalog.ImportResult{}, errors.Join(
			fmt.Errorf("scan %s source: %w", library.SourceType, scanErr),
			rollbackErr,
			failErr,
			service.syncLibraryIndex(ctx, library.ID),
		)
	}

	if err := session.Commit(ctx); err != nil {
		rollbackErr := session.Rollback()
		generation.SkippedCount = skipped
		failErr := service.publications.FailImport(ctx, generation, err.Error())
		service.tracker.finish(library.ID, catalog.GenerationStatusFailed, time.Now().UTC(),
			session.ImportedCount(), skipped, session.IssueCount(), err.Error())
		return catalog.ImportResult{}, errors.Join(
			fmt.Errorf("commit import: %w", err),
			rollbackErr,
			failErr,
			service.syncLibraryIndex(ctx, library.ID),
		)
	}

	// Транзакция сессии закрыта, writer-соединение свободно.
	if err := service.publications.SetImportSkipped(ctx, generation.ID, skipped); err != nil {
		service.logger.Error("set import skipped count", "libraryId", library.ID, "error", err)
	}

	result := catalog.ImportResult{
		Generation:    session.Generation(),
		ImportedCount: session.ImportedCount(),
		IssueCount:    session.IssueCount(),
		SkippedCount:  skipped,
	}
	service.tracker.finish(library.ID, catalog.GenerationStatusPublished, time.Now().UTC(),
		result.ImportedCount, result.SkippedCount, result.IssueCount, "")
	if err := service.syncLibraryIndex(ctx, library.ID); err != nil {
		return result, fmt.Errorf("sync search index: %w", err)
	}
	return result, nil
}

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

func (service *Service) ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return catalog.PublicationPage{}, err
	}

	if query.LibraryID != uuid.Nil {
		library, err := service.libraries.Get(ctx, query.LibraryID)
		if err != nil {
			return catalog.PublicationPage{}, err
		}
		query.LibraryID = library.ID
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
	present := make([]string, 0, len(archiveIndex))
	for _, ref := range archiveIndex {
		present = append(present, ref.relativePath)
	}
	return service.publications.UpdateAvailabilityByArchives(ctx, library.ID, present)
}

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

func (service *Service) ListScanIssues(ctx context.Context, query catalog.ScanIssueQuery) (catalog.ScanIssuePage, error) {
	if err := catalog.NormalizeScanIssueQuery(&query); err != nil {
		return catalog.ScanIssuePage{}, err
	}
	return service.publications.ListScanIssues(ctx, query)
}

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

func (service *Service) CleanupScanIssues(
	ctx context.Context,
	request catalog.ScanIssueCleanupRequest,
) (int64, error) {
	if err := request.Validate(); err != nil {
		return 0, err
	}
	return service.publications.CleanupScanIssues(ctx, request)
}
