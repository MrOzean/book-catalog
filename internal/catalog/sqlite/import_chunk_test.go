package catalogsqlite

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

// setupChunkTest создаёт базу, библиотеку и два опубликованных импортом
// файла (a.fb2, b.fb2), возвращает стор и библиотеку.
func setupChunkTest(t *testing.T, chunkSize int) (
	*sqlite.DB,
	*PublicationStore,
	*importing.Service,
	catalog.Library,
) {
	t.Helper()

	ctx := context.Background()
	tempDir := t.TempDir()
	database, err := sqlite.Open(tempDir+"/catalog.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	publicationStore.SetImportChunkSize(chunkSize)
	library := catalog.Library{
		ID:         uuid.Must(uuid.NewV7()),
		Name:       "Chunks",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   tempDir + "/library",
		Enabled:    true,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}

	writeFile(t, library.RootPath+"/a.fb2", "a")
	writeFile(t, library.RootPath+"/b.fb2", "b")
	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID}); err != nil {
		t.Fatalf("initial ImportLibrary() error = %v", err)
	}
	return database, publicationStore, importer, library
}

// importPublicationFixture — минимальная публикация для прямой записи
// через сессию (без сканера).
func importPublicationFixture(libraryID uuid.UUID, key string, title string) catalog.Publication {
	return catalog.Publication{
		LibraryID:     libraryID,
		SourceItemKey: key,
		Title:         title,
		File: &catalog.MediaFile{
			Format: "fb2",
			Size:   1,
			Mtime:  time.Now().UTC(),
		},
	}
}

// publicationGenerations возвращает соответствие «ключ публикации →
// generation_id» по всем неудалённым записям библиотеки.
func publicationGenerations(t *testing.T, database *sqlite.DB, libraryID uuid.UUID) map[string]uuid.UUID {
	t.Helper()
	rows, err := database.Reader().QueryContext(context.Background(), `
		SELECT source_item_key, generation_id
		FROM publications
		WHERE library_id = ? AND deleted = 0
	`, encodeUUID(libraryID))
	if err != nil {
		t.Fatalf("query publication generations: %v", err)
	}
	defer rows.Close()
	result := make(map[string]uuid.UUID)
	for rows.Next() {
		var key string
		var generationBytes []byte
		if err := rows.Scan(&key, &generationBytes); err != nil {
			t.Fatalf("scan publication generation: %v", err)
		}
		generationID, err := decodeUUID(generationBytes)
		if err != nil {
			t.Fatalf("decode generation ID: %v", err)
		}
		result[key] = generationID
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate publication generations: %v", err)
	}
	return result
}

// TestChunkedImportKeepsCatalogVisibleMidImport проверяет главное свойство
// чанкованного импорта: между коммитами чанков каталог не исчезает —
// старые книги видимы до самого финального Commit, новые появляются
// по мере записи (live-видимость), «пропавшие» книги помечаются удалёнными
// только финальным коммитом.
func TestChunkedImportKeepsCatalogVisibleMidImport(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, publicationStore, importer, library := setupChunkTest(t, 1)

	session, err := publicationStore.BeginImport(ctx, library.ID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	// Чанк размером 1: каждая запись коммитится сразу.
	if err := session.AddPublication(ctx, importPublicationFixture(library.ID, "a.fb2", "A updated")); err != nil {
		t.Fatalf("AddPublication(a) error = %v", err)
	}
	if err := session.AddPublication(ctx, importPublicationFixture(library.ID, "c.fb2", "C new")); err != nil {
		t.Fatalf("AddPublication(c) error = %v", err)
	}

	// Импорт ещё не закоммичен, но читатели видят полный каталог:
	// обновлённую a, нетронутую b и появившуюся c.
	midImport := publicationsByKey(listAllPublications(t, importer, library.ID))
	if len(midImport) != 3 {
		t.Fatalf("mid-import publications = %d, want 3 (%v)", len(midImport), midImport)
	}
	if midImport["a.fb2"].Title != "A updated" {
		t.Errorf("mid-import a title = %q, want %q", midImport["a.fb2"].Title, "A updated")
	}
	if _, ok := midImport["b.fb2"]; !ok {
		t.Error("mid-import catalog lost untouched publication b.fb2")
	}

	if err := session.Commit(ctx); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}

	// После финального коммита «пропавшая из источника» b помечена удалённой.
	published := publicationsByKey(listAllPublications(t, importer, library.ID))
	if len(published) != 2 {
		t.Fatalf("published publications = %d, want 2 (%v)", len(published), published)
	}
	if _, ok := published["b.fb2"]; ok {
		t.Error("published catalog still contains b.fb2, want it marked deleted")
	}
}

// TestImportRollbackRepointsCommittedChunks проверяет откат после
// закоммиченных чанков: upsert переносит существующую строку в
// failed-поколение, и Rollback обязан перепривязать её обратно к активному
// поколению — книга остаётся в каталоге.
func TestImportRollbackRepointsCommittedChunks(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	database, publicationStore, importer, library := setupChunkTest(t, 1)

	updatedLibrary, err := NewLibraryStore(database).Get(ctx, library.ID)
	if err != nil {
		t.Fatalf("Get(library) error = %v", err)
	}
	activeGeneration := *updatedLibrary.ActiveGenerationID

	session, err := publicationStore.BeginImport(ctx, library.ID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	if err := session.AddPublication(ctx, importPublicationFixture(library.ID, "a.fb2", "A updated")); err != nil {
		t.Fatalf("AddPublication() error = %v", err)
	}
	failedGeneration := session.Generation()
	if err := session.Rollback(ctx); err != nil {
		t.Fatalf("Rollback() error = %v", err)
	}
	if err := publicationStore.FailImport(ctx, failedGeneration, "scan failed"); err != nil {
		t.Fatalf("FailImport() error = %v", err)
	}

	// Каталог цел: обе книги видимы, переписанная a перепривязана обратно
	// к активному поколению (её новые метаданные при этом сохраняются —
	// это та же книга).
	remaining := publicationsByKey(listAllPublications(t, importer, library.ID))
	if len(remaining) != 2 {
		t.Fatalf("publications after rollback = %d, want 2 (%v)", len(remaining), remaining)
	}
	generations := publicationGenerations(t, database, library.ID)
	if generations["a.fb2"] != activeGeneration {
		t.Errorf("a.fb2 generation = %s, want active %s", generations["a.fb2"], activeGeneration)
	}

	// Строка поколения существует и помечена failed (FailImport — upsert,
	// строка была создана ещё BeginImport'ом).
	var status string
	if err := database.Reader().QueryRowContext(ctx, `
		SELECT status FROM import_generations WHERE id = ?
	`, encodeUUID(failedGeneration.ID)).Scan(&status); err != nil {
		t.Fatalf("query generation status: %v", err)
	}
	if status != string(catalog.GenerationStatusFailed) {
		t.Errorf("generation status = %q, want failed", status)
	}
}

// TestRecoverInterruptedImports проверяет фоновую приборку: staging-
// поколение, оставшееся от «упавшего процесса» (второй стор без реестра
// активных импортов), помечается failed, его строки перепривязываются
// к активному поколению. Живой импорт этого процесса recovery пропускает.
func TestRecoverInterruptedImports(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	database, publicationStore, importer, library := setupChunkTest(t, 1)

	updatedLibrary, err := NewLibraryStore(database).Get(ctx, library.ID)
	if err != nil {
		t.Fatalf("Get(library) error = %v", err)
	}
	activeGeneration := *updatedLibrary.ActiveGenerationID

	// «Упавший процесс»: отдельный стор поверх той же базы — его реестр
	// активных импортов пуст, поэтому recovery основного стора считает
	// это поколение осиротевшим.
	crashedStore := NewPublicationStore(database)
	crashedStore.SetImportChunkSize(1)
	crashedSession, err := crashedStore.BeginImport(ctx, library.ID)
	if err != nil {
		t.Fatalf("crashed BeginImport() error = %v", err)
	}
	if err := crashedSession.AddPublication(ctx, importPublicationFixture(library.ID, "a.fb2", "A updated")); err != nil {
		t.Fatalf("crashed AddPublication() error = %v", err)
	}
	orphanGeneration := crashedSession.Generation()
	// Процесс «упал»: Commit/Rollback не вызываются.

	// Живой импорт текущего процесса: recovery обязан его пропустить.
	liveSession, err := publicationStore.BeginImport(ctx, library.ID)
	if err != nil {
		t.Fatalf("live BeginImport() error = %v", err)
	}
	liveGeneration := liveSession.Generation()

	recovered, err := publicationStore.RecoverInterruptedImports(ctx)
	if err != nil {
		t.Fatalf("RecoverInterruptedImports() error = %v", err)
	}
	if recovered != 1 {
		t.Fatalf("recovered = %d, want 1", recovered)
	}

	statuses := make(map[uuid.UUID]string)
	rows, err := database.Reader().QueryContext(ctx, `
		SELECT id, status FROM import_generations WHERE library_id = ?
	`, encodeUUID(library.ID))
	if err != nil {
		t.Fatalf("query generations: %v", err)
	}
	for rows.Next() {
		var idBytes []byte
		var status string
		if err := rows.Scan(&idBytes, &status); err != nil {
			t.Fatalf("scan generation: %v", err)
		}
		id, err := decodeUUID(idBytes)
		if err != nil {
			t.Fatalf("decode generation ID: %v", err)
		}
		statuses[id] = status
	}
	rows.Close()

	if statuses[orphanGeneration.ID] != string(catalog.GenerationStatusFailed) {
		t.Errorf("orphan generation status = %q, want failed", statuses[orphanGeneration.ID])
	}
	if statuses[liveGeneration.ID] != string(catalog.GenerationStatusStaging) {
		t.Errorf("live generation status = %q, want staging (skipped by recovery)", statuses[liveGeneration.ID])
	}

	// Строка «упавшего» импорта перепривязана к активному поколению,
	// каталог цел.
	generations := publicationGenerations(t, database, library.ID)
	if generations["a.fb2"] != activeGeneration {
		t.Errorf("a.fb2 generation = %s, want active %s", generations["a.fb2"], activeGeneration)
	}
	if got := len(listAllPublications(t, importer, library.ID)); got != 2 {
		t.Errorf("publications after recovery = %d, want 2", got)
	}

	if err := liveSession.Rollback(ctx); err != nil {
		t.Fatalf("live Rollback() error = %v", err)
	}
}
