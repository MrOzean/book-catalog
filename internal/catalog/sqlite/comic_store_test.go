package catalogsqlite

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
	"bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

func TestComicImportPreservesSeriesAndPublicationIdentity(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(t.TempDir()+"/catalog.sqlite", 2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := storage.MigrateCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	writeTestComicArchive(t, filepath.Join(root, "Marvel/Punisher/Punisher 001.cbz"))

	libraryStore := NewLibraryStore(db)
	pubStore := NewPublicationStore(db)
	pubStore.SetImportChunkSize(1)
	lib := catalog.Library{
		ID:            uuid.Must(uuid.NewV7()),
		Name:          "Comics",
		Kind:          catalog.LibraryKindComics,
		SourceType:    catalog.SourceTypeFolder,
		RootPath:      root,
		ParserProfile: catalog.ParserProfileComic,
		Enabled:       true,
	}
	if err := libraryStore.Create(ctx, lib); err != nil {
		t.Fatal(err)
	}

	importer := importing.NewService(libraryStore, pubStore, importing.OSFolderScanner{}, comics.Scanner{States: pubStore}, nil)

	result, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: lib.ID})
	if err != nil {
		t.Fatalf("first import: %v", err)
	}
	if result.ImportedCount != 1 {
		t.Fatalf("ImportedCount = %d, want 1", result.ImportedCount)
	}

	seriesPage, err := pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{lib.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(seriesPage.Items) != 1 {
		t.Fatalf("len(series) = %d, want 1", len(seriesPage.Items))
	}
	seriesID := seriesPage.Items[0].ID
	pubPage, err := pubStore.ListPublications(ctx, catalog.PublicationQuery{LibraryIDs: []uuid.UUID{lib.ID}, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(pubPage.Items) != 1 || pubPage.Items[0].Comic == nil {
		t.Fatalf("missing comic metadata: %+v", pubPage.Items)
	}
	pubID := pubPage.Items[0].ID
	fileID := pubPage.Items[0].File.ID
	if seriesPage.Items[0].CoverFileID == nil || *seriesPage.Items[0].CoverFileID != fileID {
		t.Fatalf("series coverFileId = %v, want %s", seriesPage.Items[0].CoverFileID, fileID)
	}
	if pubPage.Items[0].Comic.PageCount != 1 || pubPage.Items[0].Comic.SeriesID == nil || *pubPage.Items[0].Comic.SeriesID != seriesID {
		t.Fatalf("unexpected comic metadata: %+v", pubPage.Items[0].Comic)
	}

	// Повторный импорт без изменений: те же UUID публикации, файла и серии.
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: lib.ID}); err != nil {
		t.Fatalf("second import: %v", err)
	}
	seriesPage2, _ := pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{lib.ID}})
	pubPage2, _ := pubStore.ListPublications(ctx, catalog.PublicationQuery{LibraryIDs: []uuid.UUID{lib.ID}, PageSize: 50})
	if seriesPage2.Items[0].ID != seriesID || pubPage2.Items[0].ID != pubID || pubPage2.Items[0].File.ID != fileID {
		t.Fatalf("identity changed after reimport")
	}

	issues, err := pubStore.ListComicSeriesIssues(ctx, seriesID)
	if err != nil || len(issues) != 1 {
		t.Fatalf("ListComicSeriesIssues = %v, %v", issues, err)
	}
}

func writeTestComicArchive(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, _ := w.Create("1.jpg")
	_ = jpeg.Encode(f, image.NewRGBA(image.Rect(0, 0, 80, 120)), nil)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}
