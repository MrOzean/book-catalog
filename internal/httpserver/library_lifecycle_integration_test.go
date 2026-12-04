package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/catalog/search"
	catalogstore "bookcatalog/internal/catalog/sqlite"
	"bookcatalog/internal/filehash"
	"bookcatalog/internal/jobs"
	"bookcatalog/internal/storage"
	storagesqlite "bookcatalog/internal/storage/sqlite"
)

// Проверяет весь пустой жизненный цикл через HTTP и настоящие SQLite/Bleve:
// после завершения импорта и автоматического хэширования активных задач нет,
// поэтому удаление обязано стартовать немедленно и завершаться успешно.
func TestEmptyLibraryImportDeleteLifecycle(t *testing.T) {
	for _, test := range []struct {
		name           string
		missingRoot    bool
		expectedImport jobs.Status
	}{
		{name: "existing empty root", expectedImport: jobs.StatusSucceeded},
		{name: "missing root", missingRoot: true, expectedImport: jobs.StatusFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			harness := newLibraryLifecycleHarness(t)
			rootPath := filepath.Join(harness.tempDir, "library")
			if !test.missingRoot {
				if err := os.MkdirAll(rootPath, 0o755); err != nil {
					t.Fatalf("create library root: %v", err)
				}
			}

			var library catalog.Library
			harness.request(t, http.MethodPost, "/api/v1/libraries", map[string]any{
				"name":       "Empty",
				"kind":       "books",
				"sourceType": "folder",
				"rootPath":   rootPath,
			}, http.StatusCreated, &library)

			var importJob jobs.Job
			harness.request(t, http.MethodPost, "/api/v1/libraries/import", map[string]any{
				"libraryId": library.ID,
			}, http.StatusAccepted, &importJob)
			finalImport := waitForHTTPJob(t, harness.jobs, importJob.ID)
			if finalImport.Status != test.expectedImport {
				t.Fatalf("import status = %q, want %q; error = %q",
					finalImport.Status, test.expectedImport, finalImport.Error)
			}
			harness.waitForNoActiveJobs(t)

			var deleteJob jobs.Job
			harness.request(t, http.MethodPost, "/api/v1/libraries/delete", map[string]any{
				"libraryId": library.ID,
				"confirm":   library.Name,
			}, http.StatusAccepted, &deleteJob)
			if deleteJob.Status != jobs.StatusRunning {
				t.Fatalf("delete status at submission = %q, want running with an idle queue", deleteJob.Status)
			}
			finalDelete := waitForHTTPJob(t, harness.jobs, deleteJob.ID)
			if finalDelete.Status != jobs.StatusSucceeded {
				t.Fatalf("delete status = %q, want succeeded; error = %q", finalDelete.Status, finalDelete.Error)
			}
			if _, err := harness.libraries.Get(context.Background(), library.ID); !errors.Is(err, catalog.ErrLibraryNotFound) {
				t.Fatalf("Get(deleted library) error = %v, want ErrLibraryNotFound", err)
			}
		})
	}
}

type libraryLifecycleHarness struct {
	tempDir   string
	handler   http.Handler
	jobs      *jobs.Manager
	libraries *catalogstore.LibraryStore
}

func newLibraryLifecycleHarness(t *testing.T) *libraryLifecycleHarness {
	t.Helper()
	tempDir := t.TempDir()
	database, err := storagesqlite.Open(filepath.Join(tempDir, "catalog.sqlite"), 2)
	if err != nil {
		t.Fatalf("open catalog database: %v", err)
	}
	if err := storage.MigrateCatalog(context.Background(), database); err != nil {
		_ = database.Close()
		t.Fatalf("migrate catalog database: %v", err)
	}

	libraryStore := catalogstore.NewLibraryStore(database)
	publicationStore := catalogstore.NewPublicationStore(database)
	engine, err := search.Open(filepath.Join(tempDir, "search", "publications.bleve"))
	if err != nil {
		_ = database.Close()
		t.Fatalf("open search engine: %v", err)
	}
	searchService := search.NewService(engine, publicationStore, libraryStore)
	importer := importing.NewService(
		libraryStore,
		publicationStore,
		importing.OSFolderScanner{},
		importing.OSINPXScanner{},
		searchService,
	)
	jobsManager := jobs.NewManager(testLogger(), 0)
	handler := New(testLogger(), Dependencies{
		Catalog:    catalog.NewService(libraryStore, publicationStore),
		Importer:   importer,
		Search:     searchService,
		FileHasher: filehash.NewService(publicationStore, libraryStore, nil),
		Jobs:       jobsManager,
	}).Handler()
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		jobsManager.Stop(stopCtx)
		_ = engine.Close()
		_ = database.Close()
	})

	return &libraryLifecycleHarness{
		tempDir:   tempDir,
		handler:   handler,
		jobs:      jobsManager,
		libraries: libraryStore,
	}
}

func (harness *libraryLifecycleHarness) request(
	t *testing.T,
	method string,
	path string,
	body any,
	expectedStatus int,
	target any,
) {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	request := httptest.NewRequest(method, path, bytes.NewReader(encoded))
	response := httptest.NewRecorder()
	harness.handler.ServeHTTP(response, request)
	if response.Code != expectedStatus {
		t.Fatalf("%s %s status = %d, want %d; body: %s",
			method, path, response.Code, expectedStatus, response.Body.String())
	}
	if err := json.NewDecoder(response.Body).Decode(target); err != nil {
		t.Fatalf("decode %s %s response: %v", method, path, err)
	}
}

func (harness *libraryLifecycleHarness) waitForNoActiveJobs(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		active := false
		for _, job := range harness.jobs.List(jobs.Filter{}) {
			if job.Status == jobs.StatusQueued || job.Status == jobs.StatusRunning {
				active = true
				break
			}
		}
		if !active {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("jobs remained active: %+v", harness.jobs.List(jobs.Filter{}))
}
