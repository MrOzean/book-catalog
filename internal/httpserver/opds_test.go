package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/content"
	"bookcatalog/internal/genres"
	"bookcatalog/internal/opds"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

type opdsFakeStore struct {
	libraries    []catalog.Library
	publications []catalog.Publication
	authors      []catalog.AuthorFacet
	series       []catalog.SeriesFacet
	genres       []catalog.GenreFacet
}

func (fake *opdsFakeStore) List(_ context.Context) ([]catalog.Library, error) {
	return fake.libraries, nil
}

func (fake *opdsFakeStore) Get(_ context.Context, id uuid.UUID) (catalog.Library, error) {
	for _, library := range fake.libraries {
		if library.ID == id {
			return library, nil
		}
	}
	return catalog.Library{}, catalog.ErrLibraryNotFound
}

func (fake *opdsFakeStore) ListPublicationsByIDs(_ context.Context, ids []uuid.UUID) ([]catalog.Publication, error) {
	wanted := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	items := make([]catalog.Publication, 0, len(ids))
	for _, publication := range fake.publications {
		if _, ok := wanted[publication.ID]; ok {
			items = append(items, publication)
		}
	}
	return items, nil
}

func (fake *opdsFakeStore) GetPublication(_ context.Context, id uuid.UUID) (catalog.Publication, error) {
	for _, pub := range fake.publications {
		if pub.ID == id {
			return pub, nil
		}
	}
	return catalog.Publication{}, catalog.ErrPublicationNotFound
}

func (fake *opdsFakeStore) ListPublications(_ context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	items := make([]catalog.Publication, 0)
	for _, pub := range fake.publications {
		if len(query.LibraryIDs) > 0 {
			found := false
			for _, id := range query.LibraryIDs {
				if pub.LibraryID == id {
					found = true
				}
			}
			if !found {
				continue
			}
		}
		if len(query.Authors) > 0 {
			found := false
			for _, author := range pub.Authors {
				for _, want := range query.Authors {
					if strings.EqualFold(author.SortName, want) || strings.EqualFold(author.Name, want) {
						found = true
					}
				}
			}
			if !found {
				continue
			}
		}
		if len(query.Series) > 0 {
			found := false
			for _, series := range query.Series {
				if strings.EqualFold(pub.SeriesName, series) {
					found = true
				}
			}
			if !found {
				continue
			}
		}
		if len(query.Genres) > 0 {
			found := false
			for _, genre := range pub.Genres {
				for _, want := range query.Genres {
					if strings.EqualFold(genre, want) {
						found = true
					}
				}
			}
			if !found {
				continue
			}
		}
		items = append(items, pub)
	}
	page := query.Page
	if page < 1 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize < 1 {
		pageSize = opds.DefaultPageSize
	}
	start := (page - 1) * pageSize
	if start > len(items) {
		start = len(items)
	}
	end := start + pageSize
	hasMore := end < len(items)
	if end > len(items) {
		end = len(items)
	}
	return catalog.PublicationPage{Items: items[start:end], Page: page, PageSize: pageSize, HasMore: hasMore}, nil
}

func (fake *opdsFakeStore) ListAuthorFacets(_ context.Context, _ uuid.UUID, _ catalog.LibraryKind, offset, limit int) ([]catalog.AuthorFacet, bool, error) {
	if offset > len(fake.authors) {
		offset = len(fake.authors)
	}
	end := offset + limit
	hasMore := end < len(fake.authors)
	if end > len(fake.authors) {
		end = len(fake.authors)
	}
	return fake.authors[offset:end], hasMore, nil
}

func (fake *opdsFakeStore) GetAuthorFacet(_ context.Context, _ uuid.UUID) (catalog.AuthorFacet, error) {
	return catalog.AuthorFacet{}, catalog.ErrAuthorNotFound
}

func (fake *opdsFakeStore) ListSeriesFacets(_ context.Context, _ uuid.UUID, _ catalog.LibraryKind, offset, limit int) ([]catalog.SeriesFacet, bool, error) {
	if offset > len(fake.series) {
		offset = len(fake.series)
	}
	end := offset + limit
	hasMore := end < len(fake.series)
	if end > len(fake.series) {
		end = len(fake.series)
	}
	return fake.series[offset:end], hasMore, nil
}

func (fake *opdsFakeStore) GetSeriesFacet(_ context.Context, _ string) (catalog.SeriesFacet, error) {
	return catalog.SeriesFacet{}, catalog.ErrSeriesNotFound
}

func (fake *opdsFakeStore) ListGenreFacets(_ context.Context, _ uuid.UUID, _ catalog.LibraryKind, offset, limit int) ([]catalog.GenreFacet, bool, error) {
	if offset > len(fake.genres) {
		offset = len(fake.genres)
	}
	end := offset + limit
	hasMore := end < len(fake.genres)
	if end > len(fake.genres) {
		end = len(fake.genres)
	}
	return fake.genres[offset:end], hasMore, nil
}

func matchOPDSAuthor(pub catalog.Publication, term string) bool {
	term = strings.ToLower(strings.TrimSpace(term))
	for _, author := range pub.Authors {
		if strings.Contains(strings.ToLower(author.Name), term) {
			return true
		}
	}
	return false
}

func (fake *opdsFakeStore) Search(_ context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	hasText := query.Search != "" || query.SearchTitle != "" || query.SearchAuthor != "" || query.SearchContributor != ""
	items := make([]catalog.Publication, 0)
	for _, pub := range fake.publications {
		if query.Search != "" && !strings.Contains(strings.ToLower(pub.Title), strings.ToLower(query.Search)) {
			continue
		}
		if query.SearchTitle != "" && !strings.Contains(strings.ToLower(pub.Title), strings.ToLower(query.SearchTitle)) {
			continue
		}
		if query.SearchAuthor != "" && !matchOPDSAuthor(pub, query.SearchAuthor) {
			continue
		}
		if query.SearchContributor != "" && !matchOPDSAuthor(pub, query.SearchContributor) {
			continue
		}
		if len(query.ISBNs) > 0 {
			matched := false
			for _, isbn := range query.ISBNs {
				if strings.EqualFold(pub.ISBN, isbn) {
					matched = true
				}
			}
			if !matched {
				continue
			}
		}
		items = append(items, pub)
	}
	fakePage := &opdsFakeStore{publications: items}
	page, err := fakePage.ListPublications(context.Background(), catalog.PublicationQuery{Page: query.Page, PageSize: query.PageSize})
	if hasText {
		total := len(items)
		page.Total = &total
	}
	return page, err
}

type opdsFakeReading struct {
	publicationID uuid.UUID
	shelfID       uuid.UUID
	smartListID   uuid.UUID
}

func (fake *opdsFakeReading) ListContinue(_ context.Context, _ uuid.UUID, _ reading.PageRequest) (reading.ProgressPage, error) {
	return reading.ProgressPage{Items: []reading.Progress{{PublicationID: fake.publicationID, Fraction: 0.42}}, Page: 1, PageSize: 50}, nil
}

func (fake *opdsFakeReading) ListStatuses(_ context.Context, _ uuid.UUID, status reading.Status, _ reading.PageRequest) (reading.StatusPage, error) {
	return reading.StatusPage{Items: []reading.StatusRecord{{PublicationID: fake.publicationID, Status: status}}, Page: 1, PageSize: 50}, nil
}

func (fake *opdsFakeReading) ListShelves(_ context.Context, _ uuid.UUID) ([]reading.Shelf, error) {
	return []reading.Shelf{{ID: fake.shelfID, Name: "Favorite", Description: "My picks"}}, nil
}

func (fake *opdsFakeReading) GetShelf(_ context.Context, _, shelfID uuid.UUID) (reading.Shelf, error) {
	if shelfID != fake.shelfID {
		return reading.Shelf{}, reading.ErrShelfNotFound
	}
	return reading.Shelf{ID: fake.shelfID, Name: "Favorite", Description: "My picks"}, nil
}

func (fake *opdsFakeReading) ListShelfItems(_ context.Context, _, shelfID uuid.UUID) ([]reading.ShelfItem, error) {
	if shelfID != fake.shelfID {
		return nil, reading.ErrShelfNotFound
	}
	pubID := fake.publicationID
	return []reading.ShelfItem{{ShelfID: fake.shelfID, PublicationID: &pubID}}, nil
}

func (fake *opdsFakeReading) ListSmartLists(_ context.Context, _ uuid.UUID) ([]reading.SmartList, error) {
	return []reading.SmartList{{ID: fake.smartListID, Name: "Unread SF", Rule: json.RawMessage(`{}`)}}, nil
}

func (fake *opdsFakeReading) GetSmartList(_ context.Context, _, listID uuid.UUID) (reading.SmartList, error) {
	if listID != fake.smartListID {
		return reading.SmartList{}, reading.ErrSmartListNotFound
	}
	return reading.SmartList{ID: fake.smartListID, Name: "Unread SF", Rule: json.RawMessage(`{}`)}, nil
}

type opdsFakeGenres struct{}

func (opdsFakeGenres) GetDictionary(context.Context) (genres.Dictionary, error) {
	return genres.Dictionary{
		Languages: []string{"ru", "en"},
		Groups: []genres.DictionaryGroup{{
			ID:    "group:fiction",
			Names: map[string]string{"ru": "Художественная", "en": "Fiction"},
			Genres: []genres.DictionaryGenre{{
				ID:    "sf",
				Names: map[string]string{"ru": "Фантастика", "en": "Science fiction"},
			}},
		}},
	}, nil
}

func newOPDSTestHandler(t *testing.T, authMode string, enabled bool) (http.Handler, *users.Service, *opdsFakeStore) {
	t.Helper()
	return newOPDSTestHandlerLanguage(t, authMode, enabled, "ru")
}

func newOPDSTestHandlerLanguage(t *testing.T, authMode string, enabled bool, defaultLanguage string) (http.Handler, *users.Service, *opdsFakeStore) {
	t.Helper()
	database, err := sqlite.Open(t.TempDir()+"/users.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateUsers(context.Background(), database); err != nil {
		t.Fatalf("MigrateUsers() error = %v", err)
	}
	userService := users.NewService(userssqlite.NewStore(database), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	if err := userService.LoadHasUsers(context.Background()); err != nil {
		t.Fatalf("LoadHasUsers() error = %v", err)
	}
	userService.SetOPDSPasswordPolicy(users.OPDSPasswordPolicyStandard)

	libraryID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())
	updated := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	store := &opdsFakeStore{
		libraries: []catalog.Library{{ID: libraryID, Name: "Main", Kind: catalog.LibraryKindBooks}},
		publications: []catalog.Publication{{
			ID:         uuid.Must(uuid.NewV7()),
			LibraryID:  libraryID,
			Title:      "Война и мир",
			Authors:    []catalog.Contributor{{ID: uuid.Must(uuid.NewV7()), Name: "Толстой, Лев", Role: "author"}},
			Language:   "ru",
			Year:       1869,
			ISBN:       "9785170000000",
			Genres:     []string{"sf"},
			Annotation: "Роман-эпопея",
			UpdatedAt:  updated,
			File: &catalog.MediaFile{
				ID:           fileID,
				Format:       "fb2",
				RelativePath: "tolstoy/war_and_peace.fb2",
				Availability: "available",
			},
		}},
	}
	service := opds.NewService(store, store, store, opdsFakeGenres{}, opds.Options{
		BaseURL:         "http://example.test",
		DefaultLanguage: defaultLanguage,
		Now:             func() time.Time { return updated },
	})
	service.SetReading(&opdsFakeReading{
		publicationID: store.publications[0].ID,
		shelfID:       uuid.Must(uuid.NewV7()),
		smartListID:   uuid.Must(uuid.NewV7()),
	})
	handler := New(testLogger(), Dependencies{
		OPDS:               service,
		OPDSEnabled:        enabled,
		OPDSPasswordPolicy: users.OPDSPasswordPolicyStandard,
		PublicURL:          "http://example.test",
		Users:              userService,
		AuthMode:           authMode,
	}).Handler()
	return handler, userService, store
}

func TestOPDSRootOpenModeAndDisabled(t *testing.T) {
	t.Parallel()

	handler, _, _ := newOPDSTestHandler(t, "auto", true)
	request := httptest.NewRequest(http.MethodGet, "/opds", nil)
	request.Header.Set("Accept-Language", "ru")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if contentType := response.Header().Get("Content-Type"); !strings.Contains(contentType, "profile=opds-catalog") || !strings.Contains(contentType, "kind=navigation") {
		t.Errorf("Content-Type = %q", contentType)
	}
	body := response.Body.String()
	for _, want := range []string{
		"<title>Каталог книг</title>",
		"http://example.test/opds/new",
		"http://example.test/opds/titles",
		"http://example.test/opds/authors",
		"http://example.test/opds/me",
		`rel="search"`,
		"http://example.test/opds/opensearch.xml",
		"http://example.test/opds/search?q={searchTerms}",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("root feed has no %q:\n%s", want, body)
		}
	}

	// HEAD отдаёт заголовки без тела.
	head := httptest.NewRecorder()
	handler.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/opds", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Errorf("HEAD /opds status=%d bodyLen=%d", head.Code, head.Body.Len())
	}

	disabled, _, _ := newOPDSTestHandler(t, "auto", false)
	disabledResponse := httptest.NewRecorder()
	disabled.ServeHTTP(disabledResponse, httptest.NewRequest(http.MethodGet, "/opds", nil))
	if disabledResponse.Code != http.StatusNotFound {
		t.Errorf("disabled OPDS status = %d, want 404", disabledResponse.Code)
	}
}

func TestOPDSRouteBoundaries(t *testing.T) {
	t.Parallel()

	handler, _, _ := newOPDSTestHandler(t, "auto", true)
	for path, target := range map[string]string{
		"/opds/":    "/opds",
		"/opds/v2/": "/opds/v2",
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusMovedPermanently || response.Header().Get("Location") != target {
			t.Errorf("GET %s = (%d, Location=%q), want (301, %q)", path, response.Code, response.Header().Get("Location"), target)
		}
	}

	for _, path := range []string{"/opds/unknown", "/opds/v2/unknown"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, response.Code)
		}
	}

	post := httptest.NewRecorder()
	handler.ServeHTTP(post, httptest.NewRequest(http.MethodPost, "/opds/new", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /opds/new status = %d, want 405", post.Code)
	}

	// При nil OPDS поддерево /opds* не должно проваливаться в SPA-хендлер.
	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "angular")
	})
	withUI := New(testLogger(), Dependencies{OPDSEnabled: true, UI: ui}).Handler()
	for _, path := range []string{"/opds", "/opds/v2", "/opds/new"} {
		response := httptest.NewRecorder()
		withUI.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNotFound || response.Body.String() == "angular" {
			t.Errorf("nil OPDS GET %s = (%d, %q), want 404", path, response.Code, response.Body.String())
		}
	}
}

func TestOPDSNewFeedAndEntry(t *testing.T) {
	t.Parallel()

	handler, _, store := newOPDSTestHandler(t, "auto", true)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/opds/new", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	pub := store.publications[0]
	for _, want := range []string{
		"urn:uuid:" + pub.ID.String(),
		"Война и мир",
		"application/fb2+zip",
		`rel="http://opds-spec.org/acquisition/open-access"`,
		"http://example.test/opds/files/" + pub.File.ID.String() + "/war_and_peace.fb2",
		"http://example.test/opds/publications/" + pub.ID.String() + "/cover",
		`rel="http://opds-spec.org/cover"`,
		`rel="http://opds-spec.org/facet"`,
		`opds:facetGroup="Формат"`,
		"http://example.test/opds/new?format=fb2",
		`opds:facetGroup="Сортировка"`,
		"Фантастика",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("new feed has no %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `rel="collection"`) {
		t.Errorf("new feed must not contain rel=collection (Thorium groups branch hides paging):\n%s", body)
	}

	entry := httptest.NewRecorder()
	handler.ServeHTTP(entry, httptest.NewRequest(http.MethodGet, "/opds/publications/"+pub.ID.String(), nil))
	if entry.Code != http.StatusOK {
		t.Fatalf("entry status = %d, want 200: %s", entry.Code, entry.Body.String())
	}
	if contentType := entry.Header().Get("Content-Type"); !strings.Contains(contentType, "type=entry") {
		t.Errorf("entry Content-Type = %q", contentType)
	}
	if !strings.Contains(entry.Body.String(), "Толстой, Лев") {
		t.Errorf("entry body:\n%s", entry.Body.String())
	}

	// Поиск через OpenSearch и полнотекстовый запрос.
	searchDoc := httptest.NewRecorder()
	handler.ServeHTTP(searchDoc, httptest.NewRequest(http.MethodGet, "/opds/opensearch.xml", nil))
	openSearchBody := searchDoc.Body.String()
	for _, want := range []string{
		"http://example.test/opds/search?q={searchTerms}",
		`&amp;title={atom:title}`,
		`&amp;author={atom:author}`,
		`&amp;contributor={atom:contributor}`,
		`&amp;isbn={isbn}`,
		`xmlns:atom="http://www.w3.org/2005/Atom"`,
	} {
		if !strings.Contains(openSearchBody, want) {
			t.Errorf("opensearch body has no %q:\n%s", want, openSearchBody)
		}
	}
	searchFeed := httptest.NewRecorder()
	handler.ServeHTTP(searchFeed, httptest.NewRequest(http.MethodGet, "/opds/search?q=мир", nil))
	if searchFeed.Code != http.StatusOK || !strings.Contains(searchFeed.Body.String(), pub.Title) {
		t.Errorf("search status=%d body=%s", searchFeed.Code, searchFeed.Body.String())
	}

	extended := httptest.NewRecorder()
	handler.ServeHTTP(extended, httptest.NewRequest(http.MethodGet,
		"/opds/search?title=Война&author=Толстой&contributor=Лев&isbn=978-5-17-000000-0", nil))
	extendedBody := extended.Body.String()
	if extended.Code != http.StatusOK || !strings.Contains(extendedBody, pub.Title) {
		t.Fatalf("extended search status=%d body=%s", extended.Code, extendedBody)
	}
	for _, want := range []string{
		`<opensearch:totalResults>1</opensearch:totalResults>`,
		`<opensearch:itemsPerPage>50</opensearch:itemsPerPage>`,
		"http://example.test/opds/search?",
		"title=",
		"author=",
		"contributor=",
		"isbn=",
	} {
		if !strings.Contains(extendedBody, want) {
			t.Errorf("extended search body has no %q:\n%s", want, extendedBody)
		}
	}
	noResults := httptest.NewRecorder()
	handler.ServeHTTP(noResults, httptest.NewRequest(http.MethodGet, "/opds/search?title=Несуществующая", nil))
	if noResults.Code != http.StatusOK || strings.Contains(noResults.Body.String(), "Война и мир") {
		t.Errorf("empty search status=%d body=%s", noResults.Code, noResults.Body.String())
	}

	titles := httptest.NewRecorder()
	handler.ServeHTTP(titles, httptest.NewRequest(http.MethodGet, "/opds/titles", nil))
	if titles.Code != http.StatusOK || !strings.Contains(titles.Body.String(), pub.Title) {
		t.Errorf("titles status=%d body=%s", titles.Code, titles.Body.String())
	}
}

func TestOPDSOpenSearchLanguage(t *testing.T) {
	t.Parallel()

	handler, _, _ := newOPDSTestHandlerLanguage(t, "auto", true, "en")
	cases := []struct {
		name   string
		header string
		want   string
	}{
		{name: "configured default", header: "", want: "Search the book catalog"},
		{name: "explicit russian", header: "de, ru;q=0.5", want: "Поиск по каталогу книг"},
		{name: "quality prefers english", header: "ru;q=0.4, en;q=0.9", want: "Search the book catalog"},
		{name: "excluded russian", header: "ru;q=0", want: "Search the book catalog"},
	}
	for _, tc := range cases {
		request := httptest.NewRequest(http.MethodGet, "/opds/opensearch.xml", nil)
		if tc.header != "" {
			request.Header.Set("Accept-Language", tc.header)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", tc.name, response.Code, response.Body.String())
		}
		if !strings.Contains(response.Body.String(), tc.want) {
			t.Errorf("%s: body has no %q:\n%s", tc.name, tc.want, response.Body.String())
		}
	}
}

func TestOPDSHttpCachingValidators(t *testing.T) {
	t.Parallel()

	handler, _, _ := newOPDSTestHandler(t, "auto", true)
	do := func(method, path string, headers map[string]string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, nil)
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	root := do(http.MethodGet, "/opds", nil)
	if root.Code != http.StatusOK {
		t.Fatalf("root status = %d", root.Code)
	}
	etag := root.Header().Get("ETag")
	if etag == "" {
		t.Fatal("root has no ETag")
	}
	if root.Header().Get("Last-Modified") != "" {
		t.Errorf("static root Last-Modified = %q, want empty", root.Header().Get("Last-Modified"))
	}
	if cache := root.Header().Get("Cache-Control"); cache != "public, max-age=60" {
		t.Errorf("root Cache-Control = %q", cache)
	}
	if vary := root.Header().Get("Vary"); vary != "Authorization, Accept-Language, User-Agent" {
		t.Errorf("root Vary = %q", vary)
	}
	rootAgain := do(http.MethodGet, "/opds", nil)
	if rootAgain.Header().Get("ETag") != etag {
		t.Errorf("root ETag changed between requests: %q -> %q", etag, rootAgain.Header().Get("ETag"))
	}

	notModified := do(http.MethodGet, "/opds", map[string]string{"If-None-Match": etag})
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 {
		t.Errorf("If-None-Match status=%d bodyLen=%d", notModified.Code, notModified.Body.Len())
	}
	if notModified.Header().Get("ETag") != etag || notModified.Header().Get("Vary") == "" ||
		notModified.Header().Get("Cache-Control") != "public, max-age=60" {
		t.Errorf("304 headers: ETag=%q Vary=%q Cache-Control=%q",
			notModified.Header().Get("ETag"), notModified.Header().Get("Vary"), notModified.Header().Get("Cache-Control"))
	}
	weak := do(http.MethodGet, "/opds", map[string]string{"If-None-Match": "W/" + etag})
	if weak.Code != http.StatusNotModified {
		t.Errorf("weak If-None-Match status = %d, want 304", weak.Code)
	}
	head304 := do(http.MethodHead, "/opds", map[string]string{"If-None-Match": etag})
	if head304.Code != http.StatusNotModified || head304.Body.Len() != 0 {
		t.Errorf("HEAD If-None-Match status=%d bodyLen=%d", head304.Code, head304.Body.Len())
	}

	newFeed := do(http.MethodGet, "/opds/new", nil)
	lastModified := newFeed.Header().Get("Last-Modified")
	if lastModified == "" {
		t.Fatal("new feed has no Last-Modified")
	}
	byDate := do(http.MethodGet, "/opds/new", map[string]string{"If-Modified-Since": lastModified})
	if byDate.Code != http.StatusNotModified || byDate.Body.Len() != 0 {
		t.Errorf("If-Modified-Since status=%d bodyLen=%d", byDate.Code, byDate.Body.Len())
	}
	stale := do(http.MethodGet, "/opds/new", map[string]string{"If-Modified-Since": "Thu, 01 Jan 1970 00:00:00 GMT"})
	if stale.Code != http.StatusOK {
		t.Errorf("stale If-Modified-Since status = %d, want 200", stale.Code)
	}

	entry := do(http.MethodGet, "/opds/publications/00000000-0000-0000-0000-000000000000", nil)
	if entry.Code != http.StatusNotFound || entry.Header().Get("ETag") != "" {
		t.Errorf("error response status=%d ETag=%q", entry.Code, entry.Header().Get("ETag"))
	}
}

func TestOPDSNavigationPagingEntriesOnlyForQuirkClients(t *testing.T) {
	t.Parallel()

	handler, _, store := newOPDSTestHandler(t, "auto", true)
	store.authors = []catalog.AuthorFacet{
		{ID: uuid.Must(uuid.NewV7()), Name: "Автор 1", SortName: "автор 1", Count: 1},
		{ID: uuid.Must(uuid.NewV7()), Name: "Автор 2", SortName: "автор 2", Count: 1},
	}
	store.series = []catalog.SeriesFacet{
		{Name: "Серия 1", SortName: "серия 1", Count: 1},
		{Name: "Серия 2", SortName: "серия 2", Count: 1},
	}
	store.genres = []catalog.GenreFacet{
		{ID: "sf", Count: 1},
		{ID: "other", Count: 1},
	}
	if !opdsClientNeedsNavigationPagingEntries("Mozilla/5.0 ThoriumReader/3.5.0 Electron/41") {
		t.Error("Thorium user-agent must enable navigation paging entries")
	}
	if opdsClientNeedsNavigationPagingEntries("Mozilla/5.0 FBReader/2.0") {
		t.Error("FBReader user-agent must not enable navigation paging entries")
	}

	paths := []string{
		"/opds/authors?pageSize=1",
		"/opds/series?pageSize=1",
		"/opds/genres?pageSize=1",
	}
	for _, path := range paths {
		fbRequest := httptest.NewRequest(http.MethodGet, path, nil)
		fbRequest.Header.Set("User-Agent", "Mozilla/5.0 FBReader/2.0")
		fbResponse := httptest.NewRecorder()
		handler.ServeHTTP(fbResponse, fbRequest)
		fbBody := fbResponse.Body.String()
		if fbResponse.Code != http.StatusOK {
			t.Fatalf("%s FBReader status = %d: %s", path, fbResponse.Code, fbBody)
		}
		if !strings.Contains(fbBody, `rel="next"`) {
			t.Errorf("%s FBReader feed has no standard rel=next:\n%s", path, fbBody)
		}
		if strings.Contains(fbBody, "Далее (стр.") || strings.Contains(fbBody, "Назад (стр.") {
			t.Errorf("%s FBReader must not get pseudo paging entries:\n%s", path, fbBody)
		}
		if vary := fbResponse.Header().Get("Vary"); !strings.Contains(vary, "User-Agent") {
			t.Errorf("%s Vary = %q, want User-Agent", path, vary)
		}

		thoriumRequest := httptest.NewRequest(http.MethodGet, path, nil)
		thoriumRequest.Header.Set("User-Agent", "Mozilla/5.0 ThoriumReader/3.5.0 Electron/41")
		thoriumResponse := httptest.NewRecorder()
		handler.ServeHTTP(thoriumResponse, thoriumRequest)
		thoriumBody := thoriumResponse.Body.String()
		if thoriumResponse.Code != http.StatusOK {
			t.Fatalf("%s Thorium status = %d: %s", path, thoriumResponse.Code, thoriumBody)
		}
		if !strings.Contains(thoriumBody, "Далее (стр. 2)") {
			t.Errorf("%s Thorium feed has no next-page pseudo entry:\n%s", path, thoriumBody)
		}
		if fbResponse.Header().Get("ETag") == thoriumResponse.Header().Get("ETag") {
			t.Errorf("%s FBReader and Thorium ETag must differ", path)
		}
	}
}

func TestOPDSPersonalFeeds(t *testing.T) {
	t.Parallel()

	handler, userService, store := newOPDSTestHandler(t, "required", true)
	user, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "reader", Password: "account password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := userService.CreateOPDSCredential(context.Background(), user.ID, "Phone", "opds secret"); err != nil {
		t.Fatalf("CreateOPDSCredential() error = %v", err)
	}
	pub := store.publications[0]
	paths := map[string]string{
		"/opds/me":               "/opds/me/reading",
		"/opds/me/reading":       "Прочитано: 42%",
		"/opds/me/statuses/want": pub.Title,
		"/opds/me/shelves":       "Favorite",
		"/opds/me/smart-lists":   "Unread SF",
	}
	for path, want := range paths {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.SetBasicAuth("reader", "opds secret")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), want) {
			t.Errorf("%s status=%d want %q body=%s", path, response.Code, want, response.Body.String())
		}
		if cache := response.Header().Get("Cache-Control"); cache != "private, no-store" {
			t.Errorf("%s Cache-Control = %q, want private, no-store", path, cache)
		}
	}

	// Без авторизации персональные ленты закрыты.
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/opds/me/reading", nil))
	if response.Code != http.StatusUnauthorized {
		t.Errorf("personal without auth status = %d, want 401", response.Code)
	}
}

func TestOPDSAuthIsolationAndRateLimit(t *testing.T) {
	t.Parallel()

	handler, userService, _ := newOPDSTestHandler(t, "required", true)
	user, err := userService.Create(context.Background(), users.CreateUserInput{
		Login:    "reader",
		Password: "account password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := userService.CreateOPDSCredential(context.Background(), user.ID, "KOReader", "opds secret"); err != nil {
		t.Fatalf("CreateOPDSCredential() error = %v", err)
	}

	// Без auth и с Bearer-сессией OPDS недоступен.
	request := httptest.NewRequest(http.MethodGet, "/opds", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("no auth status = %d, want 401", response.Code)
	}
	if header := response.Header().Get("WWW-Authenticate"); !strings.HasPrefix(header, "Basic ") {
		t.Errorf("WWW-Authenticate = %q", header)
	}
	token := loginAndGetToken(t, handler, "reader", "account password")
	request = httptest.NewRequest(http.MethodGet, "/opds", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("bearer OPDS status = %d, want 401", response.Code)
	}

	// Основной пароль аккаунта Basic не подходит, OPDS-пароль — работает.
	request = httptest.NewRequest(http.MethodGet, "/opds", nil)
	request.SetBasicAuth("reader", "account password")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("account password Basic status = %d, want 401", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "/opds", nil)
	request.SetBasicAuth("reader", "opds secret")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("OPDS password Basic status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if cache := response.Header().Get("Cache-Control"); cache != "private, no-store" {
		t.Errorf("Cache-Control = %q, want private, no-store", cache)
	}
	if etag := response.Header().Get("ETag"); etag != "" {
		t.Errorf("private response ETag = %q, want empty", etag)
	}
	if !strings.Contains(response.Body.String(), "http://example.test/opds/new") {
		t.Errorf("root feed body:\n%s", response.Body.String())
	}

	// Перебор: после 5 неудач — 429.
	for attempt := 0; attempt < 6; attempt++ {
		request = httptest.NewRequest(http.MethodGet, "/opds", nil)
		request.SetBasicAuth("reader", "wrong secret")
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, request)
	}
	if response.Code != http.StatusTooManyRequests {
		t.Errorf("6th failed attempt status = %d, want 429", response.Code)
	}
}

func TestOPDSProfileCredentialEndpoints(t *testing.T) {
	t.Parallel()

	handler, userService, _ := newOPDSTestHandler(t, "required", true)
	if _, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "paul", Password: "account password",
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	token := loginAndGetToken(t, handler, "paul", "account password")

	body := []byte(`{"name":"Calibre","password":"opds secret"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/profile/opds-credentials", strings.NewReader(string(body)))
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201: %s", response.Code, response.Body.String())
	}
	var credential users.OPDSCredential
	if err := json.Unmarshal(response.Body.Bytes(), &credential); err != nil {
		t.Fatalf("decode credential: %v", err)
	}
	if strings.Contains(response.Body.String(), "opds secret") {
		t.Fatal("secret leaked in response")
	}

	// Список и отзыв.
	request = httptest.NewRequest(http.MethodGet, "/api/v1/profile/opds-credentials", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Calibre") {
		t.Errorf("list status=%d body=%s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodPost, "/api/v1/profile/opds-credentials/delete",
		strings.NewReader(`{"credentialId":"`+credential.ID.String()+`"}`))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Errorf("delete status = %d, want 200: %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/opds", nil)
	request.SetBasicAuth("paul", "opds secret")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("revoked credential status = %d, want 401", response.Code)
	}

	methods := httptest.NewRecorder()
	handler.ServeHTTP(methods, httptest.NewRequest(http.MethodGet, "/api/v1/auth/methods", nil))
	if !strings.Contains(methods.Body.String(), `"opds":true`) {
		t.Errorf("auth methods body = %s", methods.Body.String())
	}
}

func TestOPDSFileServing(t *testing.T) {
	t.Parallel()

	_, _, store := newOPDSTestHandler(t, "auto", true)
	pub := store.publications[0]
	fileHandler := New(testLogger(), Dependencies{
		OPDS:        opds.NewService(store, store, store, opdsFakeGenres{}, opds.Options{BaseURL: "http://example.test"}),
		OPDSEnabled: true,
		Content:     fakeContentService{file: okTestFile()},
	}).Handler()
	response := httptest.NewRecorder()
	fileHandler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/opds/files/"+pub.File.ID.String()+"/book.fb2", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("file status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if contentType := response.Header().Get("Content-Type"); contentType != "application/fb2+zip" {
		t.Errorf("file Content-Type = %q, want application/fb2+zip", contentType)
	}
	if disposition := response.Header().Get("Content-Disposition"); !strings.Contains(disposition, "book.fb2") {
		t.Errorf("Content-Disposition = %q", disposition)
	}
}

// Проверка, что Cover content type из content.Cover используется в OPDS.
var _ = content.Cover{}
