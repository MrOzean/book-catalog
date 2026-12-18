package catalogsqlite

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

// TestINPXImportFiltersByAvailability проверяет сквозной путь INPX-импорта:
// запись с отсутствующим архивом сохраняется с availability="missing" и
// находится фильтром как по каталогу (SQLite), так и по поиску (Bleve filter
// покрывается тестами engine; здесь — слой каталога).
func TestINPXImportFiltersByAvailability(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tempDir := t.TempDir()
	databasePath := filepath.Join(tempDir, "catalog.sqlite")
	database, err := sqlite.Open(databasePath, 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer database.Close()
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)

	libraryID, err := uuid.NewV7()
	if err != nil {
		t.Fatalf("uuid.NewV7() error = %v", err)
	}
	rootPath := filepath.Join(tempDir, "library")
	// Один архив существует, второй — нет.
	writeFile(t, filepath.Join(rootPath, "fb2-000000-000999.7z"), "archive body is not read")
	now := time.Now().UTC()
	library := catalog.Library{
		ID:         libraryID,
		Name:       "Flibusta",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeINPX,
		RootPath:   rootPath,
		CatalogPath: buildINPXZIP(t, filepath.Join(tempDir, "catalog.inpx"), map[string]string{
			"structure.info":        testINPXStructure,
			"fb2-000000-000999.inp": "Автор,Первый,:\x04sf:\x04Доступная\x04\x04\x041\x04100\x041\x040\x04fb2\x042010-01-02\x040\x04ru\x04\x04\x04\x04flibusta\x04\r\n",
			"fb2-000000-001999.inp": "Автор,Второй,:\x04prose_contemporary:\x04Отсутствующая\x04\x04\x042\x04200\x042\x040\x04fb2\x042010-01-03\x041\x04ru\x04\x04\x04\x04flibusta\x04\r\n",
		}),
		Enabled:   true,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}

	importer := importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
	result, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: library.ID})
	if err != nil {
		t.Fatalf("ImportLibrary() error = %v", err)
	}
	if result.ImportedCount != 2 || result.IssueCount != 1 {
		t.Fatalf("import result = %+v, want 2 publications and 1 issue", result)
	}

	assertAvailabilityPage := func(t *testing.T, query catalog.PublicationQuery, wantTitles []string) {
		t.Helper()
		page, err := importer.ListPublications(ctx, query)
		if err != nil {
			t.Fatalf("ListPublications(%+v) error = %v", query, err)
		}
		titles := make([]string, 0, len(page.Items))
		for _, publication := range page.Items {
			titles = append(titles, publication.Title)
			if publication.File == nil {
				t.Fatalf("publication %q has no file", publication.Title)
			}
			if publication.File.Availability != query.Availability {
				t.Errorf("publication %q availability = %q, want %q", publication.Title, publication.File.Availability, query.Availability)
			}
		}
		if len(titles) != len(wantTitles) {
			t.Errorf("titles = %v, want %v", titles, wantTitles)
		}
		for index, want := range wantTitles {
			if titles[index] != want {
				t.Errorf("titles = %v, want %v", titles, wantTitles)
				break
			}
		}
	}

	base := catalog.PublicationQuery{LibraryIDs: []uuid.UUID{library.ID}, PageSize: 50}
	base.Sort = catalog.PublicationSortTitle
	available := base
	available.Availability = "available"
	assertAvailabilityPage(t, available, []string{"Доступная"})
	missing := base
	missing.Availability = "missing"
	assertAvailabilityPage(t, missing, []string{"Отсутствующая"})

	// Невалидное значение фильтра отклоняется.
	invalid := base
	invalid.Availability = "sometimes"
	if _, err := importer.ListPublications(ctx, invalid); err == nil {
		t.Error("ListPublications() with invalid availability error = nil")
	}

	// Файловый локатор читается обратно по ID для файлового слоя отдачи.
	availablePage, err := importer.ListPublications(ctx, available)
	if err != nil {
		t.Fatalf("ListPublications() error = %v", err)
	}
	file, libraryID, err := publicationStore.GetMediaFile(ctx, availablePage.Items[0].File.ID)
	if err != nil {
		t.Fatalf("GetMediaFile() error = %v", err)
	}
	if libraryID != library.ID {
		t.Errorf("GetMediaFile() libraryID = %s, want %s", libraryID, library.ID)
	}
	if file.ArchivePath != "fb2-000000-000999.7z" || file.InnerPath != "1.fb2" || file.ContainerKind != "7z" {
		t.Errorf("GetMediaFile() locator = %+v", file)
	}
	if _, _, err := publicationStore.GetMediaFile(ctx, uuid.Must(uuid.NewV7())); !errors.Is(err, catalog.ErrMediaFileNotFound) {
		t.Errorf("GetMediaFile() unknown ID error = %v, want ErrMediaFileNotFound", err)
	}

	// Статистика библиотеки: 2 публикации, 1 доступный + 1 missing файл,
	// язык ru, жанры sf/prose, последний импорт со skipped=0.
	stats, err := publicationStore.LibraryStats(ctx, library.ID)
	if err != nil {
		t.Fatalf("LibraryStats() error = %v", err)
	}
	if stats.Publications != 2 {
		t.Errorf("Publications = %d, want 2", stats.Publications)
	}
	if stats.AvailableFiles != 1 || stats.MissingFiles != 1 {
		t.Errorf("files available/missing = %d/%d, want 1/1", stats.AvailableFiles, stats.MissingFiles)
	}
	if len(stats.Languages) != 1 || stats.Languages[0].Name != "ru" || stats.Languages[0].Count != 2 {
		t.Errorf("Languages = %+v", stats.Languages)
	}
	if len(stats.Formats) != 1 || stats.Formats[0].Name != "fb2" || stats.Formats[0].Count != 2 {
		t.Errorf("Formats = %+v", stats.Formats)
	}
	genreNames := map[string]int64{}
	for _, g := range stats.Genres {
		genreNames[g.Name] = g.Count
	}
	if genreNames["sf"] != 1 || genreNames["prose_contemporary"] != 1 {
		t.Errorf("Genres = %+v", stats.Genres)
	}
	if stats.Authors != 2 {
		t.Errorf("Authors = %d, want 2", stats.Authors)
	}
	if stats.Issues != 1 {
		t.Errorf("Issues = %d, want 1", stats.Issues)
	}
	if stats.LastImport == nil {
		t.Fatal("LastImport is nil")
	}
	if stats.LastImport.Status != catalog.GenerationStatusPublished {
		t.Errorf("LastImport.Status = %q", stats.LastImport.Status)
	}
}

const testINPXStructure = "AUTHOR;GENRE;TITLE;SERIES;SERNO;FILE;SIZE;LIBID;DEL;EXT;DATE;INSNO;LANG;LIBRATE;KEYWORDS;YEAR;SOURCELIB;"

func buildINPXZIP(t *testing.T, path string, files map[string]string) string {
	t.Helper()
	archive, err := os.Create(path)
	if err != nil {
		t.Fatalf("create inpx: %v", err)
	}
	writer := zip.NewWriter(archive)
	for name, content := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create inpx entry %q: %v", name, err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatalf("write inpx entry %q: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close inpx writer: %v", err)
	}
	if err := archive.Close(); err != nil {
		t.Fatalf("close inpx file: %v", err)
	}
	return path
}
