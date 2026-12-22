package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/jobs"
)

func TestImportLibrary(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	generationID := uuid.Must(uuid.NewV7())
	finishedAt := time.Now().UTC()
	importer := &fakeImporter{
		result: catalog.ImportResult{
			Generation: catalog.ImportGeneration{
				ID:         generationID,
				LibraryID:  libraryID,
				Revision:   1,
				Status:     catalog.GenerationStatusPublished,
				StartedAt:  time.Now().UTC(),
				FinishedAt: &finishedAt,
			},
			ImportedCount: 2,
		},
	}
	jobsManager := jobs.NewManager(testLogger(), 0)
	handler := New(testLogger(), Dependencies{Importer: importer, Jobs: jobsManager}).Handler()
	requestBody := []byte(`{
		"libraryId": "` + libraryID.String() + `",
		"options": {
			"formats": ["FB2"],
			"includeSubdirectories": false
		}
	}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/import", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d; body: %s", response.Code, http.StatusAccepted, response.Body.String())
	}
	var body jobs.Job
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Kind != jobs.KindLibraryImport || body.LibraryID == nil || *body.LibraryID != libraryID {
		t.Errorf("job = %+v", body)
	}

	final := waitForHTTPJob(t, jobsManager, body.ID)
	if final.Status != jobs.StatusSucceeded {
		t.Fatalf("job status = %q, want succeeded; error = %q", final.Status, final.Error)
	}
	resultJSON, err := json.Marshal(final.Result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	var importResult catalog.ImportResult
	if err := json.Unmarshal(resultJSON, &importResult); err != nil {
		t.Fatalf("decode import result: %v", err)
	}
	if importResult.Generation.ID != generationID || importResult.ImportedCount != 2 {
		t.Errorf("import result = %+v", importResult)
	}

	received := importer.importRequest
	if received.LibraryID != libraryID {
		t.Errorf("request libraryId = %s, want %s", received.LibraryID, libraryID)
	}
	if len(received.Options.Formats) != 1 || received.Options.Formats[0] != "FB2" {
		t.Errorf("request formats = %+v", received.Options.Formats)
	}
	if received.Options.IncludeSubdirectories == nil || *received.Options.IncludeSubdirectories {
		t.Errorf("includeSubdirectories = %+v, want explicit false", received.Options.IncludeSubdirectories)
	}
}

func TestImportLibraryRequiresLibraryID(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Importer: &fakeImporter{}}).Handler()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/import", bytes.NewReader([]byte(`{}`)))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestImportLibraryRejectsUnknownJSONField(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	handler := New(testLogger(), Dependencies{Importer: &fakeImporter{}}).Handler()
	requestBody := []byte(`{
		"libraryId": "` + libraryID.String() + `",
		"libid": "` + libraryID.String() + `"
	}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/import", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestImportLibraryReturnsNotFoundJobFailure(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	jobsManager := jobs.NewManager(testLogger(), 0)
	handler := New(testLogger(), Dependencies{
		Importer: &fakeImporter{err: catalog.ErrLibraryNotFound},
		Jobs:     jobsManager,
	}).Handler()
	requestBody := []byte(`{"libraryId":"` + libraryID.String() + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/import", bytes.NewReader(requestBody))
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
	if final.Status != jobs.StatusFailed {
		t.Fatalf("job status = %q, want failed", final.Status)
	}
}

func TestImportLibraryRejectsParallelImportOfSameLibrary(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	release := make(chan struct{})
	importer := &fakeImporter{
		run: func(ctx context.Context) error {
			<-release
			return nil
		},
	}
	jobsManager := jobs.NewManager(testLogger(), 0)
	handler := New(testLogger(), Dependencies{Importer: importer, Jobs: jobsManager}).Handler()
	requestBody := []byte(`{"libraryId":"` + libraryID.String() + `"}`)
	defer close(release)

	first := httptest.NewRecorder()
	handler.ServeHTTP(first, httptest.NewRequest(http.MethodPost, "/api/v1/libraries/import", bytes.NewReader(requestBody)))
	if first.Code != http.StatusAccepted {
		t.Fatalf("first status = %d, want %d", first.Code, http.StatusAccepted)
	}

	second := httptest.NewRecorder()
	handler.ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/api/v1/libraries/import", bytes.NewReader(requestBody)))
	if second.Code != http.StatusConflict {
		t.Fatalf("second status = %d, want %d", second.Code, http.StatusConflict)
	}
}

func TestListPublicationsParsesQuery(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())
	importer := &fakeImporter{
		page: catalog.PublicationPage{
			Items: []catalog.Publication{{
				ID:            publicationID,
				LibraryID:     libraryID,
				SourceItemKey: "books/One.fb2",
				Title:         "One",
				SortTitle:     "one",
			}},
			Page:     2,
			PageSize: 25,
			HasMore:  true,
		},
	}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
	target := "/api/v1/libraries/publications" +
		"?libraryId=" + libraryID.String() +
		"&query=one&format=fb2&sort=title&order=desc&page=2&pageSize=25"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body catalog.PublicationPage
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].ID != publicationID || !body.HasMore {
		t.Errorf("response = %+v", body)
	}

	query := importer.publicationQuery
	if !slices.Equal(query.LibraryIDs, []uuid.UUID{libraryID}) || query.Search != "one" ||
		!slices.Equal(query.Formats, []string{"fb2"}) ||
		query.Sort != catalog.PublicationSortTitle || query.Order != catalog.SortOrderDescending ||
		query.Page != 2 || query.PageSize != 25 {
		t.Errorf("query = %+v", query)
	}
}

func TestListPublicationsUsesStableDefaults(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	importer := &fakeImporter{page: catalog.PublicationPage{Items: []catalog.Publication{}}}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
	target := "/api/v1/libraries/publications?libraryId=" + libraryID.String()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	query := importer.publicationQuery
	if query.Sort != catalog.PublicationSortID ||
		query.Order != catalog.SortOrderAscending ||
		query.Page != 1 ||
		query.PageSize != catalog.DefaultPublicationLimit {
		t.Errorf("default query = %+v", query)
	}
}

func TestListPublicationsParsesCursorMode(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	importer := &fakeImporter{page: catalog.PublicationPage{
		Items:      []catalog.Publication{},
		PageSize:   25,
		HasMore:    true,
		NextCursor: "next-cursor",
	}}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
	target := "/api/v1/libraries/publications" +
		"?libraryId=" + libraryID.String() +
		"&pageSize=25&cursor=opaque-cursor"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	query := importer.publicationQuery
	if query.Cursor != "opaque-cursor" || query.Page != 0 || query.PageSize != 25 {
		t.Errorf("cursor query = %+v", query)
	}
}

func TestListPublicationsWithoutLibraryIDReturnsAllLibraries(t *testing.T) {
	t.Parallel()

	importer := &fakeImporter{page: catalog.PublicationPage{
		Items:    []catalog.Publication{},
		Page:     1,
		PageSize: catalog.DefaultPublicationLimit,
	}}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries/publications", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if len(importer.publicationQuery.LibraryIDs) != 0 {
		t.Errorf("LibraryIDs = %v, want empty for all libraries", importer.publicationQuery.LibraryIDs)
	}
}

func TestListPublicationsRejectsPageAndCursorTogether(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	handler := New(testLogger(), Dependencies{Importer: &fakeImporter{}}).Handler()
	target := "/api/v1/libraries/publications" +
		"?libraryId=" + libraryID.String() +
		"&page=2&pageSize=25&cursor=opaque-cursor"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestListPublicationsRejectsInvalidPagination(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	tests := []string{
		"page=0",
		"page=-1",
		"page=invalid",
		"pageSize=0",
		"pageSize=-1",
		"pageSize=invalid",
	}

	for _, invalid := range tests {
		t.Run(invalid, func(t *testing.T) {
			t.Parallel()

			handler := New(testLogger(), Dependencies{Importer: &fakeImporter{}}).Handler()
			target := "/api/v1/libraries/publications?libraryId=" + libraryID.String() + "&" + invalid
			request := httptest.NewRequest(http.MethodGet, target, nil)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestListPublicationsRejectsInvalidLibraryID(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Importer: &fakeImporter{}}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries/publications?libraryId=not-a-uuid", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestListPublicationsRejectsInvalidSort(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	handler := New(testLogger(), Dependencies{Importer: &fakeImporter{}}).Handler()
	target := "/api/v1/libraries/publications?libraryId=" + libraryID.String() + "&sort=size"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestListPublicationsMapsError(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	handler := New(testLogger(), Dependencies{
		Importer: &fakeImporter{listErr: errors.New("database unavailable")},
	}).Handler()
	target := "/api/v1/libraries/publications?libraryId=" + libraryID.String()
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusInternalServerError)
	}
}

func TestListGenerationsParsesQuery(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	generationID := uuid.Must(uuid.NewV7())
	startedAt := time.Now().UTC()
	importer := &fakeImporter{
		generationPage: catalog.ImportGenerationPage{
			Items: []catalog.ImportGeneration{{
				ID:        generationID,
				LibraryID: libraryID,
				Revision:  2,
				Status:    catalog.GenerationStatusPublished,
				StartedAt: startedAt,
			}},
			Page:     1,
			PageSize: 10,
			HasMore:  false,
		},
	}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
	target := "/api/v1/libraries/generations?libraryId=" + libraryID.String() + "&page=1&pageSize=10"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body catalog.ImportGenerationPage
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].ID != generationID {
		t.Errorf("response = %+v", body)
	}
	query := importer.generationQuery
	if query.LibraryID != libraryID || query.Page != 1 || query.PageSize != 10 {
		t.Errorf("query = %+v", query)
	}
}

func TestListGenerationsRejectsInvalidLibraryID(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Importer: &fakeImporter{}}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries/generations?libraryId=not-a-uuid", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestListScanIssuesParsesQuery(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	generationID := uuid.Must(uuid.NewV7())
	issueID := uuid.Must(uuid.NewV7())
	createdAt := time.Now().UTC()
	importer := &fakeImporter{
		scanPage: catalog.ScanIssuePage{
			Items: []catalog.ScanIssue{{
				ID:           issueID,
				LibraryID:    libraryID,
				GenerationID: &generationID,
				Path:         "broken.fb2",
				Code:         "metadata_parse_error",
				Message:      "invalid XML",
				CreatedAt:    createdAt,
			}},
			Page:     2,
			PageSize: 10,
			HasMore:  false,
		},
	}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
	target := "/api/v1/libraries/issues" +
		"?libraryId=" + libraryID.String() +
		"&generationId=" + generationID.String() +
		"&page=2&pageSize=10"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body catalog.ScanIssuePage
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].ID != issueID {
		t.Errorf("response = %+v", body)
	}
	query := importer.scanIssueQuery
	if query.LibraryID != libraryID || query.GenerationID != generationID || query.Page != 2 || query.PageSize != 10 {
		t.Errorf("query = %+v", query)
	}
}

func TestListScanIssuesRejectsInvalidGenerationID(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Importer: &fakeImporter{}}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries/issues?generationId=not-a-uuid", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestCleanupImportGenerationsEndpoint(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	importer := &fakeImporter{cleanupRemoved: 3}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
	requestBody := []byte(`{"libraryId":"` + libraryID.String() + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/generations/cleanup", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body map[string]int64
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["removed"] != 3 {
		t.Errorf("removed = %d, want 3", body["removed"])
	}
	if importer.cleanupGenerationRequest.LibraryID != libraryID {
		t.Errorf("request = %+v", importer.cleanupGenerationRequest)
	}
}

func TestCleanupScanIssuesEndpoint(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	importer := &fakeImporter{cleanupRemoved: 2}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
	requestBody := []byte(`{"libraryId":"` + libraryID.String() + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/issues/cleanup", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body map[string]int64
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["removed"] != 2 {
		t.Errorf("removed = %d, want 2", body["removed"])
	}
	if importer.cleanupIssueRequest.LibraryID != libraryID {
		t.Errorf("request = %+v", importer.cleanupIssueRequest)
	}
}

func TestCleanupScanIssuesRequiresFilter(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Importer: &fakeImporter{}}).Handler()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/issues/cleanup", bytes.NewReader([]byte(`{}`)))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

type fakeImporter struct {
	result                   catalog.ImportResult
	err                      error
	run                      func(ctx context.Context) error
	page                     catalog.PublicationPage
	listErr                  error
	scanPage                 catalog.ScanIssuePage
	scanErr                  error
	generationPage           catalog.ImportGenerationPage
	generationErr            error
	cleanupResult            catalog.CleanupResult
	cleanupRemoved           int64
	cleanupErr               error
	cleanupGenerationRequest catalog.ImportGenerationCleanupRequest
	cleanupIssueRequest      catalog.ScanIssueCleanupRequest
	importRequest            catalog.ImportLibraryRequest
	publicationQuery         catalog.PublicationQuery
	generationQuery          catalog.ImportGenerationQuery
	scanIssueQuery           catalog.ScanIssueQuery
	importStatuses           []catalog.ImportStatus
	libraryStats             catalog.LibraryStats
	statsErr                 error
	nextPublication          catalog.Publication
	nextErr                  error
	// statsHasDeadline/listHasDeadline фиксируют наличие дедлайна у
	// контекста запроса: тяжёлые аналитические endpoint'ы освобождены
	// от API-таймаута.
	statsHasDeadline bool
	listHasDeadline  bool
}

func (importer *fakeImporter) ImportStatuses(_ context.Context) []catalog.ImportStatus {
	return importer.importStatuses
}

func (importer *fakeImporter) LibraryStats(ctx context.Context, _ uuid.UUID) (catalog.LibraryStats, error) {
	_, importer.statsHasDeadline = ctx.Deadline()
	return importer.libraryStats, importer.statsErr
}

func (importer *fakeImporter) ImportLibrary(ctx context.Context, request catalog.ImportLibraryRequest) (catalog.ImportResult, error) {
	importer.importRequest = request
	if importer.run != nil {
		if err := importer.run(ctx); err != nil {
			return catalog.ImportResult{}, err
		}
	}
	return importer.result, importer.err
}

func (importer *fakeImporter) ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	_, importer.listHasDeadline = ctx.Deadline()
	importer.publicationQuery = query
	return importer.page, importer.listErr
}

func (importer *fakeImporter) GetPublication(_ context.Context, id uuid.UUID) (catalog.Publication, error) {
	for _, publication := range importer.page.Items {
		if publication.ID == id {
			return publication, nil
		}
	}
	return catalog.Publication{}, catalog.ErrPublicationNotFound
}

func (importer *fakeImporter) NextInSeries(_ context.Context, _ uuid.UUID) (catalog.Publication, error) {
	if importer.nextErr != nil {
		return catalog.Publication{}, importer.nextErr
	}
	if importer.nextPublication.ID != uuid.Nil {
		return importer.nextPublication, nil
	}
	return catalog.Publication{}, catalog.ErrNoNextInSeries
}

func (importer *fakeImporter) ListPublicationsByIDs(_ context.Context, ids []uuid.UUID) ([]catalog.Publication, error) {
	publications := make([]catalog.Publication, 0, len(ids))
	for _, id := range ids {
		for _, publication := range importer.page.Items {
			if publication.ID == id {
				publications = append(publications, publication)
			}
		}
	}
	return publications, nil
}

func (importer *fakeImporter) GetMediaFile(_ context.Context, fileID uuid.UUID) (catalog.MediaFile, error) {
	for _, publication := range importer.page.Items {
		if publication.File != nil && publication.File.ID == fileID {
			return *publication.File, nil
		}
	}
	return catalog.MediaFile{}, catalog.ErrMediaFileNotFound
}

func (importer *fakeImporter) RefreshAvailability(_ context.Context, libraryID uuid.UUID) (catalog.AvailabilityRefreshResult, error) {
	return catalog.AvailabilityRefreshResult{LibraryID: libraryID}, importer.err
}

func (importer *fakeImporter) ListGenerations(_ context.Context, query catalog.ImportGenerationQuery) (catalog.ImportGenerationPage, error) {
	importer.generationQuery = query
	return importer.generationPage, importer.generationErr
}

func (importer *fakeImporter) ListScanIssues(_ context.Context, query catalog.ScanIssueQuery) (catalog.ScanIssuePage, error) {
	importer.scanIssueQuery = query
	return importer.scanPage, importer.scanErr
}

func (importer *fakeImporter) CleanupImportGenerations(_ context.Context, request catalog.ImportGenerationCleanupRequest) (int64, error) {
	importer.cleanupGenerationRequest = request
	return importer.cleanupRemoved, importer.cleanupErr
}

func (importer *fakeImporter) CleanupScanIssues(_ context.Context, request catalog.ScanIssueCleanupRequest) (int64, error) {
	importer.cleanupIssueRequest = request
	return importer.cleanupRemoved, importer.cleanupErr
}
