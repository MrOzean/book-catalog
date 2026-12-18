package importing

import (
	"context"
	"path/filepath"
	"testing"
	"time"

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

	importer := NewService(libraryStore, publicationStore, OSFolderScanner{}, nil, OSINPXScanner{})
	triggered := false
	importer.SetCheckpointTrigger(func() { triggered = true })
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID}); err != nil {
		t.Fatalf("ImportLibrary() error = %v", err)
	}
	if !triggered {
		t.Error("checkpoint trigger was not called after import")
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

// TestRunRecoveryLoopCollectsStaleStaging проверяет фоновый воркер приборки:
// staging-поколение «упавшего процесса» (второй стор без реестра активных
// импортов) помечается failed по тику цикла.
func TestRunRecoveryLoopCollectsStaleStaging(t *testing.T) {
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
	library := catalog.Library{
		ID:         uuid.Must(uuid.NewV7()),
		Name:       "Recovery",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   filepath.Join(tempDir, "library"),
		Enabled:    true,
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}

	// «Упавший процесс»: сессия второго стора остаётся staging навсегда.
	crashedStore := catalogstore.NewPublicationStore(database)
	crashedSession, err := crashedStore.BeginImport(ctx, library.ID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	orphanID := crashedSession.Generation().ID

	importer := NewService(libraryStore, publicationStore, OSFolderScanner{}, nil, OSINPXScanner{})
	loopCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go importer.RunRecoveryLoop(loopCtx, 10*time.Millisecond)

	deadline := time.Now().Add(5 * time.Second)
	for {
		var status string
		if err := database.Reader().QueryRowContext(ctx, `
			SELECT status FROM import_generations WHERE id = ?
		`, orphanID[:]).Scan(&status); err != nil {
			t.Fatalf("query generation status: %v", err)
		}
		if status == string(catalog.GenerationStatusFailed) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("orphan generation status = %q, want failed before deadline", status)
		}
		time.Sleep(10 * time.Millisecond)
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

	importer := NewService(libraryStore, publicationStore, OSFolderScanner{}, nil, OSINPXScanner{})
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
