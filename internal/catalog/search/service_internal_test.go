package search

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

type fakePublicationRepository struct {
	page            catalog.PublicationPage
	byIDs           map[uuid.UUID]catalog.Publication
	byLibrary       map[uuid.UUID]catalog.PublicationPage
	browsePage      catalog.AvailableBrowsePage
	listCalls       int
	byIDsCalls      int
	browseCalls     int
	lastListQuery   catalog.PublicationQuery
	lastBrowseQuery catalog.AvailableBrowseQuery
	err             error
}

func (fake *fakePublicationRepository) ListPublications(
	_ context.Context,
	query catalog.PublicationQuery,
) (catalog.PublicationPage, error) {
	fake.listCalls++
	fake.lastListQuery = query
	if fake.err != nil {
		return catalog.PublicationPage{}, fake.err
	}
	if fake.byLibrary != nil {
		return fake.byLibrary[query.LibraryIDs[0]], nil
	}
	return fake.page, nil
}

func (fake *fakePublicationRepository) ListAvailableBrowseIDs(
	_ context.Context,
	query catalog.AvailableBrowseQuery,
) (catalog.AvailableBrowsePage, error) {
	fake.browseCalls++
	fake.lastBrowseQuery = query
	if fake.err != nil {
		return catalog.AvailableBrowsePage{}, fake.err
	}
	return fake.browsePage, nil
}

func (fake *fakePublicationRepository) ListPublicationsByIDs(
	_ context.Context,
	ids []uuid.UUID,
) ([]catalog.Publication, error) {
	fake.byIDsCalls++
	if fake.err != nil {
		return nil, fake.err
	}
	publications := make([]catalog.Publication, 0, len(ids))
	for _, id := range ids {
		if publication, ok := fake.byIDs[id]; ok {
			publications = append(publications, publication)
		}
	}
	return publications, nil
}

func TestSearchBrowseQueryUsesCatalogRepository(t *testing.T) {
	t.Parallel()

	repository := &fakePublicationRepository{
		page: catalog.PublicationPage{
			Items:    []catalog.Publication{{Title: "из каталога"}},
			Page:     1,
			PageSize: 50,
		},
	}
	// engine == nil: browse-запрос не должен касаться поискового индекса.
	service := NewService(nil, repository, nil)

	queries := []catalog.PublicationQuery{
		{PageSize: 50},
		{LibraryIDs: []uuid.UUID{uuid.Must(uuid.NewV7())}, PageSize: 50},
		{Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderDescending, PageSize: 50},
	}
	for _, query := range queries {
		page, err := service.Search(context.Background(), query)
		if err != nil {
			t.Fatalf("Search(%+v) error = %v", query, err)
		}
		if len(page.Items) != 1 || page.Items[0].Title != "из каталога" {
			t.Errorf("Search(%+v) page = %+v", query, page)
		}
	}
	if repository.listCalls != len(queries) {
		t.Errorf("ListPublications calls = %d, want %d", repository.listCalls, len(queries))
	}
	if repository.byIDsCalls != 0 {
		t.Errorf("ListPublicationsByIDs calls = %d, want 0", repository.byIDsCalls)
	}
}

func TestIsBrowseQuery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		query catalog.PublicationQuery
		want  bool
	}{
		{name: "pure browse", query: catalog.PublicationQuery{}, want: true},
		{name: "library scope", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{uuid.Must(uuid.NewV7())}}, want: true},
		{name: "sort stays browse", query: catalog.PublicationQuery{Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderDescending}, want: true},
		{name: "search text uses Bleve", query: catalog.PublicationQuery{Search: "хорус"}, want: false},
		// Любой фильтр уходит в Bleve: семантика значений отличается от
		// колонок SQLite (нормализация ISBN/языка, canonical name), а план
		// SQLite для фильтра по файлу неустойчив к селективности.
		{name: "format uses Bleve", query: catalog.PublicationQuery{Formats: []string{"fb2"}}, want: false},
		{name: "availability uses Bleve", query: catalog.PublicationQuery{Availability: "available"}, want: false},
		{name: "year uses Bleve", query: catalog.PublicationQuery{Year: 2006}, want: false},
		{name: "rating uses Bleve", query: catalog.PublicationQuery{Rating: 8}, want: false},
		{name: "ratingMin uses Bleve", query: catalog.PublicationQuery{RatingMin: 4}, want: false},
		{name: "isbn uses Bleve", query: catalog.PublicationQuery{ISBNs: []string{"9785170123456"}}, want: false},
		{name: "author uses Bleve", query: catalog.PublicationQuery{Authors: []string{"Абнетт"}}, want: false},
		{name: "series uses Bleve", query: catalog.PublicationQuery{Series: []string{"Хорус"}}, want: false},
		{name: "genre uses Bleve", query: catalog.PublicationQuery{Genres: []string{"sf"}}, want: false},
		{name: "keyword uses Bleve", query: catalog.PublicationQuery{Keywords: []string{"heresy"}}, want: false},
		{name: "language uses Bleve", query: catalog.PublicationQuery{Languages: []string{"ru"}}, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isBrowseQuery(test.query); got != test.want {
				t.Errorf("isBrowseQuery(%+v) = %v, want %v", test.query, got, test.want)
			}
		})
	}
}

// TestSearchBlevePathReportsHasMore проверяет, что на поисковом пути
// (Bleve) hasMore не зависит от длины среза ID: engine возвращает не больше
// PageSize идентификаторов, признак следующей страницы — курсор.
func TestSearchBlevePathReportsHasMore(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "hasmore.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	publications := []catalog.Publication{
		testPublication(libraryID, "Возвышение Хоруса", "Дэн Абнетт", "ru", "fb2", now),
		testPublication(libraryID, "Хорус. Ложные боги", "Грэм Макнилл", "ru", "fb2", now.Add(time.Second)),
		testPublication(libraryID, "Хорус. Галактика в огне", "Бен Каунтер", "ru", "fb2", now.Add(2*time.Second)),
	}

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	byIDs := make(map[uuid.UUID]catalog.Publication, len(publications))
	for _, publication := range publications {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
		byIDs[publication.ID] = publication
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	service := NewService(engine, &fakePublicationRepository{byIDs: byIDs}, nil)
	page, err := service.Search(ctx, catalog.PublicationQuery{Search: "хорус", PageSize: 2})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("len(Items) = %d, want 2", len(page.Items))
	}
	if !page.HasMore {
		t.Error("HasMore = false, want true (есть третья книга)")
	}
	if page.NextCursor == "" {
		t.Error("NextCursor пуст, want непустой")
	}

	last, err := service.Search(ctx, catalog.PublicationQuery{Search: "хорус", PageSize: 10})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if last.HasMore {
		t.Error("HasMore = true на последней странице, want false")
	}
}

func TestSearchFieldScopedAndTotal(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "service-field-search.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	first := testPublication(libraryID, "Хорус", "Анна Автор", "ru", "fb2", now)
	first.ISBN = "9785170000000"
	second := testPublication(libraryID, "Другая книга", "Хорус Автор", "ru", "fb2", now.Add(time.Second))
	third := testPublication(libraryID, "Хорус. Ложные боги", "Борис Автор", "ru", "fb2", now.Add(2*time.Second))

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	byIDs := make(map[uuid.UUID]catalog.Publication, 3)
	for _, publication := range []catalog.Publication{first, second, third} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
		byIDs[publication.ID] = publication
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	service := NewService(engine, &fakePublicationRepository{byIDs: byIDs}, nil)
	if isBrowseQuery(catalog.PublicationQuery{SearchTitle: "Хорус"}) {
		t.Fatal("SearchTitle must not use SQLite browse path")
	}
	if isBrowseQuery(catalog.PublicationQuery{SearchAuthor: "Хорус"}) {
		t.Fatal("SearchAuthor must not use SQLite browse path")
	}
	if isBrowseQuery(catalog.PublicationQuery{SearchContributor: "Хорус"}) {
		t.Fatal("SearchContributor must not use SQLite browse path")
	}

	titlePage, err := service.Search(ctx, catalog.PublicationQuery{SearchTitle: "Хорус", PageSize: 1})
	if err != nil {
		t.Fatalf("title Search() error = %v", err)
	}
	if len(titlePage.Items) != 1 || !titlePage.HasMore {
		t.Fatalf("title page = %+v, want one item with HasMore", titlePage)
	}
	if titlePage.Total == nil || *titlePage.Total != 2 {
		t.Fatalf("title page Total = %v, want 2", titlePage.Total)
	}
	titleSecond, err := service.Search(ctx, catalog.PublicationQuery{SearchTitle: "Хорус", Page: 2, PageSize: 1})
	if err != nil {
		t.Fatalf("title second page Search() error = %v", err)
	}
	if titleSecond.Total == nil || *titleSecond.Total != 2 {
		t.Fatalf("second page Total = %v, want 2", titleSecond.Total)
	}

	for _, field := range []string{"author", "contributor"} {
		query := catalog.PublicationQuery{SearchAuthor: "Хорус", PageSize: 10}
		if field == "contributor" {
			query = catalog.PublicationQuery{SearchContributor: "Хорус", PageSize: 10}
		}
		page, err := service.Search(ctx, query)
		if err != nil {
			t.Fatalf("%s Search() error = %v", field, err)
		}
		if len(page.Items) != 1 || page.Items[0].ID != second.ID {
			t.Errorf("%s search items = %+v, want only %s", field, page.Items, second.ID)
		}
		if page.Total == nil || *page.Total != 1 {
			t.Errorf("%s search Total = %v, want 1", field, page.Total)
		}
	}

	isbnPage, err := service.Search(ctx, catalog.PublicationQuery{ISBNs: []string{"978-5-17-000000-0"}, PageSize: 10})
	if err != nil {
		t.Fatalf("ISBN Search() error = %v", err)
	}
	if len(isbnPage.Items) != 1 || isbnPage.Items[0].ID != first.ID {
		t.Errorf("ISBN search items = %+v, want only %s", isbnPage.Items, first.ID)
	}
}

func TestSearchHideDuplicatesUsesBleveDeduplication(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "service-dedup.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	first := testPublication(libraryID, "Анджело", "Александр Пушкин", "ru", "fb2", time.Now().UTC())
	second := testPublication(libraryID, "Анджело", "Александр Пушкин", "ru", "epub", time.Now().UTC())
	first.File.Availability = "missing"
	second.File.Availability = "available"

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range []catalog.Publication{first, second} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	repository := &fakePublicationRepository{
		byIDs: map[uuid.UUID]catalog.Publication{
			first.ID:  first,
			second.ID: second,
		},
	}
	service := NewService(engine, repository, nil)

	// Пустой browse-запрос с hideDuplicates=true не может пойти через SQLite:
	// дедупликация обязана пройти через Bleve.
	page, err := service.Search(ctx, catalog.PublicationQuery{HideDuplicates: true, PageSize: 50})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if repository.listCalls != 0 {
		t.Errorf("ListPublications calls = %d, want 0 (browse shortcut must be skipped)", repository.listCalls)
	}
	if repository.byIDsCalls != 1 {
		t.Errorf("ListPublicationsByIDs calls = %d, want 1", repository.byIDsCalls)
	}
	if len(page.Items) != 1 || page.Items[0].ID != second.ID {
		t.Errorf("page.Items = %+v, want one available representative %s", page.Items, second.ID)
	}
	if page.HasMore {
		t.Errorf("HasMore = true, want false")
	}
}

func TestReindexWithoutLibraryRecreatesIndex(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "service-reindex.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryA := uuid.Must(uuid.NewV7())
	libraryB := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	bookA := testPublication(libraryA, "Анджело", "Александр Пушкин", "ru", "fb2", now)
	bookB := testPublication(libraryB, "Борис Годунов", "Александр Пушкин", "ru", "fb2", now.Add(time.Second))

	repository := &fakePublicationRepository{
		byIDs: map[uuid.UUID]catalog.Publication{
			bookA.ID: bookA,
			bookB.ID: bookB,
		},
		byLibrary: map[uuid.UUID]catalog.PublicationPage{
			libraryA: {Items: []catalog.Publication{bookA}, PageSize: catalog.MaxPublicationLimit},
			libraryB: {Items: []catalog.Publication{bookB}, PageSize: catalog.MaxPublicationLimit},
		},
	}
	libraries := &fakeLibraryRepository{libraries: []catalog.Library{
		{ID: libraryA, Name: "A"},
		{ID: libraryB, Name: "B"},
	}}
	service := NewService(engine, repository, libraries)

	ctx := context.Background()
	result, err := service.Reindex(ctx, ReindexRequest{})
	if err != nil {
		t.Fatalf("Reindex() error = %v", err)
	}
	if result.ReindexedLibraries != 2 {
		t.Errorf("ReindexedLibraries = %d, want 2", result.ReindexedLibraries)
	}
	if !engine.schemaHasDuplicateKey {
		t.Errorf("schemaHasDuplicateKey = false after full reindex")
	}

	countGroups := func() int {
		page, err := service.Search(ctx, catalog.PublicationQuery{
			Search:         "пушкин",
			Authors:        []string{"пушкин"},
			HideDuplicates: true,
			PageSize:       50,
		})
		if err != nil {
			t.Fatalf("Search() error = %v", err)
		}
		return len(page.Items)
	}
	if groups := countGroups(); groups != 2 {
		t.Errorf("groups after full reindex = %d, want 2", groups)
	}

	// Reindex одной библиотеки остаётся инкрементальным: документы другой
	// библиотеки не пропадают.
	if _, err := service.Reindex(ctx, ReindexRequest{LibraryID: libraryB}); err != nil {
		t.Fatalf("Reindex(library) error = %v", err)
	}
	if groups := countGroups(); groups != 2 {
		t.Errorf("groups after library reindex = %d, want 2 (other library must be kept)", groups)
	}
}

type fakeLibraryRepository struct {
	libraries []catalog.Library
	err       error
}

func (fake *fakeLibraryRepository) List(context.Context) ([]catalog.Library, error) {
	return fake.libraries, fake.err
}

func TestListFilterValuesUsesAndInvalidatesCache(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "cache.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	publication := testPublication(libraryID, "Возвышение Хоруса", "Дэн Абнетт", "ru", "fb2", time.Now().UTC())
	repository := &fakePublicationRepository{
		page: catalog.PublicationPage{
			Items:    []catalog.Publication{publication},
			HasMore:  false,
			PageSize: catalog.MaxPublicationLimit,
		},
	}
	service := NewService(engine, repository, nil)

	ctx := context.Background()
	if err := service.SyncLibrary(ctx, libraryID); err != nil {
		t.Fatalf("SyncLibrary() error = %v", err)
	}

	query := catalog.FilterValueQuery{Field: catalog.FilterValueAuthors, LibraryID: libraryID, Limit: 10}
	first, err := service.ListFilterValues(ctx, query)
	if err != nil {
		t.Fatalf("ListFilterValues() error = %v", err)
	}
	if len(first.Items) == 0 {
		t.Fatalf("ListFilterValues() items = %v, want authors", first.Items)
	}

	service.filterMu.Lock()
	cached := len(service.filterCache)
	service.filterMu.Unlock()
	if cached == 0 {
		t.Fatalf("filter cache is empty after ListFilterValues")
	}

	second, err := service.ListFilterValues(ctx, query)
	if err != nil {
		t.Fatalf("ListFilterValues() second call error = %v", err)
	}
	if len(second.Items) != len(first.Items) || second.Items[0] != first.Items[0] {
		t.Errorf("cached filter values = %v, want %v", second.Items, first.Items)
	}

	// Прогрев кэша после синхронизации идёт в фоне — ждём его появления.
	var cachedAfterSync int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		service.filterMu.Lock()
		cachedAfterSync = len(service.filterCache)
		service.filterMu.Unlock()
		if cachedAfterSync > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if cachedAfterSync == 0 {
		t.Fatalf("filter cache was not warmed after SyncLibrary")
	}

	third, err := service.ListFilterValues(ctx, query)
	if err != nil {
		t.Fatalf("ListFilterValues() after sync error = %v", err)
	}
	if len(third.Items) == 0 || third.Items[0] != first.Items[0] {
		t.Errorf("filter values after sync = %v, want %v", third.Items, first.Items)
	}
}

func TestListFilterValuesByLibraryKind(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "kind.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	bookLibID := uuid.Must(uuid.NewV7())
	comicLibID := uuid.Must(uuid.NewV7())
	ctx := context.Background()
	bookPub := testPublication(bookLibID, "Возвышение Хоруса", "Дэн Абнетт", "ru", "fb2", time.Now().UTC())
	comicPub := testPublication(comicLibID, "Batman", "Tom King", "en", "cbz", time.Now().UTC())
	for libID, pub := range map[uuid.UUID]catalog.Publication{bookLibID: bookPub, comicLibID: comicPub} {
		if err := engine.BeginLibrarySync(ctx, libID); err != nil {
			t.Fatalf("BeginLibrarySync: %v", err)
		}
		if err := engine.IndexPublication(pub); err != nil {
			_ = engine.EndLibrarySync()
			t.Fatalf("index publication: %v", err)
		}
		if err := engine.EndLibrarySync(); err != nil {
			t.Fatalf("EndLibrarySync: %v", err)
		}
	}

	libraries := &fakeLibraryRepository{libraries: []catalog.Library{
		{ID: bookLibID, Name: "Books", Kind: catalog.LibraryKindBooks},
		{ID: comicLibID, Name: "Comics", Kind: catalog.LibraryKindComics},
	}}
	service := NewService(engine, &fakePublicationRepository{}, libraries)

	books, err := service.ListFilterValues(ctx, catalog.FilterValueQuery{Field: catalog.FilterValueAuthors, Kind: catalog.LibraryKindBooks, Limit: 10})
	if err != nil {
		t.Fatalf("ListFilterValues(books) error = %v", err)
	}
	if len(books.Items) != 1 || books.Items[0] != "Дэн Абнетт" {
		t.Errorf("books authors = %v, want только Дэн Абнетт", books.Items)
	}

	comics, err := service.ListFilterValues(ctx, catalog.FilterValueQuery{Field: catalog.FilterValueAuthors, Kind: catalog.LibraryKindComics, Limit: 10})
	if err != nil {
		t.Fatalf("ListFilterValues(comics) error = %v", err)
	}
	if len(comics.Items) != 1 || comics.Items[0] != "Tom King" {
		t.Errorf("comics authors = %v, want только Tom King", comics.Items)
	}

	// Повторный запрос к books не должен попасть в кэш comics (разный kind в ключе).
	cachedBooks, err := service.ListFilterValues(ctx, catalog.FilterValueQuery{Field: catalog.FilterValueAuthors, Kind: catalog.LibraryKindBooks, Limit: 10})
	if err != nil || len(cachedBooks.Items) != 1 || cachedBooks.Items[0] != "Дэн Абнетт" {
		t.Errorf("cached books authors = %v (err=%v), want Дэн Абнетт", cachedBooks.Items, err)
	}

	// Скоуп чужой библиотеки с указанным kind даёт пустой список без обращения к Bleve.
	mismatch, err := service.ListFilterValues(ctx, catalog.FilterValueQuery{
		Field: catalog.FilterValueAuthors, Kind: catalog.LibraryKindComics, LibraryID: bookLibID, Limit: 10,
	})
	if err != nil || len(mismatch.Items) != 0 {
		t.Errorf("mismatched library/kind items = %v (err=%v), want пусто", mismatch.Items, err)
	}
}

func TestSearchScopesQueryToLibraryKind(t *testing.T) {
	t.Parallel()

	bookA := uuid.Must(uuid.NewV7())
	bookB := uuid.Must(uuid.NewV7())
	comicLib := uuid.Must(uuid.NewV7())
	libraries := &fakeLibraryRepository{libraries: []catalog.Library{
		{ID: bookA, Kind: catalog.LibraryKindBooks},
		{ID: bookB, Kind: catalog.LibraryKindBooks},
		{ID: comicLib, Kind: catalog.LibraryKindComics},
	}}
	repo := &fakePublicationRepository{page: catalog.PublicationPage{Items: []catalog.Publication{}, PageSize: 24}}
	service := NewService(nil, repo, libraries)
	ctx := context.Background()

	// Без явного libraryId kind=books подставляет все книжные библиотеки и не пускает комиксную.
	if _, err := service.Search(ctx, catalog.PublicationQuery{Kind: catalog.LibraryKindBooks, PageSize: 24}); err != nil {
		t.Fatalf("Search(books) error = %v", err)
	}
	got := map[uuid.UUID]bool{}
	for _, id := range repo.lastListQuery.LibraryIDs {
		got[id] = true
	}
	if len(got) != 2 || !got[bookA] || !got[bookB] {
		t.Errorf("LibraryIDs = %v, want ровно bookA и bookB", repo.lastListQuery.LibraryIDs)
	}

	// Явно выбранная комиксная библиотека при kind=books пересекается в пустой результат без запроса к SQLite.
	callsBefore := repo.listCalls
	empty, err := service.Search(ctx, catalog.PublicationQuery{
		Kind: catalog.LibraryKindBooks, LibraryIDs: []uuid.UUID{comicLib}, PageSize: 24,
	})
	if err != nil {
		t.Fatalf("Search(books, comic library) error = %v", err)
	}
	if len(empty.Items) != 0 || repo.listCalls != callsBefore {
		t.Errorf("empty = %+v, listCalls delta = %d, want 0 вызовов SQLite", empty.Items, repo.listCalls-callsBefore)
	}
}
