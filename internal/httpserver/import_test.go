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
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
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

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", response.Code, http.StatusOK, response.Body.String())
	}
	var body catalog.ImportResult
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Generation.ID != generationID || body.ImportedCount != 2 {
		t.Errorf("response = %+v", body)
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

func TestImportLibraryReturnsNotFound(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	handler := New(testLogger(), Dependencies{
		Importer: &fakeImporter{err: catalog.ErrLibraryNotFound},
	}).Handler()
	requestBody := []byte(`{"libraryId":"` + libraryID.String() + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/libraries/import", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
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
	if query.LibraryID != libraryID || query.Search != "one" || query.Format != "fb2" ||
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
	if importer.publicationQuery.LibraryID != uuid.Nil {
		t.Errorf("LibraryID = %s, want zero UUID for all libraries", importer.publicationQuery.LibraryID)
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

type fakeImporter struct {
	result           catalog.ImportResult
	err              error
	page             catalog.PublicationPage
	listErr          error
	importRequest    catalog.ImportLibraryRequest
	publicationQuery catalog.PublicationQuery
}

func (importer *fakeImporter) ImportLibrary(_ context.Context, request catalog.ImportLibraryRequest) (catalog.ImportResult, error) {
	importer.importRequest = request
	return importer.result, importer.err
}

func (importer *fakeImporter) ListPublications(_ context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	importer.publicationQuery = query
	return importer.page, importer.listErr
}
