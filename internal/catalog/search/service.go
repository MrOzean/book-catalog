package search

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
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

// PublicationRepository — источник карточек публикаций (SQLite) для индексации,
// гидрации результатов поиска и листинга дефолтного browse-режима.
type PublicationRepository interface {
	ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error)
	ListAvailableBrowseIDs(ctx context.Context, query catalog.AvailableBrowseQuery) (catalog.AvailableBrowsePage, error)
}

// LibraryRepository — источник списка библиотек для полного реиндекса.
type LibraryRepository interface {
	List(ctx context.Context) ([]catalog.Library, error)
}

// ReadSetProvider — источник проекции «прочитано» (read_marks users.sqlite)
// для персонального фильтра hideRead: read-set пользователя для pushdown
// в SQLite-листинги и декорация readUsers поисковых документов.
// Реализация — reading.Service; nil-провайдер отключает hideRead.
type ReadSetProvider interface {
	ReadSet(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]struct{}, error)
	ReadUsersByPublications(ctx context.Context, publicationIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error)
	ReadStatusSets(ctx context.Context, userID uuid.UUID) (want, reading, done map[uuid.UUID]struct{}, err error)
	ReadStatusUsersByPublications(ctx context.Context, publicationIDs []uuid.UUID) (map[uuid.UUID]reading.StatusUsers, error)
}

// maxReadSetPushdown — предел размера read-set для pushdown NOT IN в
// SQLite-листинги (лимит переменных SQLite и стоимость гигантского IN).
// Более крупный read-set («суперчитак») обслуживается Bleve-путём
// с MustNot-фильтром readUsers — он не деградирует от размера множества.
const maxReadSetPushdown = 10000

// Service — сервисный слой поиска: маршрутизация запросов между SQLite
// (browse-запросы) и Bleve (полнотекстовый поиск, дедупликация), кэш
// значений фильтров и реиндексация.
type Service struct {
	engine       *Engine
	publications PublicationRepository
	libraries    LibraryRepository
	readSet      ReadSetProvider

	filterMu      sync.Mutex
	filterCache   map[filterCacheKey]filterCacheEntry
	cacheRevision uint64
}

// filterCacheKey — ключ кэша значений фильтров: поле фильтра вместе с
// библиотекой, поисковой подстрокой, режимом сопоставления и лимитом.
type filterCacheKey struct {
	libraryID uuid.UUID
	kind      catalog.LibraryKind
	field     catalog.FilterValueField
	search    string
	match     catalog.FilterValueMatch
	limit     int
}

// filterCacheEntry — значение кэша фильтров со сроком жизни.
type filterCacheEntry struct {
	items     catalog.FilterValuePage
	expiresAt time.Time
}

// ReindexRequest — параметры реиндексации: конкретная библиотека
// (инкрементально) или нулевой UUID для полного пересоздания индекса.
type ReindexRequest struct {
	LibraryID uuid.UUID `json:"libraryId,omitempty"`
}

// ReindexResult — итог реиндексации: число пересинхронизированных библиотек.
type ReindexResult struct {
	ReindexedLibraries int `json:"reindexedLibraries"`
}

// NewService создаёт сервис поиска с пустым кэшем значений фильтров.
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

// Close закрывает поисковый индекс.
func (service *Service) Close() error {
	return service.engine.Close()
}

// SetReadSetProvider подключает источник проекции «прочитано» для фильтра
// hideRead. Вызывается один раз при сборке приложения, до приёма запросов.
func (service *Service) SetReadSetProvider(provider ReadSetProvider) {
	service.readSet = provider
}

// SyncLibrary полностью пересинхронизирует библиотеку с поисковым индексом:
// старые документы библиотеки удаляются, затем все публикации читаются
// страницами из SQLite и индексируются в Bleve. После завершения кэш
// значений фильтров прогревается в фоне.
func (service *Service) SyncLibrary(ctx context.Context, libraryID uuid.UUID) error {
	start := time.Now()
	logger().InfoContext(ctx, "library sync started", "library_id", libraryID)

	// Данные индекса сейчас будут перестраиваться — сбрасываем кэш фильтров,
	// чтобы не отдавать значения из удалённых документов.
	service.invalidateFilterCache()

	if err := service.engine.BeginLibrarySync(ctx, libraryID); err != nil {
		return err
	}

	query := catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{libraryID},
		Sort:       catalog.PublicationSortID,
		Order:      catalog.SortOrderAscending,
		PageSize:   catalog.MaxPublicationLimit,
	}
	indexed := 0
	for {
		page, err := service.publications.ListPublications(ctx, query)
		if err != nil {
			_ = service.engine.EndLibrarySync()
			logger().ErrorContext(ctx, "library sync failed",
				"library_id", libraryID, "indexed", indexed, "error", err)
			return err
		}
		// Декорация readUsers (проекция «прочитано» users.sqlite) — одним
		// батч-запросом на страницу: источник истины персистентен, поэтому
		// полное пересоздание индекса не теряет персональные отметки.
		readUsers := service.readStatusUsersForPage(ctx, page.Items)
		for _, publication := range page.Items {
			if err := service.engine.IndexPublicationWithStatusUsers(publication, readUsers[publication.ID]); err != nil {
				_ = service.engine.EndLibrarySync()
				logger().ErrorContext(ctx, "library sync failed",
					"library_id", libraryID, "indexed", indexed, "error", err)
				return err
			}
		}
		indexed += len(page.Items)
		if !page.HasMore {
			break
		}
		query.Cursor = page.NextCursor
	}
	if err := service.engine.EndLibrarySync(); err != nil {
		logger().ErrorContext(ctx, "library sync failed",
			"library_id", libraryID, "indexed", indexed, "error", err)
		return err
	}

	logger().InfoContext(ctx, "library sync completed",
		"library_id", libraryID, "count", indexed, "duration", time.Since(start))

	// Фасеты Bleve по всем документам библиотеки занимают секунды, поэтому
	// прогреваем кэш значений фильтров в фоне, не блокируя ответ импорта.
	service.WarmFilterCache(libraryID)
	return nil
}

// WarmFilterCache запускает фоновый прогрев кэша значений фильтров и снимков
// словарей термов: после синхронизации библиотеки или при старте сервера,
// чтобы первый запрос UI не ждал секундные фасеты и перебор словаря.
func (service *Service) WarmFilterCache(libraryID uuid.UUID) {
	go service.warmFilterCache(libraryID)
}

// Search выполняет поиск публикаций. Browse-запросы (без текста и фильтров)
// обслуживаются напрямую из SQLite, полнотекстовый поиск — через Bleve;
// с HideDuplicates поиск идёт через Bleve с группировкой дубликатов.
func (service *Service) Search(
	ctx context.Context,
	query catalog.PublicationQuery,
) (catalog.PublicationPage, error) {
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return catalog.PublicationPage{}, err
	}
	if query.Kind != "" && service.libraries != nil {
		// Тип библиотеки сворачивается в список её UUID: фильтрация по
		// libraryId поддерживается и SQLite-browse, и существующими
		// Bleve-индексами без миграции схемы.
		libraries, err := service.libraries.List(ctx)
		if err != nil {
			return catalog.PublicationPage{}, fmt.Errorf("list libraries for kind filter: %w", err)
		}
		matching := make(map[uuid.UUID]struct{}, len(libraries))
		for _, library := range libraries {
			if library.Kind == query.Kind {
				matching[library.ID] = struct{}{}
			}
		}
		if len(query.LibraryIDs) == 0 {
			for id := range matching {
				query.LibraryIDs = append(query.LibraryIDs, id)
			}
		} else {
			filtered := make([]uuid.UUID, 0, len(query.LibraryIDs))
			for _, id := range query.LibraryIDs {
				if _, ok := matching[id]; ok {
					filtered = append(filtered, id)
				}
			}
			query.LibraryIDs = filtered
		}
		if len(query.LibraryIDs) == 0 {
			return catalog.PublicationPage{
				Items:    []catalog.Publication{},
				Page:     query.Page,
				PageSize: query.PageSize,
			}, nil
		}
	}

	// Персональный фильтр hideRead. SQLite-browse пути получают read-set
	// pushdown'ом NOT IN (листинг остаётся миллисекундным); Bleve-пути —
	// MustNot-фильтром readUsers в самом запросе. Слишком большой read-set
	// для NOT IN переводит и browse-запрос на Bleve-путь.
	forceBleve := false
	isSQLitePath := isBrowseQuery(query) || isDefaultBrowseQuery(query)
	if query.HideRead {
		if service.readSet == nil {
			logger().WarnContext(ctx, "hideRead requested but no read set provider is configured; ignoring")
			query.HideRead = false
		} else if isSQLitePath {
			readSet, err := service.readSet.ReadSet(ctx, query.ReaderID)
			if err != nil {
				return catalog.PublicationPage{}, err
			}
			if len(readSet) <= maxReadSetPushdown {
				for id := range readSet {
					query.ExcludeIDs = append(query.ExcludeIDs, id)
				}
			} else {
				forceBleve = true
			}
		}
	}
	if len(query.ReadingStatuses) > 0 {
		if service.readSet == nil {
			logger().WarnContext(ctx, "readingStatus requested but no read set provider is configured; ignoring")
			query.ReadingStatuses = nil
		} else if isSQLitePath && !forceBleve {
			statusForceBleve, err := service.applyReadingStatusPushdown(ctx, &query)
			if err != nil {
				return catalog.PublicationPage{}, err
			}
			forceBleve = forceBleve || statusForceBleve
		}
	}
	if forceBleve {
		// SQLite-pushdown не помещается в лимит переменных: Bleve обработает
		// фильтр статусов/скрытия прочитанного MustNot/термами без списка ID.
		query.FilterIDs = nil
		query.ExcludeIDs = nil
	}

	// Пустой запрос без фильтров Bleve выполняет как полный обход всех
	// документов индекса с сортировкой (~1,5 с на 2 млн документов). SQLite
	// с индексами сортировки отдаёт ту же страницу за миллисекунды и с тем же
	// порядком (byte-order UUID/строк), поэтому чистые browse-запросы
	// обслуживаем напрямую из каталога. С hideDuplicates=true путь через
	// SQLite недоступен: дедупликация обязана пройти через Bleve.
	if isBrowseQuery(query) && !query.HideDuplicates && !forceBleve {
		logger().DebugContext(ctx, "browse query served from catalog storage",
			"library_ids", query.LibraryIDs, "page_size", query.PageSize)
		return service.publications.ListPublications(ctx, query)
	}

	// Дефолтный режим UI (availability=available, опционально format и скоуп
	// одной библиотеки, без других фильтров) идёт в SQLite: keyset-листинг
	// по частичным индексам материализованного available_format —
	// миллисекунды на любой странице вместо ~секунды полного обхода
	// совпадений в Bleve.
	if isDefaultBrowseQuery(query) && !forceBleve {
		return service.searchAvailableBrowse(ctx, query)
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

	ids, nextCursor, totalHits, err := service.engine.SearchWithTotal(ctx, query)
	if err != nil {
		return catalog.PublicationPage{}, err
	}
	// engine.SearchWithTotal возвращает не больше PageSize идентификаторов
	// («лишний» хит он использует внутри), поэтому признак следующей страницы —
	// непустой курсор, а не длина среза.
	hasMore := nextCursor != ""

	publications, err := service.hydratePublications(ctx, ids)
	if err != nil {
		return catalog.PublicationPage{}, err
	}

	// total из Bleve дёшев, но для курсорного SearchAfter не гарантируем
	// полноту счётчика — отдаём его только для номерных страниц.
	var total *int
	if query.Cursor == "" {
		value := totalHits
		total = &value
	}

	return catalog.PublicationPage{
		Items:      publications,
		Page:       query.Page,
		PageSize:   query.PageSize,
		HasMore:    hasMore,
		NextCursor: nextCursor,
		Total:      total,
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
	if len(ordered) < len(ids) {
		// Карточки, удалённые из SQLite после индексации: пропускаем их,
		// чтобы не падать из-за расхождения индекса и каталога.
		logger().WarnContext(ctx, "skipped publications missing from catalog storage",
			"requested", len(ids), "found", len(ordered))
	}
	return ordered, nil
}

// readUsersForPage загружает читателей страницы публикаций для декорации
// readUsers. Ошибка не прерывает синхронизацию: документы индексируются без
// декорации, а расхождение лечится точечными обновлениями и следующим sync.
func (service *Service) readStatusUsersForPage(
	ctx context.Context,
	publications []catalog.Publication,
) map[uuid.UUID]reading.StatusUsers {
	if service.readSet == nil || len(publications) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(publications))
	for _, publication := range publications {
		ids = append(ids, publication.ID)
	}
	statusUsers, err := service.readSet.ReadStatusUsersByPublications(ctx, ids)
	if err != nil {
		logger().WarnContext(ctx, "load read users for index decoration failed", "error", err)
		return nil
	}
	return statusUsers
}

// applyReadingStatusPushdown переводит фильтр эффективного статуса чтения
// в IN/NOT IN списки ID для SQLite-путей. Возвращает true, если множества
// слишком велики для pushdown и запрос нужно отправить в Bleve.
func (service *Service) applyReadingStatusPushdown(
	ctx context.Context,
	query *catalog.PublicationQuery,
) (bool, error) {
	want, readingSet, done, err := service.readSet.ReadStatusSets(ctx, query.ReaderID)
	if err != nil {
		return false, err
	}
	requested := make(map[string]bool, len(query.ReadingStatuses))
	for _, status := range query.ReadingStatuses {
		requested[status] = true
	}
	sets := map[string]map[uuid.UUID]struct{}{
		catalog.ReadingStatusWant:    want,
		catalog.ReadingStatusReading: readingSet,
		catalog.ReadingStatusDone:    done,
	}
	if requested[catalog.ReadingStatusNotStarted] {
		// Исключаем только невыбранные явные статусы: notStarted не имеет
		// записи в users.sqlite и является дополнением объединения.
		for status, set := range sets {
			if requested[status] {
				continue
			}
			if len(query.ExcludeIDs)+len(set) > maxReadSetPushdown {
				return true, nil
			}
			for id := range set {
				query.ExcludeIDs = append(query.ExcludeIDs, id)
			}
		}
		return false, nil
	}
	var include []uuid.UUID
	for status, set := range sets {
		if !requested[status] {
			continue
		}
		if len(include)+len(set) > maxReadSetPushdown {
			return true, nil
		}
		for id := range set {
			include = append(include, id)
		}
	}
	query.FilterIDs = include
	return false, nil
}

// ReadUsersChanged — точечное обновление поискового документа при изменении
// проекции «прочитано» (реализация reading.ReadChangeNotifier). Best-effort:
// ошибки логируются и не роняют запись личных данных — расхождение лечится
// ближайшим sync/reindex индекса.
func (service *Service) ReadUsersChanged(ctx context.Context, publicationID uuid.UUID) {
	if service.readSet == nil {
		return
	}
	publications, err := service.publications.ListPublicationsByIDs(ctx, []uuid.UUID{publicationID})
	if err != nil {
		logger().WarnContext(ctx, "reload publication for read users update failed",
			"publication_id", publicationID, "error", err)
		return
	}
	if len(publications) == 0 {
		// Публикация исчезла из каталога — обновлять нечего, документ
		// удалится ближайшей синхронизацией библиотеки.
		return
	}
	statusUsers, err := service.readSet.ReadStatusUsersByPublications(ctx, []uuid.UUID{publicationID})
	if err != nil {
		logger().WarnContext(ctx, "load read users for document update failed",
			"publication_id", publicationID, "error", err)
		return
	}
	if err := service.engine.UpdatePublicationWithStatusUsers(publications[0], statusUsers[publicationID]); err != nil {
		logger().WarnContext(ctx, "update publication read users failed",
			"publication_id", publicationID, "error", err)
	}
}

// ReadUsersBulkChanged обновляет поисковые документы публикаций после
// пакетного изменения статусов чтения (SetStatusesBulk). Документы собираются
// в один Bleve batch на чанк, поэтому readUsers/wantUsers/readingUsers
// обновляются для всех публикаций сразу. Best-effort, как ReadUsersChanged.
func (service *Service) ReadUsersBulkChanged(ctx context.Context, publicationIDs []uuid.UUID) {
	if service.readSet == nil || len(publicationIDs) == 0 {
		return
	}
	const chunkSize = 500
	for start := 0; start < len(publicationIDs); start += chunkSize {
		chunk := publicationIDs[start:min(start+chunkSize, len(publicationIDs))]
		publications, err := service.publications.ListPublicationsByIDs(ctx, chunk)
		if err != nil {
			logger().WarnContext(ctx, "bulk reload publications for read users update failed", "error", err)
			continue
		}
		statusUsers, err := service.readSet.ReadStatusUsersByPublications(ctx, chunk)
		if err != nil {
			logger().WarnContext(ctx, "bulk load read users for document update failed", "error", err)
			continue
		}
		if err := service.engine.UpdatePublicationsWithStatusUsers(publications, statusUsers); err != nil {
			logger().WarnContext(ctx, "bulk update publication read users failed", "error", err)
		}
	}
}

// PublicationsChanged переиндексирует указанные публикации после изменения
// жанровых связей (например, фонового пересчёта после правок алиасов) и
// сбрасывает кэш значений фильтров. Best-effort: ошибки логируются.
func (service *Service) PublicationsChanged(ctx context.Context, publicationIDs []uuid.UUID) error {
	if len(publicationIDs) == 0 {
		return nil
	}
	publications, err := service.publications.ListPublicationsByIDs(ctx, publicationIDs)
	if err != nil {
		return fmt.Errorf("reload publications after genre remap: %w", err)
	}
	readUsers := service.readStatusUsersForPage(ctx, publications)
	for _, publication := range publications {
		if err := service.engine.UpdatePublicationWithStatusUsers(publication, readUsers[publication.ID]); err != nil {
			return fmt.Errorf("update publication %s after genre remap: %w", publication.ID, err)
		}
	}
	service.invalidateFilterCache()
	return nil
}

// ListFilterValues возвращает значения фильтра с учётом кэша: попадание —
// мгновенный ответ, промах — фасетный запрос к Bleve с записью в кэш.
func (service *Service) ListFilterValues(
	ctx context.Context,
	query catalog.FilterValueQuery,
) (catalog.FilterValuePage, error) {
	if err := catalog.NormalizeFilterValueQuery(&query); err != nil {
		return catalog.FilterValuePage{}, err
	}

	key := filterCacheKey{
		libraryID: query.LibraryID,
		kind:      query.Kind,
		field:     query.Field,
		search:    query.Search,
		match:     query.Match,
		limit:     query.Limit,
	}
	if page, ok := service.lookupFilterCache(key); ok {
		logger().DebugContext(ctx, "filter values cache hit",
			"field", string(query.Field), "library_id", query.LibraryID, "kind", string(query.Kind))
		return page, nil
	}
	logger().DebugContext(ctx, "filter values cache miss",
		"field", string(query.Field), "library_id", query.LibraryID, "kind", string(query.Kind))

	if query.Kind != "" {
		if service.libraries == nil {
			return catalog.FilterValuePage{Items: []string{}}, nil
		}
		libraries, err := service.libraries.List(ctx)
		if err != nil {
			return catalog.FilterValuePage{}, fmt.Errorf("list libraries for kind filter: %w", err)
		}
		ids := make([]uuid.UUID, 0, len(libraries))
		for _, library := range libraries {
			if library.Kind == query.Kind && (query.LibraryID == uuid.Nil || library.ID == query.LibraryID) {
				ids = append(ids, library.ID)
			}
		}
		if len(ids) == 0 {
			page := catalog.FilterValuePage{Items: []string{}}
			service.storeFilterCache(key, page)
			return page, nil
		}
		query.LibraryIDs = ids
		query.LibraryID = uuid.Nil
	}

	page, err := service.engine.FilterValues(ctx, query)
	if err != nil {
		return catalog.FilterValuePage{}, err
	}
	service.storeFilterCache(key, page)
	return page, nil
}

// isBrowseQuery определяет запрос «просто каталог»: без поискового текста и
// фильтров. Его можно отдать напрямую в SQLite (индекс сортировки + LIMIT),
// минуя обход всех документов Bleve (~секунда на большой библиотеке).
// Любые фильтры остаются за Bleve, и на это есть две причины:
//  1. Семантика значений в Bleve (canonical name, нормализованные ISBN и
//     язык) отличается от колонок SQLite (sort_name, сырой isbn с дефисами),
//     см. engine.go.
//  2. План SQLite для фильтра по файлу неустойчив к селективности: скан
//     publications по индексу сортировки мгновенен, когда совпадения плотные,
//     но вырождается в полный обход таблицы (минуты), когда их почти нет
//     (например format=epub&availability=missing). Bleve по пересечению
//     постингов обрабатывает оба случая за время до ~секунды.
func isBrowseQuery(query catalog.PublicationQuery) bool {
	return query.Search == "" &&
		query.SearchTitle == "" &&
		query.SearchAuthor == "" &&
		query.SearchContributor == "" &&
		len(query.Formats) == 0 &&
		query.Availability == "" &&
		len(query.Languages) == 0 &&
		len(query.Authors) == 0 &&
		len(query.Series) == 0 &&
		len(query.Genres) == 0 &&
		len(query.Keywords) == 0 &&
		len(query.ISBNs) == 0 &&
		query.Year == 0 &&
		query.YearMin == 0 &&
		query.YearMax == 0 &&
		query.Rating == 0 &&
		query.RatingMin == 0 &&
		query.Comic.Empty()
}

// lookupFilterCache читает значение из кэша; просроченную запись удаляет.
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

// storeFilterCache записывает значение в кэш с запасным сроком жизни TTL.
func (service *Service) storeFilterCache(key filterCacheKey, page catalog.FilterValuePage) {
	service.filterMu.Lock()
	defer service.filterMu.Unlock()
	service.filterCache[key] = filterCacheEntry{
		items:     page,
		expiresAt: time.Now().Add(filterCacheTTL),
	}
}

// invalidateFilterCache полностью сбрасывает кэш значений фильтров и
// инкрементирует revision, отменяющий результаты незавершённого прогрева.
func (service *Service) invalidateFilterCache() {
	service.filterMu.Lock()
	defer service.filterMu.Unlock()
	service.cacheRevision++
	service.filterCache = make(map[filterCacheKey]filterCacheEntry)
	logger().Info("filter values cache invalidated", "revision", service.cacheRevision)
}

// warmFilterCache фоново вычисляет значения всех фильтров для
// синхронизированной библиотеки и глобального списка, чтобы первый запрос
// UI не ждал секундный фасетный запрос. Результаты не сохраняются, если с
// момента старта прогрева прошла новая синхронизация (revision изменилась).
func (service *Service) warmFilterCache(libraryID uuid.UUID) {
	start := time.Now()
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
	scopes := []uuid.UUID{libraryID, uuid.Nil}
	if libraryID == uuid.Nil {
		// Прогрев при старте сервера: только глобальный список.
		scopes = scopes[:1]
	}
	for _, scope := range scopes {
		for _, field := range fields {
			query := catalog.FilterValueQuery{
				Field:     field,
				Match:     catalog.FilterValueMatchContains,
				LibraryID: scope,
				Limit:     catalog.DefaultFilterValueLimit,
			}
			page, err := service.engine.FilterValues(ctx, query)
			if err != nil {
				if errors.Is(err, ErrIndexSchemaMismatchComic) {
					// Старый индекс ещё не перестроен: комиксные поля появятся
					// после фонового Reindex, прогрев книжных полей не срываем.
					continue
				}
				// Прогрев — оптимизация: его ошибки не ломают синхронизацию,
				// первый реальный запрос просто выполнит фасет сам.
				logger().WarnContext(ctx, "filter cache warmup aborted",
					"library_id", scope, "field", string(field), "error", err)
				return
			}
			service.filterMu.Lock()
			if service.cacheRevision == revision {
				service.filterCache[filterCacheKey{
					libraryID: scope,
					field:     field,
					match:     query.Match,
					limit:     query.Limit,
				}] = filterCacheEntry{
					items:     page,
					expiresAt: time.Now().Add(filterCacheTTL),
				}
			}
			service.filterMu.Unlock()
		}
	}
	logger().Debug("filter cache warmup completed",
		"library_id", libraryID, "duration", time.Since(start))
}

// Reindex выполняет реиндексацию: одной библиотеки инкрементально или,
// при нулевом LibraryID, полного пересоздания индекса со всеми библиотеками.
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
	start := time.Now()
	logger().InfoContext(ctx, "full reindex started")
	if err := service.engine.Recreate(); err != nil {
		logger().ErrorContext(ctx, "full reindex failed", "error", err)
		return ReindexResult{}, fmt.Errorf("recreate search index: %w", err)
	}

	libraries, err := service.libraries.List(ctx)
	if err != nil {
		logger().ErrorContext(ctx, "full reindex failed", "error", err)
		return ReindexResult{}, fmt.Errorf("list libraries for reindex: %w", err)
	}
	for _, library := range libraries {
		if err := service.SyncLibrary(ctx, library.ID); err != nil {
			logger().ErrorContext(ctx, "full reindex failed",
				"library_id", library.ID, "error", err)
			return ReindexResult{}, fmt.Errorf("reindex library %s: %w", library.ID, err)
		}
	}
	logger().InfoContext(ctx, "full reindex completed",
		"count", len(libraries), "duration", time.Since(start))
	return ReindexResult{ReindexedLibraries: len(libraries)}, nil
}
