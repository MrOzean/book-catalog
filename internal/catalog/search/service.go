package search

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

type PublicationRepository interface {
	ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error)
}

type LibraryRepository interface {
	List(ctx context.Context) ([]catalog.Library, error)
}

type Service struct {
	engine       *Engine
	publications PublicationRepository
	libraries    LibraryRepository
}

type ReindexRequest struct {
	LibraryID uuid.UUID `json:"libraryId,omitempty"`
}

type ReindexResult struct {
	ReindexedLibraries int `json:"reindexedLibraries"`
}

func NewService(
	engine *Engine,
	publications PublicationRepository,
	libraries LibraryRepository,
) *Service {
	return &Service{
		engine:       engine,
		publications: publications,
		libraries:    libraries,
	}
}

func (service *Service) Close() error {
	return service.engine.Close()
}

func (service *Service) SyncLibrary(ctx context.Context, libraryID uuid.UUID) error {
	if err := service.engine.BeginLibrarySync(ctx, libraryID); err != nil {
		return err
	}

	query := catalog.PublicationQuery{
		LibraryID: libraryID,
		Sort:      catalog.PublicationSortID,
		Order:     catalog.SortOrderAscending,
		PageSize:  catalog.MaxPublicationLimit,
	}
	for {
		page, err := service.publications.ListPublications(ctx, query)
		if err != nil {
			_ = service.engine.EndLibrarySync()
			return err
		}
		for _, publication := range page.Items {
			if err := service.engine.IndexPublication(publication); err != nil {
				_ = service.engine.EndLibrarySync()
				return err
			}
		}
		if !page.HasMore {
			break
		}
		query.Cursor = page.NextCursor
	}
	return service.engine.EndLibrarySync()
}

func (service *Service) Search(
	ctx context.Context,
	query catalog.PublicationQuery,
) (catalog.PublicationPage, error) {
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return catalog.PublicationPage{}, err
	}

	ids, err := service.engine.Search(ctx, query)
	if err != nil {
		return catalog.PublicationPage{}, err
	}
	hasMore := len(ids) > query.PageSize
	if hasMore {
		ids = ids[:query.PageSize]
	}

	publications, err := service.publications.ListPublicationsByIDs(ctx, ids)
	if err != nil {
		return catalog.PublicationPage{}, err
	}
	publicationsByID := make(map[uuid.UUID]catalog.Publication, len(publications))
	for _, publication := range publications {
		publicationsByID[publication.ID] = publication
	}
	ordered := make([]catalog.Publication, 0, len(ids))
	for _, id := range ids {
		if publication, ok := publicationsByID[id]; ok {
			ordered = append(ordered, publication)
		}
	}

	return catalog.PublicationPage{
		Items:    ordered,
		Page:     query.Page,
		PageSize: query.PageSize,
		HasMore:  hasMore,
	}, nil
}

func (service *Service) ListFilterValues(
	ctx context.Context,
	query catalog.FilterValueQuery,
) (catalog.FilterValuePage, error) {
	if err := catalog.NormalizeFilterValueQuery(&query); err != nil {
		return catalog.FilterValuePage{}, err
	}
	return service.engine.FilterValues(ctx, query)
}

func (service *Service) Reindex(ctx context.Context, request ReindexRequest) (ReindexResult, error) {
	if request.LibraryID != uuid.Nil {
		if err := service.SyncLibrary(ctx, request.LibraryID); err != nil {
			return ReindexResult{}, fmt.Errorf("reindex library %s: %w", request.LibraryID, err)
		}
		return ReindexResult{ReindexedLibraries: 1}, nil
	}

	libraries, err := service.libraries.List(ctx)
	if err != nil {
		return ReindexResult{}, fmt.Errorf("list libraries for reindex: %w", err)
	}
	for _, library := range libraries {
		if err := service.SyncLibrary(ctx, library.ID); err != nil {
			return ReindexResult{}, fmt.Errorf("reindex library %s: %w", library.ID, err)
		}
	}
	return ReindexResult{ReindexedLibraries: len(libraries)}, nil
}
