package content

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

func TestReadComicPageAndCover(t *testing.T) {
	root := t.TempDir()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range []string{"10.jpg", "2.jpg"} {
		f, _ := w.Create(name)
		_ = jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 120, 180)), nil)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	relPath := "Series/Issue 1.cbz"
	if err := os.MkdirAll(filepath.Join(root, "Series"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, relPath), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	fileID := uuid.Must(uuid.NewV7())
	libID := uuid.Must(uuid.NewV7())
	service := NewService(
		fakeFileRepository{file: catalog.MediaFile{
			ID:            fileID,
			PublicationID: uuid.Must(uuid.NewV7()),
			RelativePath:  relPath,
			Format:        "cbz",
		}, libraryID: libID},
		fakeLibraryRepository{library: catalog.Library{ID: libID, RootPath: root}},
	)
	t.Cleanup(func() { _ = service.Close() })

	ctx := context.Background()
	index, _, _, err := service.GetComicIndex(ctx, fileID)
	if err != nil {
		t.Fatalf("GetComicIndex() error = %v", err)
	}
	if len(index.Pages) != 2 || index.Pages[0].Name != "2.jpg" || index.Pages[1].Name != "10.jpg" {
		t.Fatalf("unexpected pages: %+v", index.Pages)
	}

	data, contentType, page, err := service.ReadComicPage(ctx, fileID, 1)
	if err != nil {
		t.Fatalf("ReadComicPage() error = %v", err)
	}
	if page.Name != "10.jpg" || contentType != "image/jpeg" || len(data) == 0 {
		t.Fatalf("unexpected page data: %s %d bytes", contentType, len(data))
	}
	if _, _, _, err := service.ReadComicPage(ctx, fileID, 99); err == nil {
		t.Fatal("expected error for out-of-range page")
	}

	cover, err := service.ReadComicCover(ctx, fileID)
	if err != nil || len(cover.Data) == 0 {
		t.Fatalf("ReadComicCover() = %v", err)
	}
}
