package catalogsqlite

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

func TestFolderImportPublishesAndPreservesPublicationIdentity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tempDir := t.TempDir()
	databasePath := filepath.Join(tempDir, "catalog.sqlite")
	database, err := sqlite.Open(databasePath, 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer database.Close()
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	libraryID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid.NewV7() error = %v", err)
	}
	now := time.Now().UTC()
	library := catalog.Library{
		ID:         libraryID,
		Name:       "Own",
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

	writeFile(t, filepath.Join(library.RootPath, "First_Book.fb2"), "one")
	writeFile(t, filepath.Join(library.RootPath, "nested", "Second Book.epub"), "two")
	writeFile(t, filepath.Join(library.RootPath, "ignored.doc"), "ignore")

	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
	firstResult, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("first ImportLibrary() error = %v", err)
	}
	if firstResult.Generation.Status != catalog.GenerationStatusPublished {
		t.Errorf("generation status = %q, want published", firstResult.Generation.Status)
	}
	if firstResult.Generation.Revision != 1 {
		t.Errorf("generation revision = %d, want 1", firstResult.Generation.Revision)
	}
	if firstResult.ImportedCount != 2 {
		t.Errorf("ImportedCount = %d, want 2", firstResult.ImportedCount)
	}

	firstPublications := listAllPublications(t, importer, library.ID)
	if len(firstPublications) != 2 {
		t.Fatalf("first publications = %d, want 2", len(firstPublications))
	}
	firstByKey := publicationsByKey(firstPublications)
	firstID := firstByKey["First_Book.fb2"].ID
	firstFileID := firstByKey["First_Book.fb2"].File.ID
	if firstID.Version() != 7 {
		t.Errorf("publication UUID version = %d, want 7", firstID.Version())
	}
	if firstByKey["First_Book.fb2"].File.Format != "fb2" {
		t.Errorf("FB2 file = %+v", firstByKey["First_Book.fb2"].File)
	}
	if firstByKey["nested/Second Book.epub"].Title != "Second Book" {
		t.Errorf("EPUB title = %q", firstByKey["nested/Second Book.epub"].Title)
	}

	updatedLibrary, err := libraryStore.Get(ctx, library.ID)
	if err != nil {
		t.Fatalf("Get(library) error = %v", err)
	}
	if updatedLibrary.ActiveGenerationID == nil || *updatedLibrary.ActiveGenerationID != firstResult.Generation.ID {
		t.Errorf("active generation = %v, want %s", updatedLibrary.ActiveGenerationID, firstResult.Generation.ID)
	}

	writeFile(t, filepath.Join(library.RootPath, "First_Book.fb2"), "one with a new size")
	secondResult, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("second ImportLibrary() error = %v", err)
	}
	if secondResult.Generation.Revision != 2 {
		t.Errorf("second revision = %d, want 2", secondResult.Generation.Revision)
	}

	secondPublications := listAllPublications(t, importer, library.ID)
	secondByKey := publicationsByKey(secondPublications)
	if secondByKey["First_Book.fb2"].ID != firstID {
		t.Errorf(
			"changed file changed publication ID: got %s, want %s",
			secondByKey["First_Book.fb2"].ID,
			firstID,
		)
	}
	if secondByKey["First_Book.fb2"].File.ID != firstFileID {
		t.Errorf(
			"reimport changed media file ID: got %s, want %s",
			secondByKey["First_Book.fb2"].File.ID,
			firstFileID,
		)
	}
	if secondByKey["First_Book.fb2"].File.Size == firstByKey["First_Book.fb2"].File.Size {
		t.Error("media file size was not updated")
	}

	if err := os.Remove(filepath.Join(library.RootPath, "nested", "Second Book.epub")); err != nil {
		t.Fatalf("remove EPUB: %v", err)
	}
	thirdResult, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("third ImportLibrary() error = %v", err)
	}
	if thirdResult.ImportedCount != 1 {
		t.Errorf("third ImportedCount = %d, want 1", thirdResult.ImportedCount)
	}

	thirdPublications := listAllPublications(t, importer, library.ID)
	if len(thirdPublications) != 1 || thirdPublications[0].ID != firstID {
		t.Errorf("remaining publications = %+v, want one publication %s", thirdPublications, firstID)
	}
}

func TestFolderImportStoresParsedMetadataAndAuthors(t *testing.T) {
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

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	library := catalog.Library{
		ID:         libraryID,
		Name:       "Metadata",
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
	writeFile(t, filepath.Join(library.RootPath, "metadata.fb2"), `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">
  <description>
    <title-info>
      <genre>sf_action</genre>
      <author><first-name>Иван</first-name><last-name>Петров</last-name></author>
      <book-title>Книга метаданных</book-title>
      <annotation><p>Аннотация книги</p><p>Второй абзац.</p></annotation>
      <date>2020-01-01</date>
      <keywords>тест, metadata</keywords>
      <lang>ru</lang>
      <sequence name="Серия метаданных" number="1"/>
    </title-info>
    <publish-info><isbn>9785171234567</isbn></publish-info>
  </description>
</FictionBook>`)

	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID}); err != nil {
		t.Fatalf("ImportLibrary() error = %v", err)
	}

	page, err := importer.ListPublications(ctx, catalog.PublicationQuery{LibraryIDs: []uuid.UUID{library.ID}})
	if err != nil {
		t.Fatalf("ListPublications() error = %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("publications = %+v, want one", page.Items)
	}
	publication := page.Items[0]
	if publication.Title != "Книга метаданных" || publication.Language != "ru" || publication.Year != 2020 {
		t.Errorf("metadata = %+v", publication)
	}
	if publication.Annotation != "Аннотация книги\nВторой абзац." {
		t.Errorf("annotation = %q", publication.Annotation)
	}
	if publication.ISBN != "9785171234567" || publication.SeriesName != "Серия метаданных" || publication.SeriesNumber != "1" {
		t.Errorf("identifiers/series = %+v", publication)
	}
	if len(publication.Genres) != 1 || publication.Genres[0] != "sf_action" {
		t.Errorf("genres = %+v", publication.Genres)
	}
	if len(publication.Keywords) != 2 || publication.Keywords[1] != "metadata" {
		t.Errorf("keywords = %+v", publication.Keywords)
	}
	if len(publication.Authors) != 1 || publication.Authors[0].Name != "Иван Петров" || publication.Authors[0].Role != "author" {
		t.Errorf("authors = %+v", publication.Authors)
	}

	authorSearch, err := importer.ListPublications(ctx, catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{library.ID},
		Search:     "Иван Петров",
	})
	if err != nil {
		t.Fatalf("author search error = %v", err)
	}
	if len(authorSearch.Items) != 1 || authorSearch.Items[0].ID != publication.ID {
		t.Errorf("author search items = %+v", authorSearch.Items)
	}

	filterTests := []struct {
		name  string
		query catalog.PublicationQuery
	}{
		{name: "author", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{library.ID}, Authors: []string{"Иван Петров"}}},
		{name: "series", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{library.ID}, Series: []string{"Серия метаданных"}}},
		{name: "genre", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{library.ID}, Genres: []string{"sf_action"}}},
		{name: "keyword", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{library.ID}, Keywords: []string{"metadata"}}},
		{name: "isbn", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{library.ID}, ISBNs: []string{"9785171234567"}}},
		{name: "year", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{library.ID}, Year: 2020}},
	}
	for _, filterTest := range filterTests {
		filtered, err := importer.ListPublications(ctx, filterTest.query)
		if err != nil {
			t.Fatalf("%s filter error = %v", filterTest.name, err)
		}
		if len(filtered.Items) != 1 || filtered.Items[0].ID != publication.ID {
			t.Errorf("%s filter items = %+v", filterTest.name, filtered.Items)
		}
	}

	filtered, err := importer.ListPublications(ctx, catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{library.ID},
		Authors:    []string{"Иван Петров"},
		Series:     []string{"Серия метаданных"},
		Genres:     []string{"sf_action"},
		Keywords:   []string{"metadata"},
		ISBNs:      []string{"9785171234567"},
		Year:       2020,
	})
	if err != nil {
		t.Fatalf("filtered ListPublications() error = %v", err)
	}
	if len(filtered.Items) != 1 || filtered.Items[0].ID != publication.ID {
		t.Errorf("filtered items = %+v", filtered.Items)
	}

	// Фильтры-списки: OR по умолчанию, AND — совпадение со всеми значениями,
	// диапазон годов — включительные границы.
	listTests := []struct {
		name    string
		query   catalog.PublicationQuery
		wantLen int
	}{
		{name: "authors OR", query: catalog.PublicationQuery{Authors: []string{"Иван Петров", "Никто Неизвестный"}}, wantLen: 1},
		{name: "authors AND without match", query: catalog.PublicationQuery{Authors: []string{"Иван Петров", "Никто Неизвестный"}, AuthorOperation: catalog.FilterOperationAnd}, wantLen: 0},
		{name: "keywords AND with match", query: catalog.PublicationQuery{Keywords: []string{"тест", "metadata"}, KeywordOperation: catalog.FilterOperationAnd}, wantLen: 1},
		{name: "genres AND without match", query: catalog.PublicationQuery{Genres: []string{"sf_action", "detective"}, GenreOperation: catalog.FilterOperationAnd}, wantLen: 0},
		{name: "languages OR", query: catalog.PublicationQuery{Languages: []string{"en", "ru"}}, wantLen: 1},
		{name: "isbns OR", query: catalog.PublicationQuery{ISBNs: []string{"9785171234567", "9780000000000"}}, wantLen: 1},
		{name: "year range with match", query: catalog.PublicationQuery{YearMin: 2000, YearMax: 2025}, wantLen: 1},
		{name: "year range without match", query: catalog.PublicationQuery{YearMin: 2021, YearMax: 2025}, wantLen: 0},
		{name: "yearMax only", query: catalog.PublicationQuery{YearMax: 2020}, wantLen: 1},
		{name: "yearMin only", query: catalog.PublicationQuery{YearMin: 2021}, wantLen: 0},
	}
	for _, listTest := range listTests {
		listTest.query.LibraryIDs = []uuid.UUID{library.ID}
		listed, err := importer.ListPublications(ctx, listTest.query)
		if err != nil {
			t.Fatalf("%s error = %v", listTest.name, err)
		}
		if len(listed.Items) != listTest.wantLen {
			t.Errorf("%s items = %+v, want %d", listTest.name, listed.Items, listTest.wantLen)
		}
	}
}

func TestFolderImportPersistsScanIssues(t *testing.T) {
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

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	library := catalog.Library{
		ID:         libraryID,
		Name:       "Issues",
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
	writeFile(t, filepath.Join(library.RootPath, "valid.fb2"), `<?xml version="1.0"?><FictionBook><description><title-info><book-title>Valid</book-title><author><first-name>Old</first-name><last-name>Author</last-name></author></title-info></description></FictionBook>`)
	writeFile(t, filepath.Join(library.RootPath, "broken.fb2"), "not xml")

	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
	result, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("ImportLibrary() error = %v", err)
	}
	if result.ImportedCount != 2 || result.IssueCount != 1 {
		t.Fatalf("import result = %+v, want 2 publications and 1 issue", result)
	}

	generationPage, err := importer.ListGenerations(ctx, catalog.ImportGenerationQuery{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("ListGenerations() error = %v", err)
	}
	if len(generationPage.Items) != 1 {
		t.Fatalf("generations = %+v, want one", generationPage.Items)
	}
	if generationPage.Total != 1 {
		t.Errorf("generation page total = %d, want 1", generationPage.Total)
	}
	if generationPage.Items[0].ID != result.Generation.ID || generationPage.Items[0].Revision != 1 || generationPage.Items[0].Status != catalog.GenerationStatusPublished {
		t.Errorf("generation = %+v", generationPage.Items[0])
	}

	issuePage, err := importer.ListScanIssues(ctx, catalog.ScanIssueQuery{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("ListScanIssues() error = %v", err)
	}
	if len(issuePage.Items) != 1 {
		t.Fatalf("scan issues = %+v, want one", issuePage.Items)
	}
	if issuePage.Total != 1 {
		t.Errorf("issue page total = %d, want 1", issuePage.Total)
	}
	issue := issuePage.Items[0]
	if issue.Path != "broken.fb2" || issue.Code != string(catalog.ScanIssueCodeMetadataParse) {
		t.Errorf("scan issue = %+v", issue)
	}
	if issue.GenerationID == nil || *issue.GenerationID != result.Generation.ID {
		t.Errorf("scan issue generation = %v, want %s", issue.GenerationID, result.Generation.ID)
	}

	generationIssues, err := importer.ListScanIssues(ctx, catalog.ScanIssueQuery{GenerationID: result.Generation.ID})
	if err != nil {
		t.Fatalf("ListScanIssues(generation) error = %v", err)
	}
	if len(generationIssues.Items) != 1 || generationIssues.Items[0].ID != issue.ID {
		t.Errorf("generation scan issues = %+v", generationIssues.Items)
	}

	writeFile(t, filepath.Join(library.RootPath, "valid.fb2"), `<?xml version="1.0"?><FictionBook><description><title-info><book-title>Valid</book-title><author><first-name>New</first-name><last-name>Author</last-name></author></title-info></description></FictionBook>`)
	secondResult, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("second ImportLibrary() error = %v", err)
	}
	if secondResult.Generation.Revision != 2 || secondResult.IssueCount != 1 {
		t.Fatalf("second import result = %+v", secondResult)
	}

	cleanupResult, err := publicationStore.CleanupLibrary(ctx, library.ID)
	if err != nil {
		t.Fatalf("CleanupLibrary() error = %v", err)
	}
	expectedCleanup := catalog.CleanupResult{
		RemovedPublications: 0,
		RemovedMediaFiles:   0,
		RemovedGenerations:  1,
		RemovedScanIssues:   2,
		RemovedContributors: 1,
	}
	if cleanupResult != expectedCleanup {
		t.Errorf("cleanup result = %+v, want %+v", cleanupResult, expectedCleanup)
	}

	remainingPublications := listAllPublications(t, importer, library.ID)
	if len(remainingPublications) != 2 {
		t.Fatalf("remaining publications = %+v", remainingPublications)
	}
	validPublication := publicationsByKey(remainingPublications)["valid.fb2"]
	if len(validPublication.Authors) != 1 || validPublication.Authors[0].Name != "New Author" {
		t.Errorf("valid publication after cleanup = %+v", validPublication)
	}
	remainingGenerations, err := importer.ListGenerations(ctx, catalog.ImportGenerationQuery{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("ListGenerations() after cleanup error = %v", err)
	}
	if len(remainingGenerations.Items) != 1 || remainingGenerations.Items[0].ID != secondResult.Generation.ID {
		t.Errorf("remaining generations = %+v", remainingGenerations.Items)
	}
	remainingIssues, err := importer.ListScanIssues(ctx, catalog.ScanIssueQuery{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("ListScanIssues() after cleanup error = %v", err)
	}
	if len(remainingIssues.Items) != 0 {
		t.Errorf("remaining issues = %+v", remainingIssues.Items)
	}

	if err := publicationStore.DeleteLibrary(ctx, library.ID); err != nil {
		t.Fatalf("DeleteLibrary() error = %v", err)
	}
	if _, err := libraryStore.Get(ctx, library.ID); !errors.Is(err, catalog.ErrLibraryNotFound) {
		t.Errorf("Get() after delete error = %v, want ErrLibraryNotFound", err)
	}
}

func TestPublicationPaginationSupportsPageAndCursorModes(t *testing.T) {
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

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	library := catalog.Library{
		ID:         libraryID,
		Name:       "Paged",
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
	for _, name := range []string{"A.fb2", "B.epub", "C.fb2", "D.epub"} {
		writeFile(t, filepath.Join(library.RootPath, name), name)
	}

	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID}); err != nil {
		t.Fatalf("ImportLibrary() error = %v", err)
	}

	firstPage, err := importer.ListPublications(ctx, catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{library.ID},
		Page:       1,
		PageSize:   2,
	})
	if err != nil {
		t.Fatalf("first page error = %v", err)
	}
	if firstPage.Page != 1 || len(firstPage.Items) != 2 || !firstPage.HasMore || firstPage.NextCursor == "" {
		t.Fatalf("first page = %+v", firstPage)
	}

	secondPage, err := importer.ListPublications(ctx, catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{library.ID},
		Page:       2,
		PageSize:   2,
	})
	if err != nil {
		t.Fatalf("second page error = %v", err)
	}
	if secondPage.Page != 2 || len(secondPage.Items) != 2 || secondPage.HasMore || secondPage.NextCursor != "" {
		t.Fatalf("second page = %+v", secondPage)
	}
	if firstPage.Items[0].ID == secondPage.Items[0].ID || firstPage.Items[1].ID == secondPage.Items[1].ID {
		t.Error("page mode returned overlapping items")
	}

	cursorPage, err := importer.ListPublications(ctx, catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{library.ID},
		PageSize:   3,
		Cursor:     firstPage.NextCursor,
	})
	if err != nil {
		t.Fatalf("cursor page error = %v", err)
	}
	if cursorPage.Page != 0 || len(cursorPage.Items) != 2 || cursorPage.HasMore || cursorPage.NextCursor != "" {
		t.Fatalf("cursor page = %+v", cursorPage)
	}
	if cursorPage.Items[0].ID == firstPage.Items[0].ID || cursorPage.Items[1].ID == firstPage.Items[1].ID {
		t.Error("cursor mode returned overlapping items")
	}

	_, err = importer.ListPublications(ctx, catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{library.ID},
		PageSize:   3,
		Sort:       catalog.PublicationSortTitle,
		Cursor:     firstPage.NextCursor,
	})
	var validationErr catalog.ValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("cursor with changed sort error = %v, want validation error", err)
	}

	secondLibraryID := uuid.Must(uuid.NewV7())
	secondLibrary := catalog.Library{
		ID:         secondLibraryID,
		Name:       "Second library",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   filepath.Join(tempDir, "second-library"),
		Enabled:    true,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := libraryStore.Create(ctx, secondLibrary); err != nil {
		t.Fatalf("Create(second library) error = %v", err)
	}
	writeFile(t, filepath.Join(secondLibrary.RootPath, "E.fb2"), "five")
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: secondLibrary.ID}); err != nil {
		t.Fatalf("second library ImportLibrary() error = %v", err)
	}

	allLibrariesPage, err := importer.ListPublications(ctx, catalog.PublicationQuery{PageSize: 10})
	if err != nil {
		t.Fatalf("all libraries ListPublications() error = %v", err)
	}
	if len(allLibrariesPage.Items) != 5 {
		t.Errorf("all libraries publications = %d, want 5", len(allLibrariesPage.Items))
	}
	libraryIDs := make(map[uuid.UUID]struct{}, len(allLibrariesPage.Items))
	for _, publication := range allLibrariesPage.Items {
		libraryIDs[publication.LibraryID] = struct{}{}
	}
	if _, ok := libraryIDs[library.ID]; !ok {
		t.Error("global list does not contain first library")
	}
	if _, ok := libraryIDs[secondLibrary.ID]; !ok {
		t.Error("global list does not contain second library")
	}
}

func TestFolderImportMarksMissingRootAsFailed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	database, err := sqlite.Open(filepath.Join(t.TempDir(), "catalog.sqlite"), 1)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer database.Close()
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	library := catalog.Library{
		ID:         libraryID,
		Name:       "Missing",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   filepath.Join(t.TempDir(), "does-not-exist"),
		Enabled:    true,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}

	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
	_, err = importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID})
	if err == nil {
		t.Fatal("ImportLibrary() error = nil, want scan error")
	}

	var status string
	var generationError string
	queryErr := publicationStore.db.Reader().QueryRowContext(ctx, `
		SELECT status, error
		FROM import_generations
		WHERE library_id = ?
		ORDER BY revision DESC
		LIMIT 1
	`, encodeUUID(library.ID)).Scan(&status, &generationError)
	if queryErr != nil {
		t.Fatalf("query failed generation: %v", queryErr)
	}
	if status != string(catalog.GenerationStatusFailed) {
		t.Errorf("failed generation status = %q", status)
	}
	if generationError == "" {
		t.Error("failed generation error is empty")
	}

	updatedLibrary, err := libraryStore.Get(ctx, library.ID)
	if err != nil {
		t.Fatalf("Get(library) error = %v", err)
	}
	if updatedLibrary.ActiveGenerationID != nil {
		t.Errorf("active generation after failed import = %v, want nil", updatedLibrary.ActiveGenerationID)
	}
}

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
}

func publicationsByKey(publications []catalog.Publication) map[string]catalog.Publication {
	result := make(map[string]catalog.Publication, len(publications))
	for _, publication := range publications {
		result[publication.SourceItemKey] = publication
	}
	return result
}

func listAllPublications(
	t *testing.T,
	importer *importing.Service,
	libraryID uuid.UUID,
) []catalog.Publication {
	t.Helper()
	page, err := importer.ListPublications(context.Background(), catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{libraryID},
		PageSize:   catalog.MaxPublicationLimit,
	})
	if err != nil {
		t.Fatalf("ListPublications() error = %v", err)
	}
	return page.Items
}
