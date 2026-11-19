package search

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

const (
	// filterCacheTTL — запасной срок жизни кэша значений фильтров. Основная
	// инвалидация происходит при синхронизации библиотеки с поисковым
	// индексом; TTL защищает от расхождения при ручных правках базы.
	filterCacheTTL = 15 * time.Minute

	// filterWarmupTimeout ограничивает фоновый прогрев кэша фильтров после
	// синхронизации библиотеки.
	filterWarmupTimeout = 10 * time.Minute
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

	filterMu      sync.Mutex
	filterCache   map[filterCacheKey]filterCacheEntry
	cacheRevision uint64
}

type filterCacheKey struct {
	libraryID uuid.UUID
	field     catalog.FilterValueField
	search    string
	limit     int
}

type filterCacheEntry struct {
	items     catalog.FilterValuePage
	expiresAt time.Time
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
		filterCache:  make(map[filterCacheKey]filterCacheEntry),
	}
}

func (service *Service) Close() error {
	return service.engine.Close()
}

func (service *Service) SyncLibrary(ctx context.Context, libraryID uuid.UUID) error {
	// Данные индекса сейчас будут перестраиваться — сбрасываем кэш фильтров,
	// чтобы не отдавать значения из удалённых документов.
	service.invalidateFilterCache()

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
	if err := service.engine.EndLibrarySync(); err != nil {
		return err
	}

	// Фасеты Bleve по всем документам библиотеки занимают секунды, поэтому
	// прогреваем кэш значений фильтров в фоне, не блокируя ответ импорта.
	go service.warmFilterCache(libraryID)
	return nil
}

func (service *Service) Search(
	ctx context.Context,
	query catalog.PublicationQuery,
) (catalog.PublicationPage, error) {
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return catalog.PublicationPage{}, err
	}

	// Пустой запрос без фильтров («просто каталог») Bleve выполняет как
	// полный обход всех документов индекса с сортировкой (~1,5 с на 2 млн
	// документов). SQLite с keyset-пагинацией отдаёт ту же страницу за
	// миллисекунды и с тем же порядком (byte-order UUID/строк), поэтому
	// browse-запросы обслуживаем напрямую из каталога. С hideDuplicates=true
	// путь через SQLite недоступен: дедупликация обязана пройти через Bleve.
	if isBrowseQuery(query) && !query.HideDuplicates {
		return service.publications.ListPublications(ctx, query)
	}

	if query.HideDuplicates {
		ids, hasMore, nextCursor, err := service.engine.SearchDeduplicated(ctx, query)
		if err != nil {
			return catalog.PublicationPage{}, err
		}
		publications, err := service.hydratePublications(ctx, ids)
		if err != nil {
			return catalog.PublicationPage{}, err
		}
		return catalog.PublicationPage{
			Items:      publications,
			Page:       query.Page,
			PageSize:   query.PageSize,
			HasMore:    hasMore,
			NextCursor: nextCursor,
		}, nil
	}

	ids, nextCursor, err := service.engine.Search(ctx, query)
	if err != nil {
		return catalog.PublicationPage{}, err
	}
	hasMore := len(ids) > query.PageSize
	if hasMore {
		ids = ids[:query.PageSize]
	}

	publications, err := service.hydratePublications(ctx, ids)
	if err != nil {
		return catalog.PublicationPage{}, err
	}

	return catalog.PublicationPage{
		Items:      publications,
		Page:       query.Page,
		PageSize:   query.PageSize,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	}, nil
}

// hydratePublications загружает карточки по ID из SQLite и восстанавливает
// порядок поисковой выдачи.
func (service *Service) hydratePublications(
	ctx context.Context,
	ids []uuid.UUID,
) ([]catalog.Publication, error) {
	publications, err := service.publications.ListPublicationsByIDs(ctx, ids)
	if err != nil {
		return nil, err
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
	return ordered, nil
}

func (service *Service) ListFilterValues(
	ctx context.Context,
	query catalog.FilterValueQuery,
) (catalog.FilterValuePage, error) {
	if err := catalog.NormalizeFilterValueQuery(&query); err != nil {
		return catalog.FilterValuePage{}, err
	}

	key := filterCacheKey{
		libraryID: query.LibraryID,
		field:     query.Field,
		search:    query.Search,
		limit:     query.Limit,
	}
	if page, ok := service.lookupFilterCache(key); ok {
		return page, nil
	}

	page, err := service.engine.FilterValues(ctx, query)
	if err != nil {
		return catalog.FilterValuePage{}, err
	}
	service.storeFilterCache(key, page)
	return page, nil
}

// isBrowseQuery определяет запрос «просто каталог»: без поискового текста и
// фильтров. Его можно отдать напрямую в SQLite, минуя полный скан Bleve.
// Фильтры (author/series/language) намеренно не включены: семантика их
// значений в Bleve (canonical name, нормализованный язык) отличается от
// колонок SQLite (sort_name, сырой язык), см. engine.go.
func isBrowseQuery(query catalog.PublicationQuery) bool {
	return query.Search == "" &&
		query.Format == "" &&
		query.Availability == "" &&
		query.Language == "" &&
		query.Author == "" &&
		query.Series == "" &&
		query.Genre == "" &&
		query.Keyword == "" &&
		query.ISBN == "" &&
		query.Year == 0 &&
		query.Rating == 0 &&
		query.RatingMin == 0
}

func (service *Service) lookupFilterCache(key filterCacheKey) (catalog.FilterValuePage, bool) {
	service.filterMu.Lock()
	defer service.filterMu.Unlock()
	entry, ok := service.filterCache[key]
	if !ok || time.Now().After(entry.expiresAt) {
		delete(service.filterCache, key)
		return catalog.FilterValuePage{}, false
	}
	return entry.items, true
}

func (service *Service) storeFilterCache(key filterCacheKey, page catalog.FilterValuePage) {
	service.filterMu.Lock()
	defer service.filterMu.Unlock()
	service.filterCache[key] = filterCacheEntry{
		items:     page,
		expiresAt: time.Now().Add(filterCacheTTL),
	}
}

func (service *Service) invalidateFilterCache() {
	service.filterMu.Lock()
	defer service.filterMu.Unlock()
	service.cacheRevision++
	service.filterCache = make(map[filterCacheKey]filterCacheEntry)
}

// warmFilterCache фоново вычисляет значения всех фильтров для
// синхронизированной библиотеки и глобального списка, чтобы первый запрос
// UI не ждал секундный фасетный запрос. Результаты не сохраняются, если с
// момента старта прогрева прошла новая синхронизация (revision изменилась).
func (service *Service) warmFilterCache(libraryID uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.Background(), filterWarmupTimeout)
	defer cancel()

	service.filterMu.Lock()
	revision := service.cacheRevision
	service.filterMu.Unlock()

	fields := []catalog.FilterValueField{
		catalog.FilterValueLanguages,
		catalog.FilterValueAuthors,
		catalog.FilterValueSeries,
		catalog.FilterValueGenres,
		catalog.FilterValueKeywords,
		catalog.FilterValueFormats,
	}
	for _, scope := range []uuid.UUID{libraryID, uuid.Nil} {
		for _, field := range fields {
			query := catalog.FilterValueQuery{Field: field, LibraryID: scope, Limit: catalog.DefaultFilterValueLimit}
			page, err := service.engine.FilterValues(ctx, query)
			if err != nil {
				return
			}
			service.filterMu.Lock()
			if service.cacheRevision == revision {
				service.filterCache[filterCacheKey{
					libraryID: scope,
					field:     field,
					limit:     query.Limit,
				}] = filterCacheEntry{
					items:     page,
					expiresAt: time.Now().Add(filterCacheTTL),
				}
			}
			service.filterMu.Unlock()
		}
	}
}

func (service *Service) Reindex(ctx context.Context, request ReindexRequest) (ReindexResult, error) {
	if request.LibraryID != uuid.Nil {
		if err := service.SyncLibrary(ctx, request.LibraryID); err != nil {
			return ReindexResult{}, fmt.Errorf("reindex library %s: %w", request.LibraryID, err)
		}
		return ReindexResult{ReindexedLibraries: 1}, nil
	}

	// Полный reindex пересоздаёт индекс с нуля: старая схема (например, без
	// duplicateKey) не обновляется инкрементально. Инкрементальная
	// синхронизация сохраняется только для reindex одной библиотеки.
	if err := service.engine.Recreate(); err != nil {
		return ReindexResult{}, fmt.Errorf("recreate search index: %w", err)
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
