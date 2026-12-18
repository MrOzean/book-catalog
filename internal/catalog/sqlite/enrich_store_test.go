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

// setupEnrichStore готовит базу с библиотекой из двух файлов
// (fb2 + epub), импортированных folder-сканером.
func setupEnrichStore(t *testing.T) (*PublicationStore, catalog.Library) {
	t.Helper()

	ctx := context.Background()
	tempDir := t.TempDir()
	database, err := sqlite.Open(filepath.Join(tempDir, "catalog.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	now := time.Now().UTC()
	library := catalog.Library{
		ID:         uuid.Must(uuid.NewV7()),
		Name:       "Enrich",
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

	writeFile(t, filepath.Join(library.RootPath, "book.fb2"), `<?xml version="1.0"?>
<FictionBook xmlns="http://gribuser.ru/xml/fictionbook/2.0">
  <description><title-info><book-title>Книга</book-title></title-info></description>
  <body/>
</FictionBook>`)
	writeFile(t, filepath.Join(library.RootPath, "note.txt"), "текст")

	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID}); err != nil {
		t.Fatalf("ImportLibrary() error = %v", err)
	}
	return publicationStore, library
}

func TestEnrichSelectionsAndBatchWrites(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, library := setupEnrichStore(t)

	// После folder-импорта хэши не вычислены, метаданные fb2 разобраны
	// (annotation_checked = 1), у txt аннотации нет по определению.
	total, err := store.CountEnrichFiles(ctx, library.ID)
	if err != nil {
		t.Fatalf("CountEnrichFiles() error = %v", err)
	}
	if total != 2 {
		t.Fatalf("CountEnrichFiles() = %d, want 2 (обоим нужен хэш)", total)
	}

	files, err := store.ListPlainEnrichFiles(ctx, library.ID, uuid.Nil, 10)
	if err != nil {
		t.Fatalf("ListPlainEnrichFiles() error = %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("ListPlainEnrichFiles() = %d files, want 2", len(files))
	}
	byPath := make(map[string]catalog.EnrichFile, len(files))
	for _, file := range files {
		byPath[file.RelativePath] = file
	}
	if !byPath["book.fb2"].NeedHash || byPath["book.fb2"].NeedAnnotation {
		t.Errorf("book.fb2 = %+v, want NeedHash без NeedAnnotation", byPath["book.fb2"])
	}
	if !byPath["note.txt"].NeedHash || byPath["note.txt"].NeedAnnotation {
		t.Errorf("note.txt = %+v, want NeedHash без NeedAnnotation", byPath["note.txt"])
	}

	// Батч-хэши: одна запись валидна, у второй протухший mtime (гонка
	// с импортом) — применяется только первая.
	applied, err := store.SetMediaFileHashes(ctx, []catalog.MediaFileHashUpdate{
		{FileID: byPath["book.fb2"].ID, Hash: "xxh64:aa", ExpectedSize: byPath["book.fb2"].Size, ExpectedMtime: byPath["book.fb2"].Mtime},
		{FileID: byPath["note.txt"].ID, Hash: "xxh64:bb", ExpectedSize: byPath["note.txt"].Size, ExpectedMtime: byPath["note.txt"].Mtime.Add(time.Hour)},
	})
	if err != nil {
		t.Fatalf("SetMediaFileHashes() error = %v", err)
	}
	if applied != 1 {
		t.Fatalf("SetMediaFileHashes() applied = %d, want 1", applied)
	}

	// Помечаем публикацию fb2 непроверенной: файл снова попадает в
	// выборку — уже ради аннотации.
	if _, err := store.db.Writer().ExecContext(ctx,
		`UPDATE publications SET annotation_checked = 0 WHERE id = ?`,
		encodeUUID(byPath["book.fb2"].PublicationID)); err != nil {
		t.Fatalf("reset annotation_checked: %v", err)
	}
	files, err = store.ListPlainEnrichFiles(ctx, library.ID, uuid.Nil, 10)
	if err != nil {
		t.Fatalf("ListPlainEnrichFiles(after) error = %v", err)
	}
	if len(files) != 2 {
		// book.fb2 — ради аннотации, note.txt — хэш не записан (гард).
		t.Fatalf("ListPlainEnrichFiles(after) = %d files, want 2", len(files))
	}
	for _, file := range files {
		if file.RelativePath == "book.fb2" {
			if file.NeedHash || !file.NeedAnnotation {
				t.Errorf("book.fb2 после хэша = %+v, want только NeedAnnotation", file)
			}
		}
	}

	applied, err = store.SetPublicationAnnotations(ctx, []catalog.PublicationAnnotationUpdate{
		{
			PublicationID: byPath["book.fb2"].PublicationID,
			FileID:        byPath["book.fb2"].ID,
			Annotation:    "Текст аннотации.",
			ExpectedSize:  byPath["book.fb2"].Size,
			ExpectedMtime: byPath["book.fb2"].Mtime,
		},
	})
	if err != nil {
		t.Fatalf("SetPublicationAnnotations() error = %v", err)
	}
	if applied != 1 {
		t.Fatalf("SetPublicationAnnotations() applied = %d, want 1", applied)
	}

	// Повторная запись не применяется: запись уже проверена.
	applied, err = store.SetPublicationAnnotations(ctx, []catalog.PublicationAnnotationUpdate{
		{
			PublicationID: byPath["book.fb2"].PublicationID,
			FileID:        byPath["book.fb2"].ID,
			Annotation:    "Другая.",
			ExpectedSize:  byPath["book.fb2"].Size,
			ExpectedMtime: byPath["book.fb2"].Mtime,
		},
	})
	if err != nil {
		t.Fatalf("SetPublicationAnnotations(repeat) error = %v", err)
	}
	if applied != 0 {
		t.Fatalf("SetPublicationAnnotations(repeat) applied = %d, want 0", applied)
	}
}

func TestEnrichArchiveSelections(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, library := setupEnrichStore(t)

	// Симулируем архивный источник: файл переезжает «в архив».
	if _, err := store.db.Writer().ExecContext(ctx, `
		UPDATE media_files SET archive_path = 'fb2-0001.zip', inner_path = 'inner/book.fb2'
		WHERE relative_path = 'book.fb2'
	`); err != nil {
		t.Fatalf("move file into archive: %v", err)
	}

	archives, err := store.ListArchivesMissingEnrich(ctx, library.ID)
	if err != nil {
		t.Fatalf("ListArchivesMissingEnrich() error = %v", err)
	}
	if len(archives) != 1 || archives[0] != "fb2-0001.zip" {
		t.Fatalf("ListArchivesMissingEnrich() = %v, want [fb2-0001.zip]", archives)
	}

	files, err := store.ListEnrichFilesInArchive(ctx, library.ID, "fb2-0001.zip")
	if err != nil {
		t.Fatalf("ListEnrichFilesInArchive() error = %v", err)
	}
	if len(files) != 1 || files[0].InnerPath != "inner/book.fb2" {
		t.Fatalf("ListEnrichFilesInArchive() = %+v, want одну запись inner/book.fb2", files)
	}
	if !files[0].NeedHash {
		t.Errorf("archive file = %+v, want NeedHash", files[0])
	}

	// Файл вне архива в выборку архива не попадает.
	plain, err := store.ListPlainEnrichFiles(ctx, library.ID, uuid.Nil, 10)
	if err != nil {
		t.Fatalf("ListPlainEnrichFiles() error = %v", err)
	}
	if len(plain) != 1 || plain[0].RelativePath != "note.txt" {
		t.Fatalf("ListPlainEnrichFiles() = %+v, want [note.txt]", plain)
	}
}
