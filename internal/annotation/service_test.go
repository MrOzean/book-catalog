package annotation

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

const testFB2WithAnnotation = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook><description><title-info>
<book-title>Книга</book-title><lang>ru</lang>
<annotation><p>Аннотация из архива.</p></annotation>
</title-info></description></FictionBook>`

const testFB2WithoutAnnotation = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook><description><title-info>
<book-title>Книга без аннотации</book-title><lang>ru</lang>
</title-info></description></FictionBook>`

// fakePublicationRepository — в памяти: выборки файлов без аннотации и
// запись с гардой «только один раз», повторяющей семантику SQLite-стора.
type fakePublicationRepository struct {
	plain        []catalog.MediaFile
	archived     map[string][]catalog.MediaFile
	annotations  map[uuid.UUID]string
	rejectWrites bool
}

func (repository *fakePublicationRepository) ListArchivesMissingAnnotation(context.Context, uuid.UUID) ([]string, error) {
	paths := make([]string, 0, len(repository.archived))
	for archivePath, files := range repository.archived {
		if len(files) > 0 {
			paths = append(paths, archivePath)
		}
	}
	return paths, nil
}

func (repository *fakePublicationRepository) ListMediaFilesMissingAnnotationInArchive(
	_ context.Context,
	_ uuid.UUID,
	archivePath string,
) ([]catalog.MediaFile, error) {
	return repository.archived[archivePath], nil
}

func (repository *fakePublicationRepository) ListPlainMediaFilesMissingAnnotation(
	_ context.Context,
	_ uuid.UUID,
	afterID uuid.UUID,
	limit int,
) ([]catalog.MediaFile, error) {
	result := make([]catalog.MediaFile, 0, limit)
	for _, file := range repository.plain {
		if _, done := repository.annotations[file.PublicationID]; done {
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

func (repository *fakePublicationRepository) SetPublicationAnnotation(
	_ context.Context,
	publicationID uuid.UUID,
	_ uuid.UUID,
	annotation string,
	_ int64,
	_ time.Time,
) (bool, error) {
	if repository.rejectWrites {
		// Симуляция гарды стора: запись изменилась импортом между чтением
		// и записью — аннотация не применяется.
		return false, nil
	}
	repository.annotations[publicationID] = annotation
	return true, nil
}

// fakeLibraryRepository отдаёт одну библиотеку.
type fakeLibraryRepository struct {
	library catalog.Library
}

func (repository fakeLibraryRepository) Get(context.Context, uuid.UUID) (catalog.Library, error) {
	return repository.library, nil
}

func TestExtractLibraryPlainAndArchiveFiles(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()

	// Folder-файл (каталог, импортированный до появления аннотаций).
	plainPath := filepath.Join(root, "books", "one.fb2")
	if err := os.MkdirAll(filepath.Dir(plainPath), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(plainPath, []byte(testFB2WithAnnotation), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	plainInfo, err := os.Stat(plainPath)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}

	// Архив INPX: книга с аннотацией и книга без (вторая тоже «извлечена» —
	// пустой аннотацией, чтобы не перечитываться при следующих прогонах).
	archivePath := filepath.Join(root, "fb2-000001.zip")
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("Create(archive) error = %v", err)
	}
	zipWriter := zip.NewWriter(archiveFile)
	for name, content := range map[string]string{
		"000001.fb2": testFB2WithAnnotation,
		"000002.fb2": testFB2WithoutAnnotation,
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
		ID:            uuid.Must(uuid.NewV7()),
		PublicationID: uuid.Must(uuid.NewV7()),
		RelativePath:  "books/one.fb2",
		Format:        "fb2",
		Size:          plainInfo.Size(),
		Mtime:         plainInfo.ModTime().UTC(),
	}
	archivedFiles := []catalog.MediaFile{
		{ID: uuid.Must(uuid.NewV7()), PublicationID: uuid.Must(uuid.NewV7()), InnerPath: "000001.fb2", Format: "fb2"},
		{ID: uuid.Must(uuid.NewV7()), PublicationID: uuid.Must(uuid.NewV7()), InnerPath: "000002.fb2", Format: "fb2"},
		{ID: uuid.Must(uuid.NewV7()), PublicationID: uuid.Must(uuid.NewV7()), InnerPath: "000003.fb2", Format: "fb2"},
	}

	repository := &fakePublicationRepository{
		plain:       []catalog.MediaFile{plainFile},
		archived:    map[string][]catalog.MediaFile{"fb2-000001.zip": archivedFiles},
		annotations: map[uuid.UUID]string{},
	}
	service := NewService(repository, fakeLibraryRepository{library: catalog.Library{
		ID:       libraryID,
		RootPath: root,
	}}, nil)

	result, err := service.ExtractLibrary(ctx, libraryID)
	if err != nil {
		t.Fatalf("ExtractLibrary() error = %v", err)
	}
	if result.Extracted != 3 || result.Failed != 1 {
		t.Fatalf("result = %+v, want 3 extracted / 1 failed", result)
	}
	if got := repository.annotations[plainFile.PublicationID]; got != "Аннотация из архива." {
		t.Fatalf("plain annotation = %q", got)
	}
	if got := repository.annotations[archivedFiles[0].PublicationID]; got != "Аннотация из архива." {
		t.Fatalf("archived annotation = %q", got)
	}
	if got, ok := repository.annotations[archivedFiles[1].PublicationID]; !ok || got != "" {
		t.Fatalf("no-annotation book = %q (ok=%v), want checked with empty annotation", got, ok)
	}
	if _, ok := repository.annotations[archivedFiles[2].PublicationID]; ok {
		t.Fatal("missing archive entry got an annotation")
	}
}

func TestExtractLibrarySkipsRejectedWrites(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "book.fb2"), []byte(testFB2WithAnnotation), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	file := catalog.MediaFile{
		ID:            uuid.Must(uuid.NewV7()),
		PublicationID: uuid.Must(uuid.NewV7()),
		RelativePath:  "book.fb2",
		Format:        "fb2",
	}
	repository := &fakePublicationRepository{
		plain:        []catalog.MediaFile{file},
		annotations:  map[uuid.UUID]string{},
		rejectWrites: true,
	}
	service := NewService(repository, fakeLibraryRepository{library: catalog.Library{
		ID:       uuid.Must(uuid.NewV7()),
		RootPath: root,
	}}, nil)

	result, err := service.ExtractLibrary(ctx, uuid.Must(uuid.NewV7()))
	if err != nil {
		t.Fatalf("ExtractLibrary() error = %v", err)
	}
	if result.Extracted != 0 || result.Failed != 0 {
		t.Fatalf("result = %+v, want 0/0 (write rejected by guard)", result)
	}
	if len(repository.annotations) != 0 {
		t.Fatalf("annotations = %v, want empty", repository.annotations)
	}
}
