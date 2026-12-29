package catalogsqlite

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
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

	// Дерево папок и фильтры навигации по папкам/издателям.
	writeTestComicArchive(t, filepath.Join(root, "DC/Batman/Batman 001.cbz"))
	writeTestComicArchive(t, filepath.Join(root, "DC/Batman/Vol.2/Batman 002.cbz"))
	writeTestComicArchive(t, filepath.Join(root, "DC/Superman/Superman 001.cbz"))
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: lib.ID}); err != nil {
		t.Fatalf("third import: %v", err)
	}

	libraries, err := pubStore.ListComicLibraryFolderSummaries(ctx)
	if err != nil || len(libraries) != 1 {
		t.Fatalf("ListComicLibraryFolderSummaries = %+v, %v", libraries, err)
	}
	if libraries[0].SeriesCount != 3 || libraries[0].FolderCount != 3 {
		t.Fatalf("library summary = %+v, want 3 series / 3 folders", libraries[0])
	}

	rootFolders, err := pubStore.ListComicFolders(ctx, lib.ID, "")
	if err != nil || len(rootFolders) != 2 {
		t.Fatalf("ListComicFolders(root) = %+v, %v", rootFolders, err)
	}
	if rootFolders[0].Name != "DC" || rootFolders[0].SeriesCount != 2 || rootFolders[0].CoverFileID == nil {
		t.Fatalf("DC folder = %+v, want 2 series with cover", rootFolders[0])
	}
	if rootFolders[1].Name != "Marvel" || rootFolders[1].SeriesCount != 1 {
		t.Fatalf("Marvel folder = %+v, want 1 series", rootFolders[1])
	}

	dcFolders, err := pubStore.ListComicFolders(ctx, lib.ID, "DC")
	if err != nil || len(dcFolders) != 2 {
		t.Fatalf("ListComicFolders(DC) = %+v, %v", dcFolders, err)
	}
	if dcFolders[0].Name != "Batman" || dcFolders[0].SeriesCount != 1 || dcFolders[0].IssuesCount != 2 {
		t.Fatalf("Batman folder = %+v, want 1 series / 2 issues", dcFolders[0])
	}

	// Серия лежит в папке DC/Batman (том Vol.2 свёрнут в неё).
	batmanOnly, err := pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{lib.ID}, FilterByFolder: true, FolderPath: "DC",
	})
	if err != nil || len(batmanOnly.Items) != 0 {
		t.Fatalf("exact folder DC = %+v, %v, want 0 series", batmanOnly, err)
	}
	batmanTree, err := pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{lib.ID}, FilterByFolder: true, FolderPath: "DC/Batman", IncludeSubfolders: true,
	})
	if err != nil || len(batmanTree.Items) != 1 || batmanTree.Items[0].Name != "Batman" {
		t.Fatalf("subtree DC/Batman = %+v, %v, want Batman", batmanTree, err)
	}
	rootOnly, err := pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{lib.ID}, FilterByFolder: true, FolderPath: "",
	})
	if err != nil || len(rootOnly.Items) != 0 {
		t.Fatalf("root series = %+v, %v, want 0 (root-level files skipped)", rootOnly, err)
	}
	byPublisher, err := pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{lib.ID}, PublisherExact: "Marvel",
	})
	if err != nil || len(byPublisher.Items) != 1 || byPublisher.Items[0].Name != "Punisher" {
		t.Fatalf("PublisherExact=Marvel = %+v, %v, want Punisher", byPublisher, err)
	}
	publishers, err := pubStore.ListComicPublishers(ctx, lib.ID)
	if err != nil || len(publishers) != 2 {
		t.Fatalf("ListComicPublishers = %+v, %v, want DC + Marvel", publishers, err)
	}
	if publishers[0].Name != "DC" || publishers[0].SeriesCount != 2 || publishers[0].CoverFileID == nil ||
		publishers[1].Name != "Marvel" || publishers[1].SeriesCount != 1 {
		t.Fatalf("publishers = %+v, want DC (2 series, cover) + Marvel (1 series)", publishers)
	}
}

func TestMangaImportOrdersVolumelessVolXXAfterNumberedVolumes(t *testing.T) {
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
	relPaths := []string{
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch168 (213) [Japit Comics].zip",
		"Onepunchman/Onepunchman_Vol01/Onepunchman_Vol01_Ch01 (1) [Уроборос].zip",
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch167 (212) [Japit Comics].zip",
		"Onepunchman/Onepunchman_Vol33/Onepunchman_Vol33_Ch166 (211) [Japit Comics].zip",
		"Onepunchman/Onepunchman_Vol01/Onepunchman_Vol01_Ch01.5 (Extra) [Extra] [Уроборос].zip",
	}
	for _, rel := range relPaths {
		writeTestComicArchive(t, filepath.Join(root, filepath.FromSlash(rel)))
	}

	libraryStore := NewLibraryStore(db)
	pubStore := NewPublicationStore(db)
	pubStore.SetImportChunkSize(2)
	lib := catalog.Library{
		ID:            uuid.Must(uuid.NewV7()),
		Name:          "Manga",
		Kind:          catalog.LibraryKindComics,
		SourceType:    catalog.SourceTypeFolder,
		RootPath:      root,
		ParserProfile: catalog.ParserProfileManga,
		Enabled:       true,
	}
	if err := libraryStore.Create(ctx, lib); err != nil {
		t.Fatal(err)
	}
	importer := importing.NewService(libraryStore, pubStore, importing.OSFolderScanner{}, comics.Scanner{States: pubStore}, nil)
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: lib.ID}); err != nil {
		t.Fatalf("import: %v", err)
	}

	assertOrder := func(stage string) {
		t.Helper()
		seriesPage, err := pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{lib.ID}})
		if err != nil || len(seriesPage.Items) != 1 {
			t.Fatalf("%s: series = %+v, err = %v", stage, seriesPage.Items, err)
		}
		series := seriesPage.Items[0]
		issues, err := pubStore.ListComicSeriesIssues(ctx, series.ID)
		if err != nil || len(issues) != 5 {
			t.Fatalf("%s: issues = %d, err = %v", stage, len(issues), err)
		}
		got := make([]string, len(issues))
		for i, issue := range issues {
			got[i] = issue.SeriesNumber
		}
		want := []string{"1", "166", "167", "168", "1.5"}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("%s: reading order = %v, want %v", stage, got, want)
		}
		if series.CoverFileID == nil || issues[0].File == nil || *series.CoverFileID != issues[0].File.ID {
			t.Fatalf("%s: series coverFileId = %v, want file of first chapter %s", stage, series.CoverFileID, issues[0].File.ID)
		}
	}

	assertOrder("first import")
	// Повторный импорт без изменений файлов (переиспользование индекса архивов)
	// тоже обязан пересчитать sort_key и сохранить порядок чтения.
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: lib.ID}); err != nil {
		t.Fatalf("second import: %v", err)
	}
	assertOrder("second import")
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
