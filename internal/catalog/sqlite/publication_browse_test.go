package catalogsqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

// setupBrowseLibrary создаёт библиотеку с двумя книгами folder-источника.
func setupBrowseLibrary(t *testing.T) (
	*PublicationStore,
	*importing.Service,
	catalog.Library,
) {
	t.Helper()
	ctx := context.Background()
	tempDir := t.TempDir()
	database, err := sqlite.Open(filepath.Join(tempDir, "catalog.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	now := time.Now().UTC()
	library := catalog.Library{
		ID:         uuid.Must(uuid.NewV7()),
		Name:       "Browse index",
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
	writeFile(t, filepath.Join(library.RootPath, "Alpha.fb2"), "one")
	writeFile(t, filepath.Join(library.RootPath, "Beta.fb2"), "two")

	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID}); err != nil {
		t.Fatalf("ImportLibrary() error = %v", err)
	}
	return publicationStore, importer, library
}

func TestListAvailableBrowseIDs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	publicationStore, importer, library := setupBrowseLibrary(t)
	publications := listAllPublications(t, importer, library.ID)
	if len(publications) != 2 {
		t.Fatalf("publications = %d, want 2", len(publications))
	}
	byKey := publicationsByKey(publications)
	alpha := byKey["Alpha.fb2"]
	beta := byKey["Beta.fb2"]

	// Импорт выставил материализованный флаг: обе книги в листинге,
	// порядок title asc — по sort_title.
	page, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 10,
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs() error = %v", err)
	}
	if page.HasMore || len(page.IDs) != 2 {
		t.Fatalf("page = %v hasMore=%v, want 2 ids without more", page.IDs, page.HasMore)
	}
	if page.IDs[0] != alpha.ID || page.IDs[1] != beta.ID {
		t.Errorf("ids = %v, want [%s %s]", page.IDs, alpha.ID, beta.ID)
	}
	if page.LastID != beta.ID || page.LastKey != beta.SortTitle {
		t.Errorf("last = (%q, %s), want (%q, %s)", page.LastKey, page.LastID, beta.SortTitle, beta.ID)
	}

	// Курсорная страница: после Alpha остаётся только Beta.
	cursorPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 10,
		HasCursor: true, AfterKey: alpha.SortTitle, AfterID: alpha.ID,
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs(cursor) error = %v", err)
	}
	if len(cursorPage.IDs) != 1 || cursorPage.IDs[0] != beta.ID || cursorPage.HasMore {
		t.Errorf("cursor page = %v hasMore=%v, want [%s] false", cursorPage.IDs, cursorPage.HasMore, beta.ID)
	}

	// Номерной режим: первая страница по одной записи с hasMore, вторая — по OFFSET.
	firstPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 1,
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs(page) error = %v", err)
	}
	if !firstPage.HasMore || len(firstPage.IDs) != 1 || firstPage.IDs[0] != alpha.ID {
		t.Errorf("first page = %v hasMore=%v, want [%s] true", firstPage.IDs, firstPage.HasMore, alpha.ID)
	}
	secondPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 1, Offset: 1,
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs(offset) error = %v", err)
	}
	if secondPage.HasMore || len(secondPage.IDs) != 1 || secondPage.IDs[0] != beta.ID {
		t.Errorf("second page = %v hasMore=%v, want [%s] false", secondPage.IDs, secondPage.HasMore, beta.ID)
	}

	// Сортировка desc: Beta первая.
	descPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderDescending, PageSize: 10,
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs(desc) error = %v", err)
	}
	if len(descPage.IDs) != 2 || descPage.IDs[0] != beta.ID {
		t.Errorf("desc page = %v, want Beta first", descPage.IDs)
	}

	// Сортировки createdAt и id работают по своим частичным индексам.
	for _, sortField := range []catalog.PublicationSort{catalog.PublicationSortCreatedAt, catalog.PublicationSortID} {
		sortPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
			Sort: sortField, Order: catalog.SortOrderAscending, PageSize: 10,
		})
		if err != nil {
			t.Fatalf("ListAvailableBrowseIDs(%s) error = %v", sortField, err)
		}
		if len(sortPage.IDs) != 2 {
			t.Errorf("%s page = %v, want 2 ids", sortField, sortPage.IDs)
		}
	}

	// Фильтр формата: обе книги fb2 — обе в выдаче; чужой формат — пусто.
	formatPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 10, Format: "fb2",
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs(format) error = %v", err)
	}
	if len(formatPage.IDs) != 2 {
		t.Errorf("format page = %v, want 2 ids", formatPage.IDs)
	}
	emptyPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 10, Format: "epub",
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs(other format) error = %v", err)
	}
	if len(emptyPage.IDs) != 0 || emptyPage.HasMore {
		t.Errorf("other format page = %v hasMore=%v, want empty false", emptyPage.IDs, emptyPage.HasMore)
	}

	// Скоуп библиотеки: своя — обе книги (с форматом тоже), чужая — пусто.
	libraryPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 10,
		LibraryID: library.ID,
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs(library) error = %v", err)
	}
	if len(libraryPage.IDs) != 2 || libraryPage.IDs[0] != alpha.ID {
		t.Errorf("library page = %v, want [Alpha Beta]", libraryPage.IDs)
	}
	libraryFormatPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 10,
		LibraryID: library.ID, Format: "fb2",
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs(library+format) error = %v", err)
	}
	if len(libraryFormatPage.IDs) != 2 {
		t.Errorf("library+format page = %v, want 2 ids", libraryFormatPage.IDs)
	}
	foreignPage, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
		Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 10,
		LibraryID: uuid.Must(uuid.NewV7()),
	})
	if err != nil {
		t.Fatalf("ListAvailableBrowseIDs(foreign library) error = %v", err)
	}
	if len(foreignPage.IDs) != 0 || foreignPage.HasMore {
		t.Errorf("foreign library page = %v hasMore=%v, want empty false", foreignPage.IDs, foreignPage.HasMore)
	}
}

// TestUpdateAvailabilityByArchivesRecomputesFlag проверяет, что пересчёт
// availability архивов синхронно обновляет материализованный available_format
// — иначе дефолтный browse-листинг расходился бы с фильтром
// availability=available.
func TestUpdateAvailabilityByArchivesRecomputesFlag(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	publicationStore, importer, library := setupBrowseLibrary(t)
	book := publicationsByKey(listAllPublications(t, importer, library.ID))["Alpha.fb2"]

	// Эмулируем INPX-запись с отсутствующим архивом: файл архивный и
	// недоступный, available_format сброшен (как после импорта с
	// availability=missing).
	if _, err := publicationStore.db.Writer().ExecContext(ctx, `
		UPDATE media_files SET availability = 'missing', container_kind = 'zip', archive_path = 'books/a.zip'
		WHERE publication_id = ?
	`, encodeUUID(book.ID)); err != nil {
		t.Fatalf("mark archive file missing error = %v", err)
	}
	if _, err := publicationStore.db.Writer().ExecContext(ctx,
		"UPDATE publications SET available_format = '' WHERE id = ?",
		encodeUUID(book.ID),
	); err != nil {
		t.Fatalf("clear available format error = %v", err)
	}

	browseIDs := func(format string) []uuid.UUID {
		t.Helper()
		page, err := publicationStore.ListAvailableBrowseIDs(ctx, catalog.AvailableBrowseQuery{
			Sort: catalog.PublicationSortTitle, Order: catalog.SortOrderAscending, PageSize: 10, Format: format,
		})
		if err != nil {
			t.Fatalf("ListAvailableBrowseIDs() error = %v", err)
		}
		return page.IDs
	}
	if ids := browseIDs(""); len(ids) != 1 {
		t.Fatalf("browse ids = %v, want 1 (Beta)", ids)
	}

	// Архив появился на диске: refresh переводит файл в available и
	// пересчитывает available_format.
	result, err := publicationStore.UpdateAvailabilityByArchives(ctx, library.ID, []string{"books/a.zip"})
	if err != nil {
		t.Fatalf("UpdateAvailabilityByArchives(present) error = %v", err)
	}
	if result.SetAvailable != 1 {
		t.Errorf("SetAvailable = %d, want 1", result.SetAvailable)
	}
	if ids := browseIDs(""); len(ids) != 2 {
		t.Errorf("browse ids = %v, want 2 после появления архива", ids)
	}
	if ids := browseIDs("fb2"); len(ids) != 2 {
		t.Errorf("fb2 ids = %v, want 2 после появления архива", ids)
	}

	// Архив исчез: refresh переводит файл в missing, available_format
	// сбрасывается.
	result, err = publicationStore.UpdateAvailabilityByArchives(ctx, library.ID, nil)
	if err != nil {
		t.Fatalf("UpdateAvailabilityByArchives(absent) error = %v", err)
	}
	if result.SetMissing != 1 {
		t.Errorf("SetMissing = %d, want 1", result.SetMissing)
	}
	if ids := browseIDs(""); len(ids) != 1 {
		t.Errorf("browse ids = %v, want 1 после исчезновения архива", ids)
	}
	if ids := browseIDs("fb2"); len(ids) != 1 {
		t.Errorf("fb2 ids = %v, want 1 после исчезновения архива", ids)
	}
}
