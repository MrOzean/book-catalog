package search_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/catalog/search"
	catalogstore "bookcatalog/internal/catalog/sqlite"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

func TestImportSyncsBleveIndexAndSearchHydratesFromSQLite(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tempDir := t.TempDir()
	database, err := sqlite.Open(filepath.Join(tempDir, "catalog.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer database.Close()
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	libraryStore := catalogstore.NewLibraryStore(database)
	publicationStore := catalogstore.NewPublicationStore(database)
	engine, err := search.Open(filepath.Join(tempDir, "search", "publications.bleve"))
	if err != nil {
		t.Fatalf("search.Open() error = %v", err)
	}
	defer engine.Close()
	searchService := search.NewService(engine, publicationStore, libraryStore)

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	library := catalog.Library{
		ID:         libraryID,
		Name:       "Search test",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   filepath.Join(tempDir, "library"),
		Enabled:    true,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}
	writeSearchTestFile(t, filepath.Join(library.RootPath, "horus.fb2"), `<?xml version="1.0" encoding="utf-8"?>
<FictionBook><description><title-info>
<genre>sf_action</genre>
<author><first-name>Дэн</first-name><last-name>Абнетт</last-name></author>
<book-title>Возвышение Хоруса</book-title>
<lang>ru</lang>
<sequence name="Ересь Хоруса" number="1"/>
</title-info></description></FictionBook>`)

	importer := importing.NewService(
		libraryStore,
		publicationStore,
		importing.OSFolderScanner{}, nil, importing.OSINPXScanner{}, searchService,
	)
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID}); err != nil {
		t.Fatalf("ImportLibrary() error = %v", err)
	}

	page, err := searchService.Search(ctx, catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{library.ID},
		Search:     "Хоруса",
		PageSize:   10,
	})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("search items = %+v, want one", page.Items)
	}
	publication := page.Items[0]
	if publication.Title != "Возвышение Хоруса" || publication.Language != "ru" {
		t.Errorf("hydrated publication = %+v", publication)
	}
	if len(publication.Authors) != 1 || publication.Authors[0].Name != "Дэн Абнетт" {
		t.Errorf("authors = %+v", publication.Authors)
	}
	if publication.SeriesName != "Ересь Хоруса" || publication.File == nil || publication.File.Format != "fb2" {
		t.Errorf("series/file = %+v", publication)
	}

	authorValues, err := searchService.ListFilterValues(ctx, catalog.FilterValueQuery{
		Field:     catalog.FilterValueAuthors,
		LibraryID: library.ID,
		Search:    "дэн",
		Limit:     10,
	})
	if err != nil {
		t.Fatalf("ListFilterValues() error = %v", err)
	}
	if len(authorValues.Items) != 1 || authorValues.Items[0] != "Дэн Абнетт" {
		t.Errorf("author filter values = %+v", authorValues.Items)
	}

	reindex, err := searchService.Reindex(ctx, search.ReindexRequest{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("Reindex() error = %v", err)
	}
	if reindex.ReindexedLibraries != 1 {
		t.Errorf("ReindexResult = %+v", reindex)
	}
	afterReindex, err := searchService.Search(ctx, catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{library.ID},
		Search:     "Абнетт",
		PageSize:   10,
	})
	if err != nil {
		t.Fatalf("Search() after reindex error = %v", err)
	}
	if len(afterReindex.Items) != 1 || afterReindex.Items[0].ID != publication.ID {
		t.Errorf("search after reindex = %+v", afterReindex.Items)
	}
}

func writeSearchTestFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
}
