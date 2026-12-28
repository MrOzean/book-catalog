package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	catalogcomics "bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/catalog/importing"
	catalogsqlite "bookcatalog/internal/catalog/sqlite"
	comicsservice "bookcatalog/internal/comics"
	"bookcatalog/internal/reading"
	readingsqlite "bookcatalog/internal/reading/sqlite"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

func TestSeriesStatusAndBatchHTTPEndpoints(t *testing.T) {
	t.Parallel()
	userService, readingService := newUsersAndReadingService(t)
	s1 := uuid.Must(uuid.NewV7())
	s2 := uuid.Must(uuid.NewV7())

	var lastQuery catalog.ComicSeriesQuery
	seriesPage := catalog.ComicSeriesPage{Items: []catalog.ComicSeries{}, Page: 1, PageSize: 50}
	fakeComics := fakeComicService{
		seriesPage:      seriesPage,
		lastSeriesQuery: &lastQuery,
		listSeriesByIDs: func(ids []uuid.UUID) ([]catalog.ComicSeries, error) {
			out := make([]catalog.ComicSeries, 0, len(ids))
			for _, id := range ids {
				if id == s1 {
					out = append(out, catalog.ComicSeries{ID: s1, Name: "One"})
				}
				if id == s2 {
					out = append(out, catalog.ComicSeries{ID: s2, Name: "Two"})
				}
			}
			return out, nil
		},
	}
	importer := &fakeImporter{}
	handler := New(testLogger(), Dependencies{
		Users:        userService,
		AuthMode:     "auto",
		ReadingState: readingService,
		Importer:     importer,
		Comics:       fakeComics,
	}).Handler()

	// Batch: 200, порядок переданных ID, пустой результат — [] (не null).
	body := doJSON(t, handler, http.MethodPost, "/api/v1/comics/series/batch",
		GetComicSeriesBatchRequest{IDs: []uuid.UUID{s2, s1, s2}}, http.StatusOK)
	var batchResp GetComicSeriesBatchResponse
	if err := json.Unmarshal(body, &batchResp); err != nil || len(batchResp.Items) != 3 || batchResp.Items[0].ID != s2 {
		t.Fatalf("batch response = %s err=%v", body, err)
	}
	body = doJSON(t, handler, http.MethodPost, "/api/v1/comics/series/batch",
		GetComicSeriesBatchRequest{IDs: []uuid.UUID{uuid.New()}}, http.StatusOK)
	var rawBatch map[string]any
	_ = json.Unmarshal(body, &rawBatch)
	if arr, ok := rawBatch["items"].([]any); !ok || len(arr) != 0 {
		t.Fatalf("batch empty items must be [] not null: %s", body)
	}
	doJSON(t, handler, http.MethodPost, "/api/v1/comics/series/batch", GetComicSeriesBatchRequest{}, http.StatusBadRequest)
	tooMany := make([]uuid.UUID, maxComicSeriesBatch+1)
	for i := range tooMany {
		tooMany[i] = uuid.New()
	}
	doJSON(t, handler, http.MethodPost, "/api/v1/comics/series/batch", GetComicSeriesBatchRequest{IDs: tooMany}, http.StatusBadRequest)
	// Невалидный UUID в теле — 400 от decodeJSON.
	doJSON(t, handler, http.MethodPost, "/api/v1/comics/series/batch", map[string]any{"ids": []string{"not-a-uuid"}}, http.StatusBadRequest)

	// PUT/GET /api/v1/reading/series-status.
	body = doJSON(t, handler, http.MethodPut, "/api/v1/reading/series-status", map[string]any{
		"seriesId": s1.String(), "status": "want", "deviceId": "dev-web",
	}, http.StatusOK)
	var rec reading.SeriesStatusRecord
	if err := json.Unmarshal(body, &rec); err != nil || rec.SeriesID != s1 || rec.Status != reading.StatusWant {
		t.Fatalf("PUT series-status = %s err=%v", body, err)
	}
	body = doJSON(t, handler, http.MethodGet, "/api/v1/reading/series-status?seriesId="+s1.String(), nil, http.StatusOK)
	_ = json.Unmarshal(body, &rec)
	if rec.Status != reading.StatusWant {
		t.Fatalf("GET series-status = %s", body)
	}
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/series-status?seriesId="+s2.String(), nil, http.StatusNotFound)
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/series-status?seriesId=bad", nil, http.StatusBadRequest)
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/series-status", map[string]any{
		"seriesId": s1.String(), "status": "bogus",
	}, http.StatusBadRequest)
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/series-status", map[string]any{
		"status": "want",
	}, http.StatusBadRequest)

	// Фильтр seriesStatus на GET /api/v1/comics/series.
	doJSON(t, handler, http.MethodGet, "/api/v1/comics/series?seriesStatus=WANT&seriesStatus=done", nil, http.StatusOK)
	if lastQuery.IDs == nil || len(lastQuery.IDs) != 1 || lastQuery.IDs[0] != s1 {
		t.Fatalf("query.IDs for seriesStatus=WANT = %#v, want [%s]", lastQuery.IDs, s1)
	}
	// Статус, которого нет ни у одной серии, даёт не-nil пустой список IDs.
	doJSON(t, handler, http.MethodGet, "/api/v1/comics/series?seriesStatus=reading", nil, http.StatusOK)
	if lastQuery.IDs == nil || len(lastQuery.IDs) != 0 {
		t.Fatalf("query.IDs for unmatched seriesStatus = %#v, want non-nil empty", lastQuery.IDs)
	}
	doJSON(t, handler, http.MethodGet, "/api/v1/comics/series?seriesStatus=none", nil, http.StatusBadRequest)
	doJSON(t, handler, http.MethodGet, "/api/v1/comics/series?seriesStatus=invalid", nil, http.StatusBadRequest)

	// Статус none через PUT удаляет запись, GET отдаёт 404.
	body = doJSON(t, handler, http.MethodPut, "/api/v1/reading/series-status", map[string]any{
		"seriesId": s1.String(), "status": "none",
	}, http.StatusOK)
	_ = json.Unmarshal(body, &rec)
	if rec.Status != reading.StatusNone {
		t.Fatalf("PUT none status = %s, want none", body)
	}
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/series-status?seriesId="+s1.String(), nil, http.StatusNotFound)
}

func TestComicSeriesIssuesBulkStatusAndFilterIntegration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	catalogDB, err := sqlite.Open(t.TempDir()+"/catalog.sqlite", 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = catalogDB.Close() })
	if err := storage.MigrateCatalog(ctx, catalogDB); err != nil {
		t.Fatal(err)
	}

	libraryStore := catalogsqlite.NewLibraryStore(catalogDB)
	pubStore := catalogsqlite.NewPublicationStore(catalogDB)
	root := t.TempDir()
	writeSeriesStatusTestCBZ(t, filepath.Join(root, "Alpha/ComicA 001.cbz"))
	writeSeriesStatusTestCBZ(t, filepath.Join(root, "Alpha/ComicA 002.cbz"))
	writeSeriesStatusTestCBZ(t, filepath.Join(root, "Beta/ComicB 001.cbz"))
	lib := catalog.Library{
		ID: uuid.Must(uuid.NewV7()), Name: "Comics", Kind: catalog.LibraryKindComics,
		SourceType: catalog.SourceTypeFolder, RootPath: root,
		ParserProfile: catalog.ParserProfileComic, Enabled: true,
	}
	if err := libraryStore.Create(ctx, lib); err != nil {
		t.Fatal(err)
	}
	importer := importing.NewService(libraryStore, pubStore, importing.OSFolderScanner{}, catalogcomics.Scanner{States: pubStore}, nil)
	if _, err := importer.ImportLibrary(ctx, catalog.ImportLibraryRequest{LibraryID: lib.ID}); err != nil {
		t.Fatalf("ImportLibrary: %v", err)
	}

	seriesPage, err := pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{lib.ID}, PageSize: 50})
	if err != nil || len(seriesPage.Items) != 2 {
		t.Fatalf("imported series = %d (err=%v), want 2", len(seriesPage.Items), err)
	}
	var alpha, beta catalog.ComicSeries
	for _, s := range seriesPage.Items {
		if s.FolderPath == "Alpha" || s.Name == "Alpha" {
			alpha = s
		} else {
			beta = s
		}
	}
	if alpha.ID == uuid.Nil || beta.ID == uuid.Nil {
		t.Fatalf("series Alpha/Beta not resolved: %+v", seriesPage.Items)
	}

	usersDB, err := sqlite.Open(t.TempDir()+"/users.sqlite", 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = usersDB.Close() })
	if err := storage.MigrateUsers(ctx, usersDB); err != nil {
		t.Fatal(err)
	}
	userService := users.NewService(userssqlite.NewStore(usersDB), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	if err := userService.LoadHasUsers(ctx); err != nil {
		t.Fatal(err)
	}
	readingStore := readingsqlite.NewStore(usersDB)
	readingService := reading.NewService(readingStore, readingStore, nil, 30*time.Minute)
	comicsApp := comicsservice.NewService(pubStore, nil, readingStore)

	handler := New(testLogger(), Dependencies{
		Users:        userService,
		AuthMode:     "auto",
		ReadingState: readingService,
		Importer:     importer,
		Comics:       comicsApp,
	}).Handler()

	// Массово отмечаем все выпуски Alpha как done.
	body := doJSON(t, handler, http.MethodPost, "/api/v1/reading/series/issues/status", map[string]any{
		"seriesId": alpha.ID.String(), "status": "done", "deviceId": "web-1",
	}, http.StatusOK)
	var bulkResp ReadingSeriesIssuesStatusResponse
	if err := json.Unmarshal(body, &bulkResp); err != nil || bulkResp.Updated != 2 {
		t.Fatalf("bulk done response = %s, want updated=2", body)
	}
	alphaIssues, err := pubStore.ListComicSeriesIssues(ctx, alpha.ID)
	if err != nil || len(alphaIssues) != 2 {
		t.Fatalf("ListComicSeriesIssues(alpha) = %d err=%v", len(alphaIssues), err)
	}
	for _, issue := range alphaIssues {
		rec, err := readingService.GetStatus(ctx, uuid.Nil, issue.ID)
		if err != nil || rec.Status != reading.StatusDone {
			t.Fatalf("issue %s status after bulk done = %+v err=%v", issue.ID, rec, err)
		}
	}
	// Явный статус самой серии Alpha от массовой простановки НЕ меняется.
	doJSON(t, handler, http.MethodGet, "/api/v1/reading/series-status?seriesId="+alpha.ID.String(), nil, http.StatusNotFound)

	// Ошибки bulk endpoint: несуществующая серия 404, плохой статус 400.
	doJSON(t, handler, http.MethodPost, "/api/v1/reading/series/issues/status", map[string]any{
		"seriesId": uuid.New().String(), "status": "done",
	}, http.StatusNotFound)
	doJSON(t, handler, http.MethodPost, "/api/v1/reading/series/issues/status", map[string]any{
		"seriesId": alpha.ID.String(), "status": "invalid",
	}, http.StatusBadRequest)

	// Ставим явный статус серии Beta = want и фильтруем серии по seriesStatus.
	doJSON(t, handler, http.MethodPut, "/api/v1/reading/series-status", map[string]any{
		"seriesId": beta.ID.String(), "status": "want",
	}, http.StatusOK)
	body = doJSON(t, handler, http.MethodGet, "/api/v1/comics/series?seriesStatus=want", nil, http.StatusOK)
	var seriesList catalog.ComicSeriesPage
	if err := json.Unmarshal(body, &seriesList); err != nil {
		t.Fatal(err)
	}
	if seriesList.Total != 1 || len(seriesList.Items) != 1 || seriesList.Items[0].ID != beta.ID || seriesList.HasMore {
		t.Fatalf("seriesStatus=want page = %+v, want only Beta total=1", seriesList)
	}
	// Фильтр по выпускному статусу чтения (done у выпусков Alpha) не путается с явным статусом серии.
	body = doJSON(t, handler, http.MethodGet, "/api/v1/comics/series?seriesStatus=done", nil, http.StatusOK)
	_ = json.Unmarshal(body, &seriesList)
	if seriesList.Total != 0 || len(seriesList.Items) != 0 || seriesList.Items == nil {
		t.Fatalf("seriesStatus=done page = %+v, want empty non-nil items", seriesList)
	}

	// Сброс массового статуса (none) снимает done с выпусков Alpha.
	body = doJSON(t, handler, http.MethodPost, "/api/v1/reading/series/issues/status", map[string]any{
		"seriesId": alpha.ID.String(), "status": "none",
	}, http.StatusOK)
	_ = json.Unmarshal(body, &bulkResp)
	if bulkResp.Updated != 2 {
		t.Fatalf("bulk none response = %+v, want updated=2", bulkResp)
	}
	readSet, _ := readingService.ReadSet(ctx, uuid.Nil)
	if len(readSet) != 0 {
		t.Fatalf("read_marks after bulk none = %v, want empty", readSet)
	}
	// И явный статус Beta при этом не сбросился.
	rec, err := readingService.GetSeriesStatus(ctx, uuid.Nil, beta.ID)
	if err != nil || rec.Status != reading.StatusWant {
		t.Fatalf("Beta series status after bulk none = %+v err=%v", rec, err)
	}

	// Batch серий возвращает элементы в порядке запроса и пропускает пропавшие ID.
	missing := uuid.New()
	body = doJSON(t, handler, http.MethodPost, "/api/v1/comics/series/batch", map[string]any{
		"ids": []string{beta.ID.String(), missing.String(), alpha.ID.String(), beta.ID.String()},
	}, http.StatusOK)
	var batchResp GetComicSeriesBatchResponse
	_ = json.Unmarshal(body, &batchResp)
	if len(batchResp.Items) != 2 || batchResp.Items[0].ID != beta.ID || batchResp.Items[1].ID != alpha.ID {
		t.Fatalf("batch order = %+v, want [Beta Alpha]", batchResp.Items)
	}
}

func writeSeriesStatusTestCBZ(t *testing.T, path string) {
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
