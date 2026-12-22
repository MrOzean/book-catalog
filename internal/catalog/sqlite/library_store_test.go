package catalogsqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

func TestLibraryStorePersistsAndListsLibraries(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	databasePath := filepath.Join(t.TempDir(), "catalog.sqlite")
	database, err := sqlite.Open(databasePath, 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	store := NewLibraryStore(database)
	libraryID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid.NewV7() error = %v", err)
	}
	now := time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)
	library := catalog.Library{
		ID:          libraryID,
		Name:        "Flibusta",
		Kind:        catalog.LibraryKindBooks,
		SourceType:  catalog.SourceTypeINPX,
		RootPath:    `\\library\flibusta`,
		CatalogPath: `\\library\flibusta\flibusta.inpx`,
		Enabled:     true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := store.Create(ctx, library); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	got, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("List() returned %d libraries, want 1", len(got))
	}
	if got[0].ID != libraryID {
		t.Errorf("ID = %s, want %s", got[0].ID, libraryID)
	}
	if got[0].Name != library.Name || got[0].SourceType != library.SourceType {
		t.Errorf("loaded library = %+v, want %+v", got[0], library)
	}
	if !got[0].Enabled {
		t.Error("Enabled = false, want true")
	}
	if !got[0].CreatedAt.Equal(now) {
		t.Errorf("CreatedAt = %v, want %v", got[0].CreatedAt, now)
	}

	if err := database.Close(); err != nil {
		t.Fatalf("database.Close() error = %v", err)
	}

	reopened, err := sqlite.Open(databasePath, 2)
	if err != nil {
		t.Fatalf("reopen SQLite: %v", err)
	}
	defer reopened.Close()

	persisted, err := NewLibraryStore(reopened).List(ctx)
	if err != nil {
		t.Fatalf("List() after reopen error = %v", err)
	}
	if len(persisted) != 1 || persisted[0].ID != libraryID {
		t.Fatalf("persisted libraries = %+v, want one library %s", persisted, libraryID)
	}
}

func TestLibraryStoreListsLibrariesByKind(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	database, err := sqlite.Open(filepath.Join(t.TempDir(), "catalog.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer database.Close()
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	store := NewLibraryStore(database)
	booksID, _ := uuid.NewV7()
	comicsID, _ := uuid.NewV7()
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	libraries := []catalog.Library{
		{ID: comicsID, Name: "Comics", Kind: catalog.LibraryKindComics, SourceType: catalog.SourceTypeFolder, RootPath: "library/comics", CreatedAt: now, UpdatedAt: now},
		{ID: booksID, Name: "Flibusta", Kind: catalog.LibraryKindBooks, SourceType: catalog.SourceTypeFolder, RootPath: "library/books", CreatedAt: now, UpdatedAt: now},
	}
	for _, library := range libraries {
		if err := store.Create(ctx, library); err != nil {
			t.Fatalf("Create() error = %v", err)
		}
	}

	books, err := store.ListByKind(ctx, catalog.LibraryKindBooks)
	if err != nil {
		t.Fatalf("ListByKind(books) error = %v", err)
	}
	if len(books) != 1 || books[0].ID != booksID {
		t.Fatalf("ListByKind(books) = %+v, want only books library %s", books, booksID)
	}

	comics, err := store.ListByKind(ctx, catalog.LibraryKindComics)
	if err != nil {
		t.Fatalf("ListByKind(comics) error = %v", err)
	}
	if len(comics) != 1 || comics[0].ID != comicsID {
		t.Fatalf("ListByKind(comics) = %+v, want only comics library %s", comics, comicsID)
	}
}
