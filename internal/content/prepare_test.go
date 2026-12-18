package content

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

func TestComicPreparerReadsCB7ViaCBZ(t *testing.T) {
	root := t.TempDir()
	fixture, err := os.ReadFile("../catalog/comics/testdata/sample.cb7")
	if err != nil {
		t.Fatal(err)
	}
	relPath := "Manga/Sample.cb7"
	if err := os.MkdirAll(filepath.Join(root, "Manga"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, relPath), fixture, 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, relPath))
	if err != nil {
		t.Fatal(err)
	}

	fileID := uuid.Must(uuid.NewV7())
	libID := uuid.Must(uuid.NewV7())
	service := NewService(
		fakeFileRepository{file: catalog.MediaFile{
			ID:            fileID,
			PublicationID: uuid.Must(uuid.NewV7()),
			RelativePath:  relPath,
			Format:        "cb7",
			Size:          info.Size(),
			Mtime:         info.ModTime().UTC(),
		}, libraryID: libID},
		fakeLibraryRepository{library: catalog.Library{ID: libID, RootPath: root}},
	)
	t.Cleanup(func() { _ = service.Close() })
	cacheDir := t.TempDir()
	service.SetComicPreparer(NewComicPreparer(cacheDir, 0, service.comicCache.limits, nil))

	ctx := context.Background()
	preparedPath, mediaFile, converted, err := service.PrepareComicCBZ(ctx, fileID)
	if err != nil {
		t.Fatalf("PrepareComicCBZ() error = %v", err)
	}
	if !converted {
		t.Fatal("expected CB7 to be converted to CBZ")
	}
	zipReader, err := zip.OpenReader(preparedPath)
	if err != nil {
		t.Fatalf("prepared file is not a valid ZIP: %v", err)
	}
	names := make([]string, 0, len(zipReader.File))
	for _, f := range zipReader.File {
		names = append(names, f.Name)
	}
	zipReader.Close()
	if len(names) != 4 {
		t.Fatalf("CBZ entries = %v, want 4 (3 jpg + ComicInfo.xml)", names)
	}
	if mediaFile.ID != fileID {
		t.Fatalf("unexpected mediaFile: %+v", mediaFile)
	}

	// Чтение страниц через общий путь тоже использует подготовленный CBZ.
	data, contentType, page, err := service.ReadComicPage(ctx, fileID, 1)
	if err != nil {
		t.Fatalf("ReadComicPage() error = %v", err)
	}
	if page.Name != "2.jpg" || contentType != "image/jpeg" || len(data) == 0 {
		t.Fatalf("unexpected page: %+v %s", page, contentType)
	}

	// Повторный Prepare берёт готовый файл из кэша.
	preparedPath2, _, converted2, err := service.PrepareComicCBZ(ctx, fileID)
	if err != nil || !converted2 || preparedPath2 != preparedPath {
		t.Fatalf("second PrepareComicCBZ() = %q, %v, %v", preparedPath2, converted2, err)
	}
	if entries, _ := filepath.Glob(filepath.Join(cacheDir, "*.cbz")); len(entries) != 1 {
		t.Fatalf("cache files = %v, want 1", entries)
	}
}
