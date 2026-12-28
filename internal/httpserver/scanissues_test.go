package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
	readingsqlite "bookcatalog/internal/reading/sqlite"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

func newUsersAndReadingService(t *testing.T) (*users.Service, *reading.Service) {
	t.Helper()
	database, err := sqlite.Open(t.TempDir()+"/users.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateUsers(context.Background(), database); err != nil {
		t.Fatalf("MigrateUsers() error = %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	userService := users.NewService(userssqlite.NewStore(database), logger, time.Hour)
	if err := userService.LoadHasUsers(context.Background()); err != nil {
		t.Fatalf("LoadHasUsers() error = %v", err)
	}
	readingStore := readingsqlite.NewStore(database)
	readingService := reading.NewService(readingStore, readingStore, nil, 30*time.Minute)
	return userService, readingService
}

func TestListScanIssuesAdminAndFilters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	userService, _ := newUsersAndReadingService(t)
	if _, err := userService.Create(ctx, users.CreateUserInput{
		Login: "reader", Password: "reader password", Role: users.RoleReader,
	}); err != nil {
		t.Fatalf("Create(reader) error = %v", err)
	}
	if _, err := userService.Create(ctx, users.CreateUserInput{
		Login: "boss", Password: "boss password", Role: users.RoleAdmin,
	}); err != nil {
		t.Fatalf("Create(admin) error = %v", err)
	}
	libraryID := uuid.Must(uuid.NewV7())
	importer := &fakeImporter{scanPage: catalog.ScanIssuePage{
		Items: []catalog.ScanIssue{{
			ID: uuid.Must(uuid.NewV7()), LibraryID: libraryID, Path: "Series/empty.cbz", Code: "no_pages",
		}},
		Page: 1, PageSize: 50, Total: 1,
	}}
	handler := New(testLogger(), Dependencies{
		Users: userService, AuthMode: "required", Importer: importer,
	}).Handler()

	readerToken := loginAndGetToken(t, handler, "reader", "reader password")
	adminToken := loginAndGetToken(t, handler, "boss", "boss password")
	target := "/api/v1/libraries/issues?libraryId=" + libraryID.String() +
		"&code=no_pages&code=archive_read_error&code=no_pages&active=true"

	// Читатель не должен видеть файловые пути сервера.
	request := httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set("Authorization", "Bearer "+readerToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("reader GET /libraries/issues status = %d, want 403", response.Code)
	}

	request = httptest.NewRequest(http.MethodGet, target, nil)
	request.Header.Set("Authorization", "Bearer "+adminToken)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("admin GET /libraries/issues status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	got := importer.scanIssueQuery
	if got.LibraryID != libraryID || !got.ActiveOnly ||
		len(got.Codes) != 2 || got.Codes[0] != "no_pages" || got.Codes[1] != "archive_read_error" {
		t.Fatalf("scan issue query = %+v", got)
	}

	// active=true без libraryId отклоняется валидацией.
	request = httptest.NewRequest(http.MethodGet, "/api/v1/libraries/issues?active=true", nil)
	request.Header.Set("Authorization", "Bearer "+adminToken)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("active without libraryId status = %d, want 400", response.Code)
	}
}

func TestSmartListPublicationsPassesComicQuery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	userService, readingService := newUsersAndReadingService(t)
	listID := uuid.Must(uuid.NewV7())
	if _, _, err := readingService.SaveSmartList(ctx, uuid.Nil, reading.SmartList{
		ID:       listID,
		Name:     "Манга по Оде",
		Rule:     json.RawMessage(`{"kind":"comics","comic":{"mediums":["manga"],"writers":["Oda"],"specialOnly":true},"sort":"title"}`),
		DeviceID: "test-device",
	}); err != nil {
		t.Fatalf("SaveSmartList() error = %v", err)
	}
	searcher := &fakePublicationSearcher{page: catalog.PublicationPage{Items: []catalog.Publication{}, Page: 1, PageSize: 50}}
	handler := New(testLogger(), Dependencies{
		Users: userService, AuthMode: "auto", ReadingState: readingService, Search: searcher,
	}).Handler()

	request := httptest.NewRequest(http.MethodGet, "/api/v1/reading/smart-lists/publications?smartListId="+listID.String(), nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	query := searcher.query
	if query.Kind != catalog.LibraryKindComics {
		t.Errorf("Search query.Kind = %q, want comics", query.Kind)
	}
	if query.Comic.SpecialOnly != true || len(query.Comic.Mediums) != 1 || query.Comic.Mediums[0] != catalog.ComicMediumManga ||
		len(query.Comic.Writers) != 1 || query.Comic.Writers[0] != "oda" {
		t.Errorf("Search query.Comic = %+v", query.Comic)
	}
	if query.Sort != catalog.PublicationSortTitle {
		t.Errorf("Search query.Sort = %q, want title", query.Sort)
	}
}
