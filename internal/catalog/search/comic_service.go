package search

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// comicPublicationReader — минимальный источник карточек публикаций для
// поиска серии по изменённому выпуску (точечное обновление статуса чтения).
type comicPublicationReader interface {
	ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error)
}

// MultiReadChangeNotifier рассылает уведомление об изменении проекции
// «прочитано» нескольким поисковым сервисам (книги и серии комиксов).
type MultiReadChangeNotifier []interface {
	ReadUsersChanged(ctx context.Context, publicationID uuid.UUID)
}

// ReadUsersChanged реализует reading.ReadChangeNotifier.
func (notifiers MultiReadChangeNotifier) ReadUsersChanged(ctx context.Context, publicationID uuid.UUID) {
	for _, notifier := range notifiers {
		if notifier != nil {
			notifier.ReadUsersChanged(ctx, publicationID)
		}
	}
}

// ReadUsersBulkChanged — пакетное обновление документов публикаций и серий
// после массовой смены статусов выпусков (одна транзакция SetStatusesBulk).
func (notifiers MultiReadChangeNotifier) ReadUsersBulkChanged(ctx context.Context, publicationIDs []uuid.UUID) {
	for _, notifier := range notifiers {
		if notifier == nil {
			continue
		}
		if bulk, ok := notifier.(interface {
			ReadUsersBulkChanged(ctx context.Context, publicationIDs []uuid.UUID)
		}); ok {
			bulk.ReadUsersBulkChanged(ctx, publicationIDs)
		} else {
			for _, id := range publicationIDs {
				notifier.ReadUsersChanged(ctx, id)
			}
		}
	}
}

// ComicSearchService — полноценный сервис поиска серий комиксов и манги:
// владеет жизненным циклом Bleve-индекса (первичное наполнение, миграция
// схемы, реиндексация), кэшем фасетов и декорацией статусами чтения.
type ComicSearchService struct {
	index        *ComicSeriesIndex
	libraries    LibraryRepository
	publications comicPublicationReader

	syncOnce sync.Once
	readSet  ReadSetProvider

	filterMu      sync.Mutex
	filterCache   map[filterCacheKey]filterCacheEntry
	cacheRevision uint64
}

// NewComicSearchService собирает сервис поиска серий поверх ComicSeriesIndex.
func NewComicSearchService(
	index *ComicSeriesIndex,
	libraries LibraryRepository,
	publications comicPublicationReader,
) *ComicSearchService {
	return &ComicSearchService{
		index:        index,
		libraries:    libraries,
		publications: publications,
		filterCache:  make(map[filterCacheKey]filterCacheEntry),
	}
}

// Close закрывает поисковый индекс серий.
func (service *ComicSearchService) Close() error {
	return service.index.Close()
}

// NeedsReindex сообщает, что индекс серий создан старой схемой.
func (service *ComicSearchService) NeedsReindex() bool {
	return service.index.NeedsReindex()
}

// SetReadSetProvider подключает проекцию статусов чтения users.sqlite.
func (service *ComicSearchService) SetReadSetProvider(provider ReadSetProvider) {
	service.readSet = provider
	service.index.SetReadSetProvider(provider)
}

// StartInitialSync запускает однократное фоновое наполнение индекса, если он
// только что создан или его схема устарела. При устаревшей схеме индекс
// пересоздаётся с нуля. Ошибки фонового прогона логируются, импорт и чтение
// каталога при этом не блокируются.
func (service *ComicSearchService) StartInitialSync(created bool) {
	if !created && !service.NeedsReindex() {
		return
	}
	service.syncOnce.Do(func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), filterWarmupTimeout)
			defer cancel()
			if service.NeedsReindex() {
				logger().InfoContext(ctx, "comic series index schema is outdated; starting background full reindex")
				if _, err := service.Reindex(ctx, ReindexRequest{}); err != nil {
					logger().ErrorContext(ctx, "background full comic series reindex failed", "error", err)
				}
				return
			}
			if err := service.syncAllComicLibraries(ctx); err != nil {
				logger().ErrorContext(ctx, "initial comic series index sync failed", "error", err)
			}
		}()
	})
}

// SyncLibrary пересинхронизирует серии одной комикс-библиотеки.
// Реализует importing.SearchSync.
func (service *ComicSearchService) SyncLibrary(ctx context.Context, libraryID uuid.UUID) error {
	service.invalidateFilterCache()
	if err := service.index.SyncLibrary(ctx, libraryID); err != nil {
		return err
	}
	service.WarmFilterCache(libraryID)
	return nil
}

func (service *ComicSearchService) syncAllComicLibraries(ctx context.Context) error {
	if service.libraries == nil {
		return nil
	}
	libraries, err := service.libraries.List(ctx)
	if err != nil {
		return err
	}
	for _, library := range libraries {
		if library.Kind != catalog.LibraryKindComics {
			continue
		}
		if err := service.SyncLibrary(ctx, library.ID); err != nil {
			return err
		}
	}
	return nil
}

// Reindex перестраивает индекс серий: одну библиотеку инкрементально либо
// (при нулевом LibraryID) полностью пересоздаёт индекс всех комикс-библиотек.
func (service *ComicSearchService) Reindex(ctx context.Context, request ReindexRequest) (ReindexResult, error) {
	if request.LibraryID != uuid.Nil {
		if err := service.SyncLibrary(ctx, request.LibraryID); err != nil {
			return ReindexResult{}, err
		}
		return ReindexResult{ReindexedLibraries: 1}, nil
	}
	if err := service.index.Recreate(); err != nil {
		return ReindexResult{}, err
	}
	if service.libraries == nil {
		return ReindexResult{}, nil
	}
	libraries, err := service.libraries.List(ctx)
	if err != nil {
		return ReindexResult{}, err
	}
	count := 0
	for _, library := range libraries {
		if library.Kind != catalog.LibraryKindComics {
			continue
		}
		if err := service.SyncLibrary(ctx, library.ID); err != nil {
			return ReindexResult{}, err
		}
		count++
	}
	return ReindexResult{ReindexedLibraries: count}, nil
}

// Search выполняет поиск серий с фильтрами и персональными статусами чтения.
func (service *ComicSearchService) Search(
	ctx context.Context,
	query catalog.ComicSeriesQuery,
) ([]uuid.UUID, int, bool, error) {
	return service.index.Search(ctx, query)
}

// ListFilterValues возвращает значения фасета серий с учётом кэша.
func (service *ComicSearchService) ListFilterValues(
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
		match:     query.Match,
		limit:     query.Limit,
	}
	service.filterMu.Lock()
	entry, ok := service.filterCache[key]
	if ok && !time.Now().After(entry.expiresAt) {
		service.filterMu.Unlock()
		return entry.items, nil
	}
	if ok {
		delete(service.filterCache, key)
	}
	service.filterMu.Unlock()

	page, err := service.index.FilterValues(ctx, query)
	if err != nil {
		return catalog.FilterValuePage{}, err
	}
	service.filterMu.Lock()
	service.filterCache[key] = filterCacheEntry{items: page, expiresAt: time.Now().Add(filterCacheTTL)}
	service.filterMu.Unlock()
	return page, nil
}

// WarmFilterCache фоново прогревает значения основных фасетов серий.
func (service *ComicSearchService) WarmFilterCache(libraryID uuid.UUID) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), filterWarmupTimeout)
		defer cancel()
		fields := []catalog.FilterValueField{
			catalog.FilterValueComicMediums,
			catalog.FilterValueComicPublishers,
			catalog.FilterValueComicImprints,
			catalog.FilterValueComicAgeRatings,
			catalog.FilterValueComicFormats,
			catalog.FilterValueComicStoryArcs,
			catalog.FilterValueComicWriters,
			catalog.FilterValueComicArtists,
			catalog.FilterValueComicCharacters,
		}
		for _, field := range fields {
			if _, err := service.ListFilterValues(ctx, catalog.FilterValueQuery{
				Field:     field,
				LibraryID: libraryID,
				Limit:     catalog.DefaultFilterValueLimit,
			}); err != nil {
				if errors.Is(err, ErrComicIndexSchemaMismatch) {
					continue
				}
				logger().WarnContext(ctx, "comic series filter cache warmup failed", "field", string(field), "error", err)
				return
			}
		}
	}()
}

func (service *ComicSearchService) invalidateFilterCache() {
	service.filterMu.Lock()
	defer service.filterMu.Unlock()
	service.cacheRevision++
	service.filterCache = make(map[filterCacheKey]filterCacheEntry)
}

// ReadUsersChanged обновляет документ серии при изменении прогресса или
// статуса одного из её выпусков. Реализует reading.ReadChangeNotifier.
func (service *ComicSearchService) ReadUsersChanged(ctx context.Context, publicationID uuid.UUID) {
	if service.readSet == nil || service.publications == nil {
		return
	}
	publications, err := service.publications.ListPublicationsByIDs(ctx, []uuid.UUID{publicationID})
	if err != nil {
		logger().WarnContext(ctx, "reload comic publication for series status update failed",
			"publication_id", publicationID, "error", err)
		return
	}
	if len(publications) == 0 || publications[0].Comic == nil || publications[0].Comic.SeriesID == nil {
		return
	}
	if err := service.index.IndexSeries(ctx, *publications[0].Comic.SeriesID); err != nil {
		logger().WarnContext(ctx, "update comic series status users failed",
			"series_id", *publications[0].Comic.SeriesID, "error", err)
	}
}

// ReadUsersBulkChanged обновляет документы серий комиксов, к которым относятся
// изменённые выпуски. Серии дедуплицируются и переиндексируются по одному разу,
// чтобы пакетная отметка сотни выпусков одной серии не переиндексировала её
// сотни раз. Реализует пакетное расширение reading.ReadChangeNotifier.
func (service *ComicSearchService) ReadUsersBulkChanged(ctx context.Context, publicationIDs []uuid.UUID) {
	if service.readSet == nil || service.publications == nil || len(publicationIDs) == 0 {
		return
	}
	seriesIDs := make(map[uuid.UUID]struct{})
	const chunkSize = 500
	for start := 0; start < len(publicationIDs); start += chunkSize {
		end := min(start+chunkSize, len(publicationIDs))
		publications, err := service.publications.ListPublicationsByIDs(ctx, publicationIDs[start:end])
		if err != nil {
			logger().WarnContext(ctx, "bulk reload comic publications for series status update failed", "error", err)
			continue
		}
		for _, publication := range publications {
			if publication.Comic != nil && publication.Comic.SeriesID != nil {
				seriesIDs[*publication.Comic.SeriesID] = struct{}{}
			}
		}
	}
	for seriesID := range seriesIDs {
		if err := service.index.IndexSeries(ctx, seriesID); err != nil {
			logger().WarnContext(ctx, "bulk update comic series status users failed",
				"series_id", seriesID, "error", err)
		}
	}
}
