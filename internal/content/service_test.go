package content

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

type fakeFileRepository struct {
	file      catalog.MediaFile
	libraryID uuid.UUID
	err       error
}

func (fake fakeFileRepository) GetMediaFile(_ context.Context, _ uuid.UUID) (catalog.MediaFile, uuid.UUID, error) {
	return fake.file, fake.libraryID, fake.err
}

func (fake fakeFileRepository) GetFileOrigin(_ context.Context, _ uuid.UUID) (catalog.FileOrigin, error) {
	return catalog.FileOrigin{File: fake.file}, fake.err
}

type fakeLibraryRepository struct {
	library catalog.Library
	err     error
}

func (fake fakeLibraryRepository) Get(_ context.Context, _ uuid.UUID) (catalog.Library, error) {
	return fake.library, fake.err
}

func testService(rootPath string, file catalog.MediaFile) *Service {
	return NewService(
		fakeFileRepository{file: file, libraryID: uuid.Must(uuid.NewV7())},
		fakeLibraryRepository{library: catalog.Library{RootPath: rootPath}},
	)
}

func TestServiceOpensPlainFolderFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "book.fb2"), []byte("fb2 body"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	service := testService(root, catalog.MediaFile{
		RelativePath: "book.fb2",
		Format:       "fb2",
		Availability: "available",
	})

	opened, err := service.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "")
	if err != nil {
		t.Fatalf("OpenFile() error = %v", err)
	}
	defer opened.Reader.Close()
	if opened.Seeker == nil {
		t.Error("plain file Seeker is nil")
	}
	body, err := io.ReadAll(opened.Reader)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if string(body) != "fb2 body" {
		t.Errorf("body = %q", body)
	}
	if opened.Name != "book.fb2" || opened.Format != "fb2" {
		t.Errorf("name/format = %q/%q", opened.Name, opened.Format)
	}
}

func TestServiceOpensArchivedFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	zipPath := filepath.Join(root, "fb2-000000-000999.zip")
	archive, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	writer := zip.NewWriter(archive)
	entry, err := writer.Create("1019.fb2")
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}
	if _, err := entry.Write([]byte("archived body")); err != nil {
		t.Fatalf("write zip entry: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := archive.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	service := testService(root, catalog.MediaFile{
		RelativePath:  "fb2-000000-000999.zip",
		ArchivePath:   "fb2-000000-000999.zip",
		InnerPath:     "1019.fb2",
		ContainerKind: "zip",
		Format:        "fb2",
		Size:          int64(len("archived body")),
		Mtime:         time.Now().UTC(),
		Availability:  "available",
	})

	opened, err := service.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "fb2")
	if err != nil {
		t.Fatalf("OpenFile() error = %v", err)
	}
	defer opened.Reader.Close()
	if opened.Seeker != nil {
		t.Error("archived file should not expose Seeker")
	}
	body, err := io.ReadAll(opened.Reader)
	if err != nil {
		t.Fatalf("read archived file: %v", err)
	}
	if string(body) != "archived body" {
		t.Errorf("body = %q", body)
	}
	if opened.Name != "1019.fb2" {
		t.Errorf("name = %q", opened.Name)
	}
}

// Регрессия: каталожный SIZE приходит из метаданных коллекции (INPX) и может
// расходиться с реальной записью архива. Размер потока обязан браться из
// архива, иначе Content-Length врёт и клиент получает усечённый файл
// («http: wrote more than the declared Content-Length»).
func TestServiceArchivedFileSizeComesFromArchive(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	zipPath := filepath.Join(root, "fb2-000000-000999.zip")
	archive, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	writer := zip.NewWriter(archive)
	entry, err := writer.Create("1019.fb2")
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}
	if _, err := entry.Write([]byte("real archived body, longer than catalog says")); err != nil {
		t.Fatalf("write zip entry: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := archive.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}

	service := testService(root, catalog.MediaFile{
		RelativePath:  "fb2-000000-000999.zip",
		ArchivePath:   "fb2-000000-000999.zip",
		InnerPath:     "1019.fb2",
		ContainerKind: "zip",
		Format:        "fb2",
		Size:          5, // врёт, как бывает в INPX
		Mtime:         time.Now().UTC(),
		Availability:  "available",
	})

	opened, err := service.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "fb2")
	if err != nil {
		t.Fatalf("OpenFile() error = %v", err)
	}
	defer opened.Reader.Close()

	body, err := io.ReadAll(opened.Reader)
	if err != nil {
		t.Fatalf("read archived file: %v", err)
	}
	if opened.Size != int64(len(body)) {
		t.Errorf("Size = %d, want actual entry size %d", opened.Size, len(body))
	}
}

func TestServiceRejectsUnavailableAndInvalidRequests(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	unavailable := testService(root, catalog.MediaFile{
		RelativePath:  "fb2-1.7z",
		ArchivePath:   "fb2-1.7z",
		InnerPath:     "1.fb2",
		ContainerKind: "7z",
		Format:        "fb2",
		Availability:  "missing",
	})
	_, err := unavailable.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "")
	if !errors.Is(err, ErrFileUnavailable) {
		t.Errorf("missing availability error = %v, want ErrFileUnavailable", err)
	}

	formatMismatch := testService(root, catalog.MediaFile{
		RelativePath: "book.fb2",
		Format:       "fb2",
		Availability: "available",
	})
	_, err = formatMismatch.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "epub")
	var validationErr catalog.ValidationError
	if !errors.As(err, &validationErr) {
		t.Errorf("format mismatch error = %v, want ValidationError", err)
	}

	traversal := testService(root, catalog.MediaFile{
		RelativePath: filepath.Join("..", "evil.fb2"),
		Format:       "fb2",
		Availability: "available",
	})
	_, err = traversal.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "")
	if !errors.As(err, &validationErr) {
		t.Errorf("traversal error = %v, want ValidationError", err)
	}

	notFound := NewService(
		fakeFileRepository{err: catalog.ErrMediaFileNotFound},
		fakeLibraryRepository{},
	)
	_, err = notFound.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "")
	if !errors.Is(err, catalog.ErrMediaFileNotFound) {
		t.Errorf("unknown file error = %v, want ErrMediaFileNotFound", err)
	}
}
