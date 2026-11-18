package importing

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

type PublicationRepository interface {
	BeginImport(ctx context.Context, libraryID uuid.UUID) (catalog.PublicationImportSession, error)
	FailImport(ctx context.Context, generation catalog.ImportGeneration, reason string) error
	ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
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

type SearchSync interface {
	SyncLibrary(ctx context.Context, libraryID uuid.UUID) error
}

type Service struct {
	libraries    catalog.LibraryRepository
	publications PublicationRepository
	scanner      FolderScanner
	searchSync   SearchSync
}

func NewService(
	libraries catalog.LibraryRepository,
	publications PublicationRepository,
	scanner FolderScanner,
	searchSync ...SearchSync,
) *Service {
	service := &Service{
		libraries:    libraries,
		publications: publications,
		scanner:      scanner,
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
	if library.Kind != catalog.LibraryKindBooks || library.SourceType != catalog.SourceTypeFolder {
		return catalog.ImportResult{}, catalog.ValidationError(
			"folder import is supported only for enabled book libraries with folder source",
		)
	}

	session, err := service.publications.BeginImport(ctx, library.ID)
	if err != nil {
		return catalog.ImportResult{}, fmt.Errorf("begin import: %w", err)
	}
	generation := session.Generation()

	scanErr := service.scanner.Scan(
		ctx,
		library.RootPath,
		options,
		func(publication catalog.Publication) error {
			publication.LibraryID = library.ID
			if err := session.AddPublication(ctx, publication); err != nil {
				return fmt.Errorf("import %q: %w", publication.SourceItemKey, err)
			}
			return nil
		},
		func(issue catalog.ScanIssue) error {
			issue.LibraryID = library.ID
			if issue.GenerationID == nil {
				issue.GenerationID = &generation.ID
			}
			if err := session.AddIssue(ctx, issue); err != nil {
				return fmt.Errorf("record issue for %q: %w", issue.Path, err)
			}
			return nil
		},
	)
	if scanErr != nil {
		rollbackErr := session.Rollback()
		failErr := service.publications.FailImport(ctx, generation, scanErr.Error())
		return catalog.ImportResult{}, errors.Join(
			fmt.Errorf("scan folder: %w", scanErr),
			rollbackErr,
			failErr,
			service.syncLibraryIndex(ctx, library.ID),
		)
	}

	if err := session.Commit(ctx); err != nil {
		rollbackErr := session.Rollback()
		failErr := service.publications.FailImport(ctx, generation, err.Error())
		return catalog.ImportResult{}, errors.Join(
			fmt.Errorf("commit import: %w", err),
			rollbackErr,
			failErr,
			service.syncLibraryIndex(ctx, library.ID),
		)
	}

	result := catalog.ImportResult{
		Generation:    session.Generation(),
		ImportedCount: session.ImportedCount(),
		IssueCount:    session.IssueCount(),
	}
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
