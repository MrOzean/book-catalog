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

// setupAnnotationLibrary создаёт библиотеку folder-типа с одним FB2
// с аннотацией и импортирует её.
func setupAnnotationLibrary(t *testing.T) (catalog.Library, *PublicationStore, catalog.Publication) {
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
	library := catalog.Library{
		ID:         uuid.Must(uuid.NewV7()),
		Name:       "Annotations",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   filepath.Join(tempDir, "library"),
		Enabled:    true,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}
	writeFile(t, filepath.Join(library.RootPath, "book.fb2"), `<?xml version="1.0" encoding="utf-8"?>
<FictionBook><description><title-info>
<book-title>Книга</book-title><lang>ru</lang>
<annotation><p>Аннотация из файла.</p></annotation>
</title-info></description></FictionBook>`)

	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, importing.OSINPXScanner{})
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
	return library, publicationStore, page.Items[0]
}

func TestFolderImportMarksAnnotationChecked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	library, store, publication := setupAnnotationLibrary(t)

	if publication.Annotation != "Аннотация из файла." {
		t.Fatalf("annotation = %q", publication.Annotation)
	}
	// Запись проверена импортом: защищённая запись фоновой задачи не применяется.
	stored, err := store.SetPublicationAnnotation(ctx, publication.ID, publication.File.ID, "другая", publication.File.Size, publication.File.Mtime)
	if err != nil {
		t.Fatalf("SetPublicationAnnotation() error = %v", err)
	}
	if stored {
		t.Fatal("SetPublicationAnnotation applied to a checked publication")
	}
	_ = library
}

func TestINPXReimportPreservesExtractedAnnotation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	library, store, publication := setupAnnotationLibrary(t)

	// Переимпорт записи без разбора метаданных (как INPX: annotation_checked=0)
	// не должен затирать аннотацию, извлечённую ранее.
	session, err := store.BeginImport(ctx, library.ID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	if err := session.AddPublication(ctx, catalog.Publication{
		LibraryID:     library.ID,
		SourceItemKey: publication.SourceItemKey,
		Title:         "Книга (переимпорт)",
		File: &catalog.MediaFile{
			RelativePath: publication.File.RelativePath,
			Format:       "fb2",
			Size:         publication.File.Size,
			Mtime:        publication.File.Mtime,
		},
	}); err != nil {
		t.Fatalf("AddPublication() error = %v", err)
	}
	if err := session.Commit(ctx); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}

	rows, err := store.ListPublicationsByIDs(ctx, []uuid.UUID{publication.ID})
	if err != nil {
		t.Fatalf("ListPublicationsByIDs() error = %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("publications = %+v, want one", rows)
	}
	if rows[0].Title != "Книга (переимпорт)" {
		t.Fatalf("title = %q, want reimported", rows[0].Title)
	}
	if rows[0].Annotation != "Аннотация из файла." {
		t.Fatalf("annotation after INPX-style reimport = %q, want preserved", rows[0].Annotation)
	}
}

func TestSetPublicationAnnotationOnUncheckedRow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	library, store, _ := setupAnnotationLibrary(t)

	// Новая запись без разбора метаданных (INPX): фоновая задача может
	// записать аннотацию; повторная запись уже не применяется.
	session, err := store.BeginImport(ctx, library.ID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	if err := session.AddPublication(ctx, catalog.Publication{
		LibraryID:     library.ID,
		SourceItemKey: "inpx-book",
		Title:         "Книга INPX",
		File: &catalog.MediaFile{
			RelativePath: "archive.zip",
			ArchivePath:  "archive.zip",
			InnerPath:    "000001.fb2",
			Format:       "fb2",
			Size:         100,
			Mtime:        time.Unix(1000, 0).UTC(),
		},
	}); err != nil {
		t.Fatalf("AddPublication() error = %v", err)
	}
	if err := session.Commit(ctx); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}

	// PageSize задаём явно: стор вызывается без нормализации запроса
	// (её делает сервисный слой), нулевой размер страницы обрезал бы выдачу.
	page, err := store.ListPublications(ctx, catalog.PublicationQuery{LibraryIDs: []uuid.UUID{library.ID}, PageSize: 50})
	if err != nil {
		t.Fatalf("ListPublications() error = %v", err)
	}
	var inpx catalog.Publication
	for _, item := range page.Items {
		if item.SourceItemKey == "inpx-book" {
			inpx = item
		}
	}
	if inpx.ID == uuid.Nil {
		t.Fatalf("publications = %+v, want the INPX book", page.Items)
	}
	if inpx.Annotation != "" {
		t.Fatalf("fresh INPX annotation = %q, want empty", inpx.Annotation)
	}

	files, err := store.ListMediaFilesMissingAnnotationInArchive(ctx, library.ID, "archive.zip")
	if err != nil {
		t.Fatalf("ListMediaFilesMissingAnnotationInArchive() error = %v", err)
	}
	if len(files) != 1 || files[0].PublicationID != inpx.ID {
		t.Fatalf("files missing annotation = %+v", files)
	}

	stored, err := store.SetPublicationAnnotation(ctx, inpx.ID, files[0].ID, "Из архива.", files[0].Size, files[0].Mtime)
	if err != nil {
		t.Fatalf("SetPublicationAnnotation() error = %v", err)
	}
	if !stored {
		t.Fatal("SetPublicationAnnotation not applied to unchecked publication")
	}
	// Гарда size/mtime: устаревшие ожидания не применяются.
	stale, err := store.SetPublicationAnnotation(ctx, inpx.ID, files[0].ID, "другая", files[0].Size+1, files[0].Mtime)
	if err != nil {
		t.Fatalf("SetPublicationAnnotation(stale) error = %v", err)
	}
	if stale {
		t.Fatal("SetPublicationAnnotation applied with stale size")
	}

	rows, err := store.ListPublicationsByIDs(ctx, []uuid.UUID{inpx.ID})
	if err != nil {
		t.Fatalf("ListPublicationsByIDs() error = %v", err)
	}
	if rows[0].Annotation != "Из архива." {
		t.Fatalf("annotation = %q, want extracted", rows[0].Annotation)
	}
	// Проверенная запись выпала из выборок задачи.
	files, err = store.ListMediaFilesMissingAnnotationInArchive(ctx, library.ID, "archive.zip")
	if err != nil {
		t.Fatalf("ListMediaFilesMissingAnnotationInArchive(after) error = %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("files missing annotation after extraction = %+v", files)
	}
}
