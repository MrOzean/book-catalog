package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/search"
	"bookcatalog/internal/jobs"
)

func TestSearchPublicationsEndpoint(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	publicationID := uuid.Must(uuid.NewV7())
	searcher := &fakePublicationSearcher{
		page: catalog.PublicationPage{
			Items:    []catalog.Publication{{ID: publicationID, LibraryID: libraryID, Title: "Horus Rising"}},
			Page:     1,
			PageSize: 25,
			HasMore:  false,
		},
	}
	handler := New(testLogger(), Dependencies{Search: searcher}).Handler()
	target := "/api/v1/search/publications" +
		"?libraryId=" + libraryID.String() +
		"&query=horus&format=epub&language=en&sort=title&order=desc&page=1&pageSize=25"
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
	if len(body.Items) != 1 || body.Items[0].ID != publicationID {
		t.Errorf("response = %+v", body)
	}
	query := searcher.query
	if !slices.Equal(query.LibraryIDs, []uuid.UUID{libraryID}) || query.Search != "horus" ||
		!slices.Equal(query.Formats, []string{"epub"}) || !slices.Equal(query.Languages, []string{"en"}) ||
		query.Sort != catalog.PublicationSortTitle || query.Order != catalog.SortOrderDescending ||
		query.Page != 1 || query.PageSize != 25 {
		t.Errorf("query = %+v", query)
	}
}

func TestAPITimeoutReturnsServiceUnavailable(t *testing.T) {
	t.Parallel()

	// Запрос, зависший на занятой базе, обрывается API-дедлайном:
	// клиент получает 503 с Retry-After вместо бесконечного ожидания.
	searcher := &fakePublicationSearcher{waitForContext: true}
	handler := New(testLogger(), Dependencies{
		Search:     searcher,
		APITimeout: 20 * time.Millisecond,
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/search/publications", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	if response.Header().Get("Retry-After") == "" {
		t.Error("Retry-After header is empty, want a retry hint")
	}
}

func TestSearchPublicationsParsesMetadataFilters(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	searcher := &fakePublicationSearcher{}
	handler := New(testLogger(), Dependencies{Search: searcher}).Handler()
	target := "/api/v1/search/publications" +
		"?libraryId=" + libraryID.String() +
		"&author=Dan%20Abnett" +
		"&series=Horus%20Heresy" +
		"&genre=sf_action" +
		"&keyword=imperium" +
		"&isbn=978-1-234-56789-0" +
		"&year=2006&rating=8&ratingMin=4"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	query := searcher.query
	if !slices.Equal(query.Authors, []string{"dan abnett"}) ||
		!slices.Equal(query.Series, []string{"horus heresy"}) ||
		!slices.Equal(query.Genres, []string{"sf_action"}) ||
		!slices.Equal(query.Keywords, []string{"imperium"}) ||
		!slices.Equal(query.ISBNs, []string{"9781234567890"}) ||
		query.Year != 2006 || query.Rating != 8 || query.RatingMin != 4 {
		t.Errorf("query = %+v", query)
	}
}

func TestSearchPublicationsParsesRepeatedFilters(t *testing.T) {
	t.Parallel()

	firstLibrary := uuid.Must(uuid.NewV7())
	secondLibrary := uuid.Must(uuid.NewV7())
	searcher := &fakePublicationSearcher{}
	handler := New(testLogger(), Dependencies{Search: searcher}).Handler()
	target := "/api/v1/search/publications" +
		"?libraryId=" + firstLibrary.String() +
		"&libraryId=" + secondLibrary.String() +
		"&format=fb2&format=epub" +
		"&language=ru&language=en" +
		"&author=abnett&author=mcneill&authorOperation=and" +
		"&genre=sf&genre=fantasy&genreOperation=or" +
		"&keyword=imperium&keywordOperation=and" +
		"&yearMin=1990&yearMax=2000"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	query := searcher.query
	if !slices.Equal(query.LibraryIDs, []uuid.UUID{firstLibrary, secondLibrary}) {
		t.Errorf("LibraryIDs = %v", query.LibraryIDs)
	}
	if !slices.Equal(query.Formats, []string{"fb2", "epub"}) ||
		!slices.Equal(query.Languages, []string{"ru", "en"}) ||
		!slices.Equal(query.Authors, []string{"abnett", "mcneill"}) ||
		!slices.Equal(query.Genres, []string{"sf", "fantasy"}) {
		t.Errorf("filter lists = %+v", query)
	}
	if query.AuthorOperation != catalog.FilterOperationAnd ||
		query.GenreOperation != catalog.FilterOperationOr ||
		query.KeywordOperation != catalog.FilterOperationAnd {
		t.Errorf("operations = %q/%q/%q", query.AuthorOperation, query.GenreOperation, query.KeywordOperation)
	}
	if query.YearMin != 1990 || query.YearMax != 2000 {
		t.Errorf("year range = %d..%d, want 1990..2000", query.YearMin, query.YearMax)
	}
}

func TestSearchPublicationsRejectsInvalidFilterParams(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		target string
	}{
		{name: "invalid operation", target: "/api/v1/search/publications?genre=sf&genreOperation=xor"},
		{name: "year with range", target: "/api/v1/search/publications?year=2000&yearMin=1990"},
		{name: "invalid yearMin", target: "/api/v1/search/publications?yearMin=abc"},
		{name: "invalid libraryId in list", target: "/api/v1/search/publications?libraryId=not-a-uuid"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			handler := New(testLogger(), Dependencies{Search: &fakePublicationSearcher{}}).Handler()
			request := httptest.NewRequest(http.MethodGet, test.target, nil)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
			}
		})
	}
}

func TestListSearchFiltersEndpoint(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	searcher := &fakePublicationSearcher{
		filterValues: catalog.FilterValuePage{Items: []string{"Дэн Абнетт", "Грэм Макнилл"}},
	}
	handler := New(testLogger(), Dependencies{Search: searcher}).Handler()
	target := "/api/v1/search/filters" +
		"?field=authors" +
		"&query=" + url.QueryEscape("Дэн") +
		"&match=prefix" +
		"&libraryId=" + libraryID.String() +
		"&limit=10"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	var body catalog.FilterValuePage
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(body.Items) != 2 || body.Items[0] != "Дэн Абнетт" {
		t.Errorf("response = %+v", body)
	}
	filterQuery := searcher.filterValueQuery
	if filterQuery.Field != catalog.FilterValueAuthors || filterQuery.Search != "дэн" ||
		filterQuery.Match != catalog.FilterValueMatchPrefix ||
		filterQuery.LibraryID != libraryID || filterQuery.Limit != 10 {
		t.Errorf("query = %+v", filterQuery)
	}
}

func TestListSearchFiltersRejectsInvalidMatch(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Search: &fakePublicationSearcher{}}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/search/filters?field=authors&match=fuzzy", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestListSearchFiltersKind(t *testing.T) {
	t.Parallel()

	searcher := &fakePublicationSearcher{filterValues: catalog.FilterValuePage{Items: []string{}}}
	handler := New(testLogger(), Dependencies{Search: searcher}).Handler()

	request := httptest.NewRequest(http.MethodGet, "/api/v1/search/filters?field=authors&kind=comics", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if searcher.filterValueQuery.Kind != catalog.LibraryKindComics {
		t.Errorf("filter query Kind = %q, want comics", searcher.filterValueQuery.Kind)
	}

	invalid := httptest.NewRecorder()
	handler.ServeHTTP(invalid, httptest.NewRequest(http.MethodGet, "/api/v1/search/filters?field=authors&kind=audio", nil))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid kind status = %d, want %d", invalid.Code, http.StatusBadRequest)
	}
}

func TestSearchPublicationsParsesHideDuplicates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		raw       string
		want      bool
		wantError bool
	}{
		{name: "absent keeps default", raw: "", want: false},
		{name: "true", raw: "hideDuplicates=true", want: true},
		{name: "false", raw: "hideDuplicates=false", want: false},
		{name: "invalid value", raw: "hideDuplicates=yes", wantError: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			searcher := &fakePublicationSearcher{}
			handler := New(testLogger(), Dependencies{Search: searcher}).Handler()
			target := "/api/v1/search/publications?query=horus"
			if test.raw != "" {
				target += "&" + test.raw
			}
			request := httptest.NewRequest(http.MethodGet, target, nil)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if test.wantError {
				if response.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
				}
				return
			}
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
			}
			if searcher.query.HideDuplicates != test.want {
				t.Errorf("HideDuplicates = %v, want %v", searcher.query.HideDuplicates, test.want)
			}
		})
	}
}

func TestSearchPublicationsSchemaMismatchReturnsConflict(t *testing.T) {
	t.Parallel()

	searcher := &fakePublicationSearcher{searchErr: search.ErrIndexSchemaMismatch}
	handler := New(testLogger(), Dependencies{Search: searcher}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/search/publications?query=horus&hideDuplicates=true", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusConflict)
	}
	var body map[string]string
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !strings.Contains(body["error"], "reindex") {
		t.Errorf("error = %q, want reindex instruction", body["error"])
	}
}

func TestListPublicationsIgnoresHideDuplicates(t *testing.T) {
	t.Parallel()

	// hideDuplicates — параметр только поискового endpoint; каталог его
	// не читает и некорректное значение не отклоняет.
	importer := &fakeImporter{page: catalog.PublicationPage{Items: []catalog.Publication{}}}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries/publications?hideDuplicates=yes", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if importer.publicationQuery.HideDuplicates {
		t.Errorf("catalog query HideDuplicates = true, want false")
	}
}

func TestListSearchFiltersRequiresField(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Search: &fakePublicationSearcher{}}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/search/filters", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestReindexSearchEndpoint(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	searcher := &fakePublicationSearcher{reindexResult: search.ReindexResult{ReindexedLibraries: 1}}
	jobsManager := jobs.NewManager(testLogger(), 0)
	handler := New(testLogger(), Dependencies{Search: searcher, Jobs: jobsManager}).Handler()
	requestBody := []byte(`{"libraryId":"` + libraryID.String() + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/search/reindex", bytes.NewReader(requestBody))
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusAccepted)
	}
	var body jobs.Job
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Kind != jobs.KindSearchReindex {
		t.Errorf("job kind = %q, want %q", body.Kind, jobs.KindSearchReindex)
	}

	final := waitForHTTPJob(t, jobsManager, body.ID)
	if final.Status != jobs.StatusSucceeded {
		t.Fatalf("job status = %q, want succeeded; error = %q", final.Status, final.Error)
	}
	if searcher.reindexRequest.LibraryID != libraryID {
		t.Errorf("request = %+v", searcher.reindexRequest)
	}
}

type fakePublicationSearcher struct {
	page             catalog.PublicationPage
	searchErr        error
	filterValues     catalog.FilterValuePage
	filterValueErr   error
	reindexRequest   search.ReindexRequest
	reindexResult    search.ReindexResult
	reindexErr       error
	query            catalog.PublicationQuery
	filterValueQuery catalog.FilterValueQuery
	// waitForContext имитирует зависший запрос (занятая база, медленный
	// диск): Search блокируется до отмены контекста и возвращает его ошибку.
	waitForContext bool
	// searchDelay имитирует медленный, но успешный запрос.
	searchDelay time.Duration
}

func (searcher *fakePublicationSearcher) Search(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	if searcher.waitForContext {
		<-ctx.Done()
		return catalog.PublicationPage{}, ctx.Err()
	}
	if searcher.searchDelay > 0 {
		select {
		case <-time.After(searcher.searchDelay):
		case <-ctx.Done():
			return catalog.PublicationPage{}, ctx.Err()
		}
	}
	searcher.query = query
	return searcher.page, searcher.searchErr
}

func (searcher *fakePublicationSearcher) ListFilterValues(_ context.Context, query catalog.FilterValueQuery) (catalog.FilterValuePage, error) {
	searcher.filterValueQuery = query
	return searcher.filterValues, searcher.filterValueErr
}

func (searcher *fakePublicationSearcher) Reindex(_ context.Context, request search.ReindexRequest) (search.ReindexResult, error) {
	searcher.reindexRequest = request
	return searcher.reindexResult, searcher.reindexErr
}
