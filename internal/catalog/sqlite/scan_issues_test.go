package catalogsqlite

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

func setupScanIssueStore(t *testing.T) (*PublicationStore, *LibraryStore, *sqlite.DB, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "catalog.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := storage.MigrateCatalog(ctx, db); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}
	libraryStore := NewLibraryStore(db)
	pubStore := NewPublicationStore(db)
	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	lib := catalog.Library{
		ID:            libraryID,
		Name:          "Issues",
		Kind:          catalog.LibraryKindComics,
		SourceType:    catalog.SourceTypeFolder,
		RootPath:      filepath.Join(t.TempDir(), "root"),
		ParserProfile: catalog.ParserProfileComic,
		Enabled:       true,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	if err := libraryStore.Create(ctx, lib); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}
	return pubStore, libraryStore, db, libraryID
}

func commitIssuesGeneration(t *testing.T, store *PublicationStore, libraryID uuid.UUID, issues ...catalog.ScanIssue) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	session, err := store.BeginImport(ctx, libraryID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	for _, issue := range issues {
		issue.LibraryID = libraryID
		if err := session.AddIssue(ctx, issue); err != nil {
			t.Fatalf("AddIssue() error = %v", err)
		}
	}
	if err := session.Commit(ctx); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	return session.Generation().ID
}

func TestListAndCleanupScanIssuesCodesAndActive(t *testing.T) {
	ctx := context.Background()
	store, _, _, libraryID := setupScanIssueStore(t)

	gen1 := commitIssuesGeneration(t, store, libraryID,
		catalog.ScanIssue{Path: "a.cbz", Code: "no_pages", Message: "gen1 a"},
		catalog.ScanIssue{Path: "b.cbz", Code: "comicinfo_parse_error", Message: "gen1 b"},
		catalog.ScanIssue{Path: "c.cbz", Code: "archive_read_error", Message: "gen1 c"},
	)
	gen2 := commitIssuesGeneration(t, store, libraryID,
		catalog.ScanIssue{Path: "b.cbz", Code: "comicinfo_parse_error", Message: "gen2 b"},
	)

	// Без фильтров — все поколения, ByCode по всем записям.
	all, err := store.ListScanIssues(ctx, catalog.ScanIssueQuery{LibraryID: libraryID})
	if err != nil {
		t.Fatalf("ListScanIssues(all) error = %v", err)
	}
	if all.Total != 4 || len(all.Items) != 4 ||
		all.ByCode["no_pages"] != 1 || all.ByCode["comicinfo_parse_error"] != 2 || all.ByCode["archive_read_error"] != 1 {
		t.Fatalf("ListScanIssues(all) = total %d, byCode %v", all.Total, all.ByCode)
	}

	// Фильтр Codes: trim/dedupe/drop-empty, ByCode не сужается фильтром Codes.
	filtered, err := store.ListScanIssues(ctx, catalog.ScanIssueQuery{
		LibraryID: libraryID,
		Codes:     []string{" no_pages ", "no_pages", "  "},
	})
	if err != nil {
		t.Fatalf("ListScanIssues(Codes) error = %v", err)
	}
	if filtered.Total != 1 || len(filtered.Items) != 1 || filtered.Items[0].Code != "no_pages" {
		t.Fatalf("ListScanIssues(Codes) items = %+v, total %d", filtered.Items, filtered.Total)
	}
	if filtered.ByCode["comicinfo_parse_error"] != 2 || filtered.ByCode["archive_read_error"] != 1 {
		t.Fatalf("ByCode should ignore Codes filter, got %v", filtered.ByCode)
	}

	// ActiveOnly — только активное поколение (gen2).
	active, err := store.ListScanIssues(ctx, catalog.ScanIssueQuery{LibraryID: libraryID, ActiveOnly: true})
	if err != nil {
		t.Fatalf("ListScanIssues(ActiveOnly) error = %v", err)
	}
	if active.Total != 1 || len(active.Items) != 1 ||
		active.Items[0].GenerationID == nil || *active.Items[0].GenerationID != gen2 ||
		len(active.ByCode) != 1 || active.ByCode["comicinfo_parse_error"] != 1 {
		t.Fatalf("ListScanIssues(ActiveOnly) = %+v", active)
	}
	// Среди всех записей есть и старое поколение gen1.
	foundGen1 := false
	for _, item := range all.Items {
		if item.GenerationID != nil && *item.GenerationID == gen1 {
			foundGen1 = true
		}
	}
	if !foundGen1 {
		t.Fatal("expected generation gen1 issues in unscoped list")
	}

	// Валидация: active без libraryId и больше 100 кодов.
	if _, err := store.ListScanIssues(ctx, catalog.ScanIssueQuery{ActiveOnly: true}); err == nil {
		t.Fatal("expected error for ActiveOnly without LibraryID")
	} else {
		var validationErr catalog.ValidationError
		if !errors.As(err, &validationErr) {
			t.Fatalf("error = %T, want ValidationError", err)
		}
	}
	manyCodes := make([]string, 0, catalog.MaxScanIssueCodes+1)
	for i := 0; i <= catalog.MaxScanIssueCodes; i++ {
		manyCodes = append(manyCodes, fmt.Sprintf("code_%d", i))
	}
	if err := catalog.NormalizeScanIssueQuery(&catalog.ScanIssueQuery{Codes: manyCodes}); err == nil {
		t.Fatal("expected error for >100 codes")
	}
	if err := (catalog.ScanIssueCleanupRequest{LibraryID: libraryID, Codes: manyCodes}).Validate(); err == nil {
		t.Fatal("expected cleanup Validate() error for >100 codes")
	}

	// Очистка только указанных кодов (с дубликатами и пустыми строками).
	removed, err := store.CleanupScanIssues(ctx, catalog.ScanIssueCleanupRequest{
		LibraryID: libraryID,
		Codes:     []string{"comicinfo_parse_error", " comicinfo_parse_error ", ""},
	})
	if err != nil {
		t.Fatalf("CleanupScanIssues() error = %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	remaining, err := store.ListScanIssues(ctx, catalog.ScanIssueQuery{LibraryID: libraryID})
	if err != nil || remaining.Total != 2 {
		t.Fatalf("remaining issues = %+v, err = %v", remaining, err)
	}
}

func TestComicImportPreservesIssuesAcrossReusedArchives(t *testing.T) {
	ctx := context.Background()
	store, libraryStore, db, libraryID := setupScanIssueStore(t)
	root := t.TempDir()
	if err := libraryStore.Update(ctx, catalog.Library{
		ID: libraryID, RootPath: root, Name: "Issues", Kind: catalog.LibraryKindComics,
		SourceType: catalog.SourceTypeFolder, ParserProfile: catalog.ParserProfileComic, Enabled: true,
	}); err != nil {
		t.Fatalf("Update library root: %v", err)
	}

	// Архив без страниц с битым ComicInfo.xml — даёт no_pages и comicinfo_parse_error.
	archivePath := filepath.Join(root, "Series/Series 001.cbz")
	if err := os.MkdirAll(filepath.Dir(archivePath), 0o755); err != nil {
		t.Fatal(err)
	}
	zipFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(zipFile)
	f1, _ := w.Create("ComicInfo.xml")
	_, _ = f1.Write([]byte(`<ComicInfo><broken`))
	f2, _ := w.Create("notes.txt")
	_, _ = f2.Write([]byte("no images here"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zipFile.Close(); err != nil {
		t.Fatal(err)
	}

	importer := importing.NewService(libraryStore, store, importing.OSFolderScanner{}, comics.Scanner{States: store}, nil)
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: libraryID}); err != nil {
		t.Fatalf("first import: %v", err)
	}

	states, err := store.PreviousComicStates(ctx, libraryID)
	if err != nil {
		t.Fatalf("PreviousComicStates() error = %v", err)
	}
	relPath := "Series/Series 001.cbz"
	state, ok := states[relPath]
	if !ok {
		t.Fatalf("missing state for %q (keys: %v)", relPath, len(states))
	}
	if len(state.ScanIssues) != 2 {
		t.Fatalf("state.ScanIssues = %+v, want 2 stored issues", state.ScanIssues)
	}
	gotCodes := map[string]bool{state.ScanIssues[0].Code: true, state.ScanIssues[1].Code: true}
	if !gotCodes["no_pages"] || !gotCodes["comicinfo_parse_error"] {
		t.Fatalf("state.ScanIssues codes = %v", state.ScanIssues)
	}
	for _, si := range state.ScanIssues {
		if strings.TrimSpace(si.Message) == "" {
			t.Errorf("stored issue message must be preserved, got %+v", si)
		}
	}

	// Чужие коды и неактивные поколения не попадают в PreviousComicStates.
	if _, err := db.Writer().ExecContext(ctx, `
		INSERT INTO scan_issues (id, library_id, generation_id, path, code, message, created_at)
		SELECT ?, library_id, generation_id, path, 'root_level_file', 'should not be reused', created_at
		FROM scan_issues WHERE library_id = ? LIMIT 1
	`, encodeUUID(uuid.Must(uuid.NewV7())), encodeUUID(libraryID)); err != nil {
		t.Fatalf("insert extra issue: %v", err)
	}
	states, err = store.PreviousComicStates(ctx, libraryID)
	if err != nil || len(states[relPath].ScanIssues) != 2 {
		t.Fatalf("PreviousComicStates after non-comic issue = %+v, err=%v", states[relPath].ScanIssues, err)
	}

	// Повторный импорт без изменений: неизменённый архив переиспользуется,
	// но проблемы активного поколения сохраняются в новом поколении без дублей.
	second, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: libraryID})
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	activePage, err := store.ListScanIssues(ctx, catalog.ScanIssueQuery{LibraryID: libraryID, ActiveOnly: true})
	if err != nil {
		t.Fatalf("ListScanIssues(ActiveOnly) error = %v", err)
	}
	if activePage.Total != 2 || activePage.ByCode["no_pages"] != 1 || activePage.ByCode["comicinfo_parse_error"] != 1 {
		t.Fatalf("second generation active issues = %+v, want 2 issues (1 per code)", activePage)
	}
	for _, item := range activePage.Items {
		if item.GenerationID == nil || *item.GenerationID != second.Generation.ID {
			t.Errorf("issue generation = %v, want second generation %s", item.GenerationID, second.Generation.ID)
		}
	}

	// CleanupScanIssues по коду удаляет только выбранные проблемы.
	removed, err := store.CleanupScanIssues(ctx, catalog.ScanIssueCleanupRequest{
		LibraryID: libraryID, Codes: []string{"no_pages"},
	})
	if err != nil {
		t.Fatalf("CleanupScanIssues(Codes) error = %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed no_pages = %d, want 2 across generations", removed)
	}
}
