package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/enrich"
	"bookcatalog/internal/jobs"
)

func TestCreateLibrary(t *testing.T) {
	t.Parallel()

	repository := &fakeLibraryRepository{}
	service := catalog.NewService(repository)
	handler := New(testLogger(), Dependencies{Catalog: service}).Handler()

	requestBody := []byte(`{
		"name": "Own books",
		"kind": "books",
		"sourceType": "folder",
		"rootPath": "library/own"
	}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s", response.Code, http.StatusCreated, response.Body.String())
	}

	var library catalog.Library
	if err := json.NewDecoder(response.Body).Decode(&library); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if library.ID.Version() != 7 {
		t.Errorf("ID UUID version = %d, want 7", library.ID.Version())
	}
	if library.Name != "Own books" || library.Kind != catalog.LibraryKindBooks || !library.Enabled {
		t.Errorf("created library = %+v", library)
	}
	if library.CreatedAt.IsZero() || library.UpdatedAt.IsZero() {
		t.Errorf("timestamps are not set: %+v", library)
	}
	if len(repository.created) != 1 {
		t.Fatalf("repository received %d creates, want 1", len(repository.created))
	}
}

func TestCreateLibraryReturnsValidationError(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{
		Catalog: catalog.NewService(&fakeLibraryRepository{}),
	}).Handler()
	requestBody := []byte(`{
		"name": "Broken",
		"kind": "books",
		"sourceType": "inpx",
		"rootPath": "library/broken"
	}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
	var body map[string]string
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["error"] == "" {
		t.Error("validation error is empty")
	}
}

func TestCreateLibraryRejectsUnknownJSONField(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{
		Catalog: catalog.NewService(&fakeLibraryRepository{}),
	}).Handler()
	requestBody := []byte(`{
		"name": "Own",
		"kind": "books",
		"sourceType": "folder",
		"rootPath": "library/own",
		"unknown": true
	}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestListLibraries(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	createdAt := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	repository := &fakeLibraryRepository{
		libraries: []catalog.Library{{
			ID:         libraryID,
			Name:       "Flibusta",
			Kind:       catalog.LibraryKindBooks,
			SourceType: catalog.SourceTypeINPX,
			RootPath:   `\\library\flibusta`,
			Enabled:    true,
			CreatedAt:  createdAt,
			UpdatedAt:  createdAt,
		}},
	}
	handler := New(testLogger(), Dependencies{
		Catalog: catalog.NewService(repository),
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body struct {
		Items []catalog.Library `json:"items"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 1 {
		t.Fatalf("items = %d, want 1", len(body.Items))
	}
	if body.Items[0].ID != libraryID {
		t.Errorf("ID = %s, want %s", body.Items[0].ID, libraryID)
	}
}

func TestListLibrariesFiltersByKind(t *testing.T) {
	t.Parallel()

	booksID := uuid.Must(uuid.NewV7())
	comicsID := uuid.Must(uuid.NewV7())
	repository := &fakeLibraryRepository{
		libraries: []catalog.Library{
			{ID: comicsID, Name: "Comics", Kind: catalog.LibraryKindComics},
			{ID: booksID, Name: "Flibusta", Kind: catalog.LibraryKindBooks},
		},
	}
	handler := New(testLogger(), Dependencies{
		Catalog: catalog.NewService(repository),
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries?kind=books", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body struct {
		Items []catalog.Library `json:"items"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].ID != booksID {
		t.Fatalf("items = %+v, want only books library %s", body.Items, booksID)
	}
}

func TestListLibrariesRejectsUnknownKind(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{
		Catalog: catalog.NewService(&fakeLibraryRepository{}),
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries?kind=manga", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestListLibrariesReturnsEmptyArray(t *testing.T) {
	t.Parallel()
	handler := New(testLogger(), Dependencies{
		Catalog: catalog.NewService(&fakeLibraryRepository{}),
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if body := response.Body.String(); body != "{\"items\":[]}\n" {
		t.Errorf("body = %q, want empty items array", body)
	}
}

func TestListLibrariesMapsRepositoryError(t *testing.T) {
	t.Parallel()

	repository := &fakeLibraryRepository{listErr: errors.New("database unavailable")}
	handler := New(testLogger(), Dependencies{
		Catalog: catalog.NewService(repository),
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusInternalServerError)
	}
}

func TestCleanupLibraryEndpoint(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	maintenance := &fakeMaintenanceRepository{
		cleanupResult: catalog.CleanupResult{
			RemovedPublications: 10,
			RemovedMediaFiles:   8,
			RemovedGenerations:  2,
			RemovedScanIssues:   3,
			RemovedContributors: 1,
		},
	}
	repository := &fakeLibraryRepository{libraries: []catalog.Library{{ID: libraryID}}}
	service := catalog.NewService(repository, maintenance)
	jobsManager := jobs.NewManager(testLogger(), 0)
	handler := New(testLogger(), Dependencies{Catalog: service, Jobs: jobsManager}).Handler()
	requestBody := []byte(`{"libraryId":"` + libraryID.String() + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/cleanup", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	var body jobs.Job
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Kind != jobs.KindLibraryCleanup {
		t.Errorf("job kind = %q, want %q", body.Kind, jobs.KindLibraryCleanup)
	}

	final := waitForHTTPJob(t, jobsManager, body.ID)
	if final.Status != jobs.StatusSucceeded {
		t.Fatalf("job status = %q, want succeeded; error = %q", final.Status, final.Error)
	}
	resultJSON, err := json.Marshal(final.Result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	var cleanupResult catalog.CleanupResult
	if err := json.Unmarshal(resultJSON, &cleanupResult); err != nil {
		t.Fatalf("decode cleanup result: %v", err)
	}
	if cleanupResult.RemovedPublications != 10 || cleanupResult.RemovedScanIssues != 3 {
		t.Errorf("response = %+v", cleanupResult)
	}
	if maintenance.cleanupLibraryID != libraryID {
		t.Errorf("cleanup library ID = %s, want %s", maintenance.cleanupLibraryID, libraryID)
	}
}

func TestDeleteLibraryEndpoint(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	maintenance := &fakeMaintenanceRepository{}
	repository := &fakeLibraryRepository{libraries: []catalog.Library{{ID: libraryID, Name: "Own books"}}}
	service := catalog.NewService(repository, maintenance)
	jobsManager := jobs.NewManager(testLogger(), 0)
	handler := New(testLogger(), Dependencies{Catalog: service, Jobs: jobsManager}).Handler()
	requestBody := []byte(`{
		"libraryId": "` + libraryID.String() + `",
		"confirm": "Own books"
	}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/delete", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	var body jobs.Job
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	final := waitForHTTPJob(t, jobsManager, body.ID)
	if final.Status != jobs.StatusSucceeded {
		t.Fatalf("job status = %q, want succeeded; error = %q", final.Status, final.Error)
	}
	if maintenance.deletedLibraryID != libraryID {
		t.Errorf("deleted library ID = %s, want %s", maintenance.deletedLibraryID, libraryID)
	}
}

func TestDeleteLibraryDoesNotWaitForFileHashing(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	maintenance := &fakeMaintenanceRepository{}
	repository := &fakeLibraryRepository{libraries: []catalog.Library{{ID: libraryID, Name: "Empty"}}}
	service := catalog.NewService(repository, maintenance)
	jobsManager := jobs.NewManager(testLogger(), 0)
	hasher := &blockingEnricher{started: make(chan struct{}), release: make(chan struct{})}
	handler := New(testLogger(), Dependencies{
		Catalog:  service,
		Jobs:     jobsManager,
		Enricher: hasher,
	}).Handler()

	hashResponse := httptest.NewRecorder()
	hashRequest := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/enrich", bytes.NewReader(
		[]byte(`{"libraryId":"`+libraryID.String()+`"}`),
	))
	handler.ServeHTTP(hashResponse, hashRequest)
	if hashResponse.Code != http.StatusAccepted {
		t.Fatalf("hash status = %d, want %d", hashResponse.Code, http.StatusAccepted)
	}
	var hashJob jobs.Job
	if err := json.NewDecoder(hashResponse.Body).Decode(&hashJob); err != nil {
		t.Fatalf("decode hash response: %v", err)
	}
	select {
	case <-hasher.started:
	case <-time.After(5 * time.Second):
		t.Fatal("hash job did not start")
	}
	released := false
	defer func() {
		if !released {
			close(hasher.release)
		}
	}()

	deleteResponse := httptest.NewRecorder()
	deleteRequest := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/delete", bytes.NewReader(
		[]byte(`{"libraryId":"`+libraryID.String()+`","confirm":"Empty"}`),
	))
	handler.ServeHTTP(deleteResponse, deleteRequest)
	if deleteResponse.Code != http.StatusAccepted {
		t.Fatalf("delete status = %d, want %d", deleteResponse.Code, http.StatusAccepted)
	}
	var deleteJob jobs.Job
	if err := json.NewDecoder(deleteResponse.Body).Decode(&deleteJob); err != nil {
		t.Fatalf("decode delete response: %v", err)
	}
	final := waitForHTTPJob(t, jobsManager, deleteJob.ID)
	if final.Status != jobs.StatusSucceeded {
		t.Fatalf("delete job status = %q, want succeeded; error = %q", final.Status, final.Error)
	}
	if maintenance.deletedLibraryID != libraryID {
		t.Errorf("deleted library ID = %s, want %s", maintenance.deletedLibraryID, libraryID)
	}

	close(hasher.release)
	released = true
	waitForHTTPJob(t, jobsManager, hashJob.ID)
}

func TestDeleteLibraryRequiresLibraryNameConfirmation(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	service := catalog.NewService(&fakeLibraryRepository{
		libraries: []catalog.Library{{ID: libraryID, Name: "Own books"}},
	}, &fakeMaintenanceRepository{})
	handler := New(testLogger(), Dependencies{Catalog: service}).Handler()
	requestBody := []byte(`{
		"libraryId": "` + libraryID.String() + `",
		"confirm": "Another library"
	}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/delete", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

type blockingEnricher struct {
	started chan struct{}
	release chan struct{}
}

func (enricher *blockingEnricher) EnrichLibrary(ctx context.Context, _ uuid.UUID, _ enrich.ProgressFunc) (enrich.Result, error) {
	close(enricher.started)
	select {
	case <-enricher.release:
		return enrich.Result{}, nil
	case <-ctx.Done():
		return enrich.Result{}, ctx.Err()
	}
}

type fakeMaintenanceRepository struct {
	cleanupResult    catalog.CleanupResult
	cleanupErr       error
	deleteErr        error
	cleanupLibraryID uuid.UUID
	deletedLibraryID uuid.UUID
}

func (repository *fakeMaintenanceRepository) CleanupLibrary(_ context.Context, libraryID uuid.UUID) (catalog.CleanupResult, error) {
	repository.cleanupLibraryID = libraryID
	return repository.cleanupResult, repository.cleanupErr
}

func (repository *fakeMaintenanceRepository) DeleteLibrary(_ context.Context, libraryID uuid.UUID) error {
	repository.deletedLibraryID = libraryID
	return repository.deleteErr
}

func (repository *fakeMaintenanceRepository) CleanupImportGenerations(context.Context, catalog.ImportGenerationCleanupRequest) (int64, error) {
	return 0, repository.cleanupErr
}

func (repository *fakeMaintenanceRepository) CleanupScanIssues(context.Context, catalog.ScanIssueCleanupRequest) (int64, error) {
	return 0, repository.cleanupErr
}

type fakeLibraryRepository struct {
	libraries []catalog.Library
	created   []catalog.Library
	listErr   error
	getErr    error
	createErr error
}

func (repository *fakeLibraryRepository) List(context.Context) ([]catalog.Library, error) {
	return repository.libraries, repository.listErr
}

func (repository *fakeLibraryRepository) ListByKind(_ context.Context, kind catalog.LibraryKind) ([]catalog.Library, error) {
	if repository.listErr != nil {
		return nil, repository.listErr
	}
	filtered := make([]catalog.Library, 0)
	for _, library := range repository.libraries {
		if library.Kind == kind {
			filtered = append(filtered, library)
		}
	}
	return filtered, nil
}

func (repository *fakeLibraryRepository) Get(_ context.Context, id uuid.UUID) (catalog.Library, error) {
	if repository.getErr != nil {
		return catalog.Library{}, repository.getErr
	}
	for _, library := range repository.libraries {
		if library.ID == id {
			return library, nil
		}
	}
	return catalog.Library{}, catalog.ErrLibraryNotFound
}

func (repository *fakeLibraryRepository) Create(_ context.Context, library catalog.Library) error {
	repository.created = append(repository.created, library)
	return repository.createErr
}

func (repository *fakeLibraryRepository) Update(_ context.Context, library catalog.Library) error {
	for index := range repository.libraries {
		if repository.libraries[index].ID == library.ID {
			repository.libraries[index] = library
			return nil
		}
	}
	return catalog.ErrLibraryNotFound
}
