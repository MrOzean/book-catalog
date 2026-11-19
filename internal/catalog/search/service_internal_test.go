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
	page       catalog.PublicationPage
	byIDs      map[uuid.UUID]catalog.Publication
	byLibrary  map[uuid.UUID]catalog.PublicationPage
	listCalls  int
	byIDsCalls int
	err        error
}

func (fake *fakePublicationRepository) ListPublications(
	_ context.Context,
	query catalog.PublicationQuery,
) (catalog.PublicationPage, error) {
	fake.listCalls++
	if fake.err != nil {
		return catalog.PublicationPage{}, fake.err
	}
	if fake.byLibrary != nil {
		return fake.byLibrary[query.LibraryID], nil
	}
	return fake.page, nil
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
		{LibraryID: uuid.Must(uuid.NewV7()), PageSize: 50},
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
			Author:         "пушкин",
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
