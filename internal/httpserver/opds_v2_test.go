package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/opds"
	"bookcatalog/internal/users"
)

func TestOPDS2RootOpenModeAndDisabled(t *testing.T) {
	t.Parallel()

	handler, _, _ := newOPDSTestHandler(t, "auto", true)
	request := httptest.NewRequest(http.MethodGet, "/opds/v2", nil)
	request.Header.Set("Accept-Language", "ru")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if contentType := response.Header().Get("Content-Type"); contentType != opds.MediaTypeOPDS2Feed+"; charset=utf-8" {
		t.Errorf("Content-Type = %q", contentType)
	}
	var feed map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &feed); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	body := response.Body.String()
	for _, want := range []string{
		`"title":"Каталог книг"`,
		"http://example.test/opds/v2/new",
		"http://example.test/opds/v2/titles",
		"http://example.test/opds/v2/authors",
		"http://example.test/opds/v2/me",
		"http://example.test/opds/v2/search{?query,title,author,contributor,isbn}",
		`"templated":true`,
		`"href":"http://example.test/opds","rel":"alternate"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("root feed has no %s:\n%s", want, body)
		}
	}

	v1Root := httptest.NewRecorder()
	handler.ServeHTTP(v1Root, httptest.NewRequest(http.MethodGet, "/opds", nil))
	if !strings.Contains(v1Root.Body.String(), `href="http://example.test/opds/v2"`) {
		t.Errorf("OPDS 1.2 root has no alternate OPDS 2.0 link:\n%s", v1Root.Body.String())
	}

	head := httptest.NewRecorder()
	handler.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/opds/v2", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Errorf("HEAD /opds/v2 status=%d bodyLen=%d", head.Code, head.Body.Len())
	}

	disabled, _, _ := newOPDSTestHandler(t, "auto", false)
	disabledResponse := httptest.NewRecorder()
	disabled.ServeHTTP(disabledResponse, httptest.NewRequest(http.MethodGet, "/opds/v2", nil))
	if disabledResponse.Code != http.StatusNotFound {
		t.Errorf("disabled OPDS 2.0 status = %d, want 404", disabledResponse.Code)
	}
}

func TestOPDS2AcquisitionSearchAndCaching(t *testing.T) {
	t.Parallel()

	handler, _, store := newOPDSTestHandler(t, "auto", true)
	pub := store.publications[0]

	newFeed := httptest.NewRecorder()
	handler.ServeHTTP(newFeed, httptest.NewRequest(http.MethodGet, "/opds/v2/new?format=fb2", nil))
	if newFeed.Code != http.StatusOK {
		t.Fatalf("/opds/v2/new status = %d: %s", newFeed.Code, newFeed.Body.String())
	}
	newBody := newFeed.Body.String()
	for _, want := range []string{
		`"@type":"http://schema.org/Book"`,
		pub.Title,
		`"name":"Толстой, Лев"`,
		`"name":"Фантастика"`,
		`"metadata":{"title":"Формат"}`,
		`"metadata":{"title":"Сортировка"}`,
		`"href":"http://example.test/opds/v2/new?format=fb2&sort=new","rel":"self"`,
		`"rel":"http://opds-spec.org/acquisition/open-access"`,
		`"type":"application/fb2+zip"`,
		`"availability":{"state":"available"}`,
		`"images":[{"href":"http://example.test/opds/publications/` + pub.ID.String() + `/cover","type":"image/jpeg"}]`,
	} {
		if !strings.Contains(newBody, want) {
			t.Errorf("new feed has no %s:\n%s", want, newBody)
		}
	}
	if strings.Contains(newBody, "opensearch.xml") || strings.Contains(newBody, "facetGroup") || strings.Contains(newBody, opds.RelFacet) {
		t.Errorf("OPDS 2.0 feed leaked OPDS 1.2 constructs:\n%s", newBody)
	}

	etag := newFeed.Header().Get("ETag")
	if etag == "" {
		t.Fatal("OPDS 2.0 public feed has no ETag")
	}
	notModified := httptest.NewRecorder()
	conditional := httptest.NewRequest(http.MethodGet, "/opds/v2/new?format=fb2", nil)
	conditional.Header.Set("If-None-Match", etag)
	handler.ServeHTTP(notModified, conditional)
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 {
		t.Errorf("If-None-Match status=%d bodyLen=%d", notModified.Code, notModified.Body.Len())
	}

	entry := httptest.NewRecorder()
	handler.ServeHTTP(entry, httptest.NewRequest(http.MethodGet, "/opds/v2/publications/"+pub.ID.String(), nil))
	if entry.Code != http.StatusOK || entry.Header().Get("Content-Type") != opds.MediaTypeOPDS2Publication+"; charset=utf-8" {
		t.Fatalf("publication status=%d contentType=%q", entry.Code, entry.Header().Get("Content-Type"))
	}
	if !strings.Contains(entry.Body.String(), "Толстой, Лев") {
		t.Errorf("publication body:\n%s", entry.Body.String())
	}

	search := httptest.NewRecorder()
	handler.ServeHTTP(search, httptest.NewRequest(http.MethodGet, "/opds/v2/search?query=мир", nil))
	if search.Code != http.StatusOK || !strings.Contains(search.Body.String(), pub.Title) {
		t.Errorf("search status=%d body=%s", search.Code, search.Body.String())
	}

	extended := httptest.NewRecorder()
	handler.ServeHTTP(extended, httptest.NewRequest(http.MethodGet,
		"/opds/v2/search?title=Война&author=Толстой&contributor=Лев&isbn=978-5-17-000000-0", nil))
	if extended.Code != http.StatusOK || !strings.Contains(extended.Body.String(), `"numberOfItems":1`) {
		t.Errorf("extended search status=%d body=%s", extended.Code, extended.Body.String())
	}

	empty := httptest.NewRecorder()
	handler.ServeHTTP(empty, httptest.NewRequest(http.MethodGet, "/opds/v2/search?query=неттакойкниги", nil))
	var emptyFeed map[string]any
	if err := json.Unmarshal(empty.Body.Bytes(), &emptyFeed); err != nil {
		t.Fatalf("empty search JSON: %v", err)
	}
	publications, ok := emptyFeed["publications"].([]any)
	if !ok || len(publications) != 0 {
		t.Errorf("empty search must return publications: [], got %v", emptyFeed["publications"])
	}

	for _, path := range []string{"/opds/v2/titles", "/opds/v2/libraries", "/opds/v2/authors", "/opds/v2/series", "/opds/v2/genres"} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Errorf("%s status = %d, want 200", path, recorder.Code)
		}
	}
}

func TestOPDS2NavigationPagingEntriesForThorium(t *testing.T) {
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

	for _, path := range []string{"/opds/v2/authors?pageSize=1", "/opds/v2/series?pageSize=1", "/opds/v2/genres?pageSize=1"} {
		thorium := httptest.NewRecorder()
		thoriumRequest := httptest.NewRequest(http.MethodGet, path, nil)
		thoriumRequest.Header.Set("User-Agent", "Mozilla/5.0 ThoriumReader/3.5.0 Electron/41")
		handler.ServeHTTP(thorium, thoriumRequest)
		if thorium.Code != http.StatusOK || !strings.Contains(thorium.Body.String(), "Далее (стр. 2)") {
			t.Errorf("%s Thorium status=%d body=%s", path, thorium.Code, thorium.Body.String())
		}

		other := httptest.NewRecorder()
		otherRequest := httptest.NewRequest(http.MethodGet, path, nil)
		otherRequest.Header.Set("User-Agent", "FBReader/2.5")
		handler.ServeHTTP(other, otherRequest)
		if other.Code != http.StatusOK || strings.Contains(other.Body.String(), "Далее (стр.") {
			t.Errorf("%s other client must not get pseudo entries: %s", path, other.Body.String())
		}
	}
}

func TestOPDS2AuthIsolationAndPersonalFeeds(t *testing.T) {
	t.Parallel()

	handler, userService, store := newOPDSTestHandler(t, "required", true)
	user, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "reader", Password: "account password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if _, err := userService.CreateOPDSCredential(context.Background(), user.ID, "Thorium", "opds secret"); err != nil {
		t.Fatalf("CreateOPDSCredential() error = %v", err)
	}
	pub := store.publications[0]

	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodGet, "/opds/v2", nil))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Errorf("without auth status = %d, want 401", unauthorized.Code)
	}

	accountPassword := httptest.NewRecorder()
	badBasic := httptest.NewRequest(http.MethodGet, "/opds/v2/new", nil)
	badBasic.SetBasicAuth("reader", "account password")
	handler.ServeHTTP(accountPassword, badBasic)
	if accountPassword.Code != http.StatusUnauthorized {
		t.Errorf("account password status = %d, want 401", accountPassword.Code)
	}

	token := loginAndGetToken(t, handler, "reader", "account password")
	bearer := httptest.NewRecorder()
	bearerRequest := httptest.NewRequest(http.MethodGet, "/opds/v2", nil)
	bearerRequest.Header.Set("Authorization", "Bearer "+token)
	handler.ServeHTTP(bearer, bearerRequest)
	if bearer.Code != http.StatusUnauthorized {
		t.Errorf("bearer status = %d, want 401", bearer.Code)
	}

	for path, want := range map[string]string{
		"/opds/v2":                     "http://example.test/opds/v2/new",
		"/opds/v2/me":                  "http://example.test/opds/v2/me/reading",
		"/opds/v2/me/reading":          "Прочитано: 42%",
		"/opds/v2/me/statuses/reading": pub.Title,
		"/opds/v2/me/shelves":          "Favorite",
		"/opds/v2/me/smart-lists":      "Unread SF",
	} {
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
		if etag := response.Header().Get("ETag"); etag != "" {
			t.Errorf("%s ETag = %q, want empty", path, etag)
		}
	}
}
