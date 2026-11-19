package importing

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	catalogstore "bookcatalog/internal/catalog/sqlite"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

// TestImportStatusesTracksProgress сквозная проверка: Service фиксирует
// прогресс импорта, счётчики доступны через ImportStatuses после завершения.
func TestImportStatusesTracksProgress(t *testing.T) {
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
	libraryID := uuid.Must(uuid.NewV7())
	library := catalog.Library{
		ID:         libraryID,
		Name:       "Progress",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   filepath.Join(tempDir, "library"),
		Enabled:    true,
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}
	writeTestFile(t, filepath.Join(library.RootPath, "a.fb2"),
		`<?xml version="1.0"?><FictionBook><description><title-info><book-title>A</book-title></title-info></description></FictionBook>`)
	writeTestFile(t, filepath.Join(library.RootPath, "b.fb2"),
		`<?xml version="1.0"?><FictionBook><description><title-info><book-title>B</book-title></title-info></description></FictionBook>`)

	importer := NewService(libraryStore, publicationStore, OSFolderScanner{}, OSINPXScanner{})
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID}); err != nil {
		t.Fatalf("ImportLibrary() error = %v", err)
	}

	statuses := importer.ImportStatuses(ctx)
	if len(statuses) != 1 {
		t.Fatalf("statuses = %d, want 1", len(statuses))
	}
	status := statuses[0]
	if status.LibraryID != library.ID {
		t.Errorf("libraryID = %s, want %s", status.LibraryID, library.ID)
	}
	if status.Status != catalog.GenerationStatusPublished {
		t.Errorf("status = %q, want published", status.Status)
	}
	if status.ImportedCount != 2 {
		t.Errorf("imported = %d, want 2", status.ImportedCount)
	}
	if status.GenerationID == uuid.Nil {
		t.Error("generationID is nil")
	}
	if status.FinishedAt == nil {
		t.Error("finishedAt is nil")
	}
	if status.FinishedAt.Before(status.StartedAt) {
		t.Error("finishedAt before startedAt")
	}
}

// TestImportStatusesRecordsFailure проверяет, что провал импорта фиксируется
// со статусом failed и текстом ошибки.
func TestImportStatusesRecordsFailure(t *testing.T) {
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
	libraryID := uuid.Must(uuid.NewV7())
	library := catalog.Library{
		ID:         libraryID,
		Name:       "Broken",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   filepath.Join(tempDir, "does-not-exist"),
		Enabled:    true,
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}

	importer := NewService(libraryStore, publicationStore, OSFolderScanner{}, OSINPXScanner{})
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID}); err == nil {
		t.Fatal("ImportLibrary() error = nil, want failure")
	}

	statuses := importer.ImportStatuses(ctx)
	if len(statuses) != 1 {
		t.Fatalf("statuses = %d, want 1", len(statuses))
	}
	status := statuses[0]
	if status.Status != catalog.GenerationStatusFailed {
		t.Errorf("status = %q, want failed", status.Status)
	}
	if status.Error == "" {
		t.Error("error message is empty")
	}
}
