package catalogsqlite

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

// setupHashTest создаёт базу с библиотекой и одну сессию импорта с двумя
// файлами: обычным (folder) и архивным (INPX-локатор).
func setupHashTest(t *testing.T) (*sqlite.DB, *PublicationStore, catalog.Library, catalog.MediaFile, catalog.MediaFile) {
	t.Helper()
	ctx := context.Background()
	database, err := sqlite.Open(t.TempDir()+"/catalog.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	library := catalog.Library{
		ID:         uuid.Must(uuid.NewV7()),
		Name:       "Hash",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   t.TempDir(),
		Enabled:    true,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}

	mtime := time.Now().UTC().Truncate(time.Second)
	session, err := publicationStore.BeginImport(ctx, library.ID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	plainPublication := catalog.Publication{
		LibraryID:     library.ID,
		SourceItemKey: "plain.fb2",
		Title:         "Plain",
		File: &catalog.MediaFile{
			RelativePath: "plain.fb2",
			Format:       "fb2",
			Size:         10,
			Mtime:        mtime,
		},
	}
	archivePublication := catalog.Publication{
		LibraryID:     library.ID,
		SourceItemKey: "inpx:libid=1:ext=fb2",
		Title:         "Archived",
		File: &catalog.MediaFile{
			RelativePath:  "fb2-0001.zip/000001.fb2",
			ArchivePath:   "fb2-0001.zip",
			InnerPath:     "000001.fb2",
			ContainerKind: "zip",
			Format:        "fb2",
			Size:          20,
			Mtime:         mtime,
		},
	}
	if err := session.AddPublication(ctx, plainPublication); err != nil {
		t.Fatalf("AddPublication(plain) error = %v", err)
	}
	if err := session.AddPublication(ctx, archivePublication); err != nil {
		t.Fatalf("AddPublication(archive) error = %v", err)
	}
	if err := session.Commit(ctx); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}

	plainFiles, err := publicationStore.ListPlainMediaFilesMissingHash(ctx, library.ID, uuid.Nil, 10)
	if err != nil {
		t.Fatalf("ListPlainMediaFilesMissingHash() error = %v", err)
	}
	if len(plainFiles) != 1 {
		t.Fatalf("plain files = %d, want 1", len(plainFiles))
	}
	archiveFiles, err := publicationStore.ListMediaFilesMissingHashInArchive(ctx, library.ID, "fb2-0001.zip")
	if err != nil {
		t.Fatalf("ListMediaFilesMissingHashInArchive() error = %v", err)
	}
	if len(archiveFiles) != 1 {
		t.Fatalf("archive files = %d, want 1", len(archiveFiles))
	}
	return database, publicationStore, library, plainFiles[0], archiveFiles[0]
}

func TestMediaFileHashLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, publicationStore, library, plainFile, archiveFile := setupHashTest(t)

	// Архивный файл виден в списке архивов без хэша.
	archives, err := publicationStore.ListArchivesMissingHash(ctx, library.ID)
	if err != nil {
		t.Fatalf("ListArchivesMissingHash() error = %v", err)
	}
	if len(archives) != 1 || archives[0] != "fb2-0001.zip" {
		t.Fatalf("archives = %v, want [fb2-0001.zip]", archives)
	}

	// Гарда: неверный mtime отклоняет запись.
	stored, err := publicationStore.SetMediaFileHash(ctx, plainFile.ID, "xxh64:aa", plainFile.Size, plainFile.Mtime.Add(time.Hour))
	if err != nil {
		t.Fatalf("SetMediaFileHash(wrong mtime) error = %v", err)
	}
	if stored {
		t.Fatal("SetMediaFileHash(wrong mtime) = true, want false")
	}

	// Корректная запись применяется и видна через GetMediaFile.
	stored, err = publicationStore.SetMediaFileHash(ctx, plainFile.ID, "xxh64:aa", plainFile.Size, plainFile.Mtime)
	if err != nil {
		t.Fatalf("SetMediaFileHash() error = %v", err)
	}
	if !stored {
		t.Fatal("SetMediaFileHash() = false, want true")
	}
	file, _, err := publicationStore.GetMediaFile(ctx, plainFile.ID)
	if err != nil {
		t.Fatalf("GetMediaFile() error = %v", err)
	}
	if file.Hash != "xxh64:aa" {
		t.Fatalf("file hash = %q, want xxh64:aa", file.Hash)
	}

	// Файл с хэшем выпадает из выборок задачи.
	plainFiles, err := publicationStore.ListPlainMediaFilesMissingHash(ctx, library.ID, uuid.Nil, 10)
	if err != nil {
		t.Fatalf("ListPlainMediaFilesMissingHash() error = %v", err)
	}
	if len(plainFiles) != 0 {
		t.Fatalf("plain files after hash = %d, want 0", len(plainFiles))
	}

	// Повторный импорт с теми же size/mtime сохраняет хэш (upsert не затирает
	// пустым от сканера), архивный файл при этом остаётся без хэша.
	reimportHashTest(t, publicationStore, library, plainFile, "plain.fb2", 10, plainFile.Mtime, "xxh64:aa")

	// Изменение файла (новый mtime) сбрасывает хэш — задача пересчитает.
	reimportHashTest(t, publicationStore, library, plainFile, "plain.fb2", 10, plainFile.Mtime.Add(time.Minute), "")

	// Архивная запись не тронута всеми пересчётами.
	archiveFiles, err := publicationStore.ListMediaFilesMissingHashInArchive(ctx, library.ID, "fb2-0001.zip")
	if err != nil {
		t.Fatalf("ListMediaFilesMissingHashInArchive() error = %v", err)
	}
	if len(archiveFiles) != 1 || archiveFiles[0].ID != archiveFile.ID {
		t.Fatalf("archive files = %+v, want the original one", archiveFiles)
	}
}

// reimportHashTest выполняет повторный импорт публикации plain.fb2 с новыми
// size/mtime (хэш от сканера пуст) и проверяет итоговый хэш строки.
func reimportHashTest(
	t *testing.T,
	store *PublicationStore,
	library catalog.Library,
	file catalog.MediaFile,
	relativePath string,
	size int64,
	mtime time.Time,
	wantHash string,
) {
	t.Helper()
	ctx := context.Background()
	session, err := store.BeginImport(ctx, library.ID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	if err := session.AddPublication(ctx, catalog.Publication{
		LibraryID:     library.ID,
		SourceItemKey: "plain.fb2",
		Title:         "Plain",
		File: &catalog.MediaFile{
			RelativePath: relativePath,
			Format:       "fb2",
			Size:         size,
			Mtime:        mtime,
		},
	}); err != nil {
		t.Fatalf("AddPublication() error = %v", err)
	}
	if err := session.AddPublication(ctx, catalog.Publication{
		LibraryID:     library.ID,
		SourceItemKey: "inpx:libid=1:ext=fb2",
		Title:         "Archived",
		File: &catalog.MediaFile{
			RelativePath:  "fb2-0001.zip/000001.fb2",
			ArchivePath:   "fb2-0001.zip",
			InnerPath:     "000001.fb2",
			ContainerKind: "zip",
			Format:        "fb2",
			Size:          20,
			Mtime:         file.Mtime,
		},
	}); err != nil {
		t.Fatalf("AddPublication(archive) error = %v", err)
	}
	if err := session.Commit(ctx); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}

	stored, _, err := store.GetMediaFile(ctx, file.ID)
	if err != nil {
		t.Fatalf("GetMediaFile() error = %v", err)
	}
	if stored.Hash != wantHash {
		t.Fatalf("hash after reimport = %q, want %q", stored.Hash, wantHash)
	}
}
