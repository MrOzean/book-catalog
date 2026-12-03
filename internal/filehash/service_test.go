package filehash

import (
	"archive/zip"
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cespare/xxhash/v2"
	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// fakeFileRepository — в памяти: строки файлов с size/mtime-гардой записи,
// повторяющей семантику SQLite-стора.
type fakeFileRepository struct {
	libraryID    uuid.UUID
	plain        []catalog.MediaFile
	archived     map[string][]catalog.MediaFile
	hashes       map[uuid.UUID]string
	rejectWrites bool
}

func (repository *fakeFileRepository) ListArchivesMissingHash(context.Context, uuid.UUID) ([]string, error) {
	paths := make([]string, 0, len(repository.archived))
	for archivePath, files := range repository.archived {
		if len(files) > 0 {
			paths = append(paths, archivePath)
		}
	}
	return paths, nil
}

func (repository *fakeFileRepository) ListMediaFilesMissingHashInArchive(
	_ context.Context,
	_ uuid.UUID,
	archivePath string,
) ([]catalog.MediaFile, error) {
	return repository.archived[archivePath], nil
}

func (repository *fakeFileRepository) ListPlainMediaFilesMissingHash(
	_ context.Context,
	_ uuid.UUID,
	afterID uuid.UUID,
	limit int,
) ([]catalog.MediaFile, error) {
	result := make([]catalog.MediaFile, 0, limit)
	for _, file := range repository.plain {
		if _, done := repository.hashes[file.ID]; done {
			continue
		}
		if afterID != uuid.Nil && file.ID.String() <= afterID.String() {
			continue
		}
		result = append(result, file)
		if len(result) == limit {
			break
		}
	}
	return result, nil
}

func (repository *fakeFileRepository) SetMediaFileHash(
	_ context.Context,
	fileID uuid.UUID,
	hash string,
	_ int64,
	_ time.Time,
) (bool, error) {
	if repository.rejectWrites {
		// Симуляция гарды стора: строка изменилась импортом между чтением
		// и записью — хэш не применяется.
		return false, nil
	}
	repository.hashes[fileID] = hash
	return true, nil
}

// fakeLibraryRepository отдаёт одну библиотеку.
type fakeLibraryRepository struct {
	library catalog.Library
}

func (repository fakeLibraryRepository) Get(context.Context, uuid.UUID) (catalog.Library, error) {
	return repository.library, nil
}

// expectedHash — xxh64-строка содержимого в формате сервиса.
func expectedHash(content string) string {
	hasher := xxhash.New()
	_, _ = hasher.Write([]byte(content))
	return HashPrefix + hex.EncodeToString(hasher.Sum(nil))
}

func TestHashLibraryPlainAndArchiveFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()

	// Folder-файл.
	plainContent := "plain fb2 body"
	plainPath := filepath.Join(root, "books", "one.fb2")
	if err := os.MkdirAll(filepath.Dir(plainPath), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(plainPath, []byte(plainContent), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	plainInfo, err := os.Stat(plainPath)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}

	// Архив INPX с двумя книгами; одна запись каталога указывает на
	// отсутствующую в архиве книгу (расходится с диском).
	archivePath := filepath.Join(root, "fb2-000001.zip")
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("Create(archive) error = %v", err)
	}
	zipWriter := zip.NewWriter(archiveFile)
	for name, content := range map[string]string{
		"000001.fb2": "first archived book",
		"000002.fb2": "second archived book",
	} {
		entry, err := zipWriter.Create(name)
		if err != nil {
			t.Fatalf("zip Create(%s) error = %v", name, err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatalf("zip write(%s) error = %v", name, err)
		}
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatalf("zip Close() error = %v", err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatalf("archive Close() error = %v", err)
	}

	libraryID := uuid.Must(uuid.NewV7())
	plainFile := catalog.MediaFile{
		ID:           uuid.Must(uuid.NewV7()),
		RelativePath: "books/one.fb2",
		Size:         plainInfo.Size(),
		Mtime:        plainInfo.ModTime().UTC(),
	}
	archiveInfo, err := os.Stat(archivePath)
	if err != nil {
		t.Fatalf("Stat(archive) error = %v", err)
	}
	archivedFiles := []catalog.MediaFile{
		{ID: uuid.Must(uuid.NewV7()), InnerPath: "000001.fb2", Size: int64(len("first archived book")), Mtime: archiveInfo.ModTime().UTC()},
		{ID: uuid.Must(uuid.NewV7()), InnerPath: "000002.fb2", Size: int64(len("second archived book")), Mtime: archiveInfo.ModTime().UTC()},
		{ID: uuid.Must(uuid.NewV7()), InnerPath: "000003.fb2", Size: 10, Mtime: archiveInfo.ModTime().UTC()},
	}

	repository := &fakeFileRepository{
		libraryID: libraryID,
		plain:     []catalog.MediaFile{plainFile},
		archived:  map[string][]catalog.MediaFile{"fb2-000001.zip": archivedFiles},
		hashes:    map[uuid.UUID]string{},
	}
	service := NewService(repository, fakeLibraryRepository{library: catalog.Library{
		ID:       libraryID,
		RootPath: root,
	}}, nil)

	result, err := service.HashLibrary(ctx, libraryID)
	if err != nil {
		t.Fatalf("HashLibrary() error = %v", err)
	}
	if result.Hashed != 3 || result.Failed != 1 {
		t.Fatalf("result = %+v, want 3 hashed / 1 failed", result)
	}
	if got := repository.hashes[plainFile.ID]; got != expectedHash(plainContent) {
		t.Fatalf("plain hash = %q, want %q", got, expectedHash(plainContent))
	}
	if got := repository.hashes[archivedFiles[0].ID]; got != expectedHash("first archived book") {
		t.Fatalf("archived hash = %q, want %q", got, expectedHash("first archived book"))
	}
	if got := repository.hashes[archivedFiles[1].ID]; got != expectedHash("second archived book") {
		t.Fatalf("archived hash = %q, want %q", got, expectedHash("second archived book"))
	}
	if _, ok := repository.hashes[archivedFiles[2].ID]; ok {
		t.Fatal("missing archive entry got a hash")
	}

	// Повторный прогон — возобновляемость: обычные файлы с хэшем выпадают
	// из выборки; архивные выборки fake-репозиторий не фильтрует, поэтому
	// проверяем идемпотентность значений, а не счётчики.
	if _, err := service.HashLibrary(ctx, libraryID); err != nil {
		t.Fatalf("second HashLibrary() error = %v", err)
	}
	if got := repository.hashes[plainFile.ID]; got != expectedHash(plainContent) {
		t.Fatalf("plain hash after re-run = %q", got)
	}
}

func TestHashLibrarySkipsRejectedWrites(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "book.fb2"), []byte("stable content"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	file := catalog.MediaFile{
		ID:           uuid.Must(uuid.NewV7()),
		RelativePath: "book.fb2",
	}
	repository := &fakeFileRepository{
		plain:        []catalog.MediaFile{file},
		hashes:       map[uuid.UUID]string{},
		rejectWrites: true,
	}
	service := NewService(repository, fakeLibraryRepository{library: catalog.Library{
		ID:       uuid.Must(uuid.NewV7()),
		RootPath: root,
	}}, nil)

	result, err := service.HashLibrary(ctx, uuid.Must(uuid.NewV7()))
	if err != nil {
		t.Fatalf("HashLibrary() error = %v", err)
	}
	if result.Hashed != 0 || result.Failed != 0 {
		t.Fatalf("result = %+v, want 0/0 (write rejected by guard)", result)
	}
	if len(repository.hashes) != 0 {
		t.Fatalf("hashes = %v, want empty", repository.hashes)
	}
}
