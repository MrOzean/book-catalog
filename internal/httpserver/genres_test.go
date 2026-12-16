package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"bookcatalog/internal/genres"
	"bookcatalog/internal/storage"
)

func newGenresTestServer(t *testing.T) *Server {
	t.Helper()
	ctx := context.Background()
	databases, err := storage.Open(t.TempDir(), 2)
	if err != nil {
		t.Fatalf("storage.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = databases.Close() })
	if err := databases.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if err := genres.Seed(ctx, databases.Genres); err != nil {
		t.Fatalf("Seed() error = %v", err)
	}
	service, err := genres.NewService(databases.Genres, databases.Catalog)
	if err != nil {
		t.Fatalf("genres.NewService() error = %v", err)
	}
	var out io.Writer = io.Discard
	if testing.Verbose() {
		out = testOutputWriter{t: t}
	}
	logger := slog.New(slog.NewTextHandler(out, nil))
	return New(logger, Dependencies{Genres: service})
}

type testOutputWriter struct{ t *testing.T }

func (writer testOutputWriter) Write(p []byte) (int, error) {
	writer.t.Log(string(p))
	return len(p), nil
}

func performGenreRequest(t *testing.T, server *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("json.Marshal() error = %v", err)
		}
		reader = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, path, reader)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, request)
	return recorder
}

func TestGenresDictionaryAndAliasAPI(t *testing.T) {
	server := newGenresTestServer(t)

	response := performGenreRequest(t, server, http.MethodGet, "/api/v1/genres", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/genres = %d: %s", response.Code, response.Body.String())
	}
	var dictionary genres.Dictionary
	if err := json.Unmarshal(response.Body.Bytes(), &dictionary); err != nil {
		t.Fatalf("decode dictionary: %v", err)
	}
	if len(dictionary.Groups) != 24 {
		t.Errorf("groups = %d, want 24", len(dictionary.Groups))
	}

	// Встроенный алиас из JSON виден в админском списке.
	response = performGenreRequest(t, server, http.MethodGet, "/api/v1/genres/aliases?search="+url.QueryEscape("боевая фантастика"), nil)
	if response.Code != http.StatusOK {
		t.Fatalf("GET aliases = %d: %s", response.Code, response.Body.String())
	}
	var aliases genres.AliasPage
	if err := json.Unmarshal(response.Body.Bytes(), &aliases); err != nil {
		t.Fatalf("decode aliases: %v", err)
	}
	if aliases.Total != 1 || aliases.Items[0].Origin != "builtin" || aliases.Items[0].GenreID != "sf_action" {
		t.Errorf("aliases = %+v", aliases)
	}

	// Создание пользовательского алиаса.
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/aliases", map[string]string{
		"alias": "Тестовый алиас", "genreId": "prose",
	})
	if response.Code != http.StatusOK {
		t.Fatalf("POST aliases = %d: %s", response.Code, response.Body.String())
	}
	var created GenreAliasResponse
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created alias: %v", err)
	}
	if created.Alias.AliasNorm != "тестовый алиас" || created.Alias.Enabled != true || created.Alias.Origin != "custom" {
		t.Errorf("created alias = %+v", created.Alias)
	}

	// Повторное создание — конфликт.
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/aliases", map[string]string{
		"alias": "тестовый алиас", "genreId": "detective",
	})
	if response.Code != http.StatusConflict {
		t.Errorf("duplicate alias status = %d, want 409", response.Code)
	}

	// Изменение жанра и отключение.
	enabled := false
	response = performGenreRequest(t, server, http.MethodPatch, "/api/v1/genres/aliases", map[string]any{
		"id": created.Alias.ID, "genreId": "detective", "enabled": enabled,
	})
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH alias = %d: %s", response.Code, response.Body.String())
	}
	var updated GenreAliasResponse
	if err := json.Unmarshal(response.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode updated alias: %v", err)
	}
	if updated.Alias.GenreID != "detective" || updated.Alias.Enabled {
		t.Errorf("updated alias = %+v", updated.Alias)
	}

	// Удаление пользовательского алиаса.
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/aliases/delete", map[string]string{
		"id": created.Alias.ID,
	})
	if response.Code != http.StatusOK {
		t.Fatalf("delete alias = %d: %s", response.Code, response.Body.String())
	}
	response = performGenreRequest(t, server, http.MethodGet, "/api/v1/genres/aliases?search="+url.QueryEscape("тестовый"), nil)
	if err := json.Unmarshal(response.Body.Bytes(), &aliases); err != nil {
		t.Fatalf("decode aliases after delete: %v", err)
	}
	if aliases.Total != 0 {
		t.Errorf("aliases after delete total = %d, want 0", aliases.Total)
	}

	// Встроенный алиас отключается, а не удаляется.
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/aliases/delete", map[string]string{
		"id": aliasesBuiltinID(t, server),
	})
	if response.Code != http.StatusOK {
		t.Fatalf("delete builtin alias = %d: %s", response.Code, response.Body.String())
	}
}

func aliasesBuiltinID(t *testing.T, server *Server) string {
	t.Helper()
	response := performGenreRequest(t, server, http.MethodGet, "/api/v1/genres/aliases?search="+url.QueryEscape("боевая фантастика"), nil)
	var page genres.AliasPage
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode aliases: %v", err)
	}
	if len(page.Items) == 0 {
		t.Fatal("builtin alias sf_action not found")
	}
	return page.Items[0].ID
}

func TestGenresAdminCatalogGroupsAndAliasFilters(t *testing.T) {
	server := newGenresTestServer(t)

	response := performGenreRequest(t, server, http.MethodGet, "/api/v1/genres/manage", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/genres/manage = %d: %s", response.Code, response.Body.String())
	}
	var catalog genres.AdminCatalog
	if err := json.Unmarshal(response.Body.Bytes(), &catalog); err != nil {
		t.Fatalf("decode admin catalog: %v", err)
	}
	if len(catalog.Groups) != 24 || len(catalog.Languages) < 2 {
		t.Fatalf("admin catalog = %d groups, %d languages", len(catalog.Groups), len(catalog.Languages))
	}
	first := catalog.Groups[0]
	if first.Origin != "builtin" || first.Names["ru"] == "" || len(first.Genres) == 0 || first.Genres[0].Origin != "builtin" {
		t.Errorf("first admin group = %+v", first)
	}

	// Группа: создание, изменение, запрет удаления непустой и встроенной.
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/groups", map[string]any{
		"id": "group:test", "order": 999,
		"names": map[string]string{"ru": "Тестовая группа", "en": "Test group"},
	})
	if response.Code != http.StatusOK {
		t.Fatalf("POST groups = %d: %s", response.Code, response.Body.String())
	}
	var group genres.GroupRecord
	if err := json.Unmarshal(response.Body.Bytes(), &group); err != nil {
		t.Fatalf("decode created group: %v", err)
	}
	if group.ID != "group:test" || group.Origin != "custom" {
		t.Fatalf("created group = %+v", group)
	}
	response = performGenreRequest(t, server, http.MethodPatch, "/api/v1/genres/groups", map[string]any{
		"id": "group:test", "order": 5, "names": map[string]string{"ru": "Новая группа"},
	})
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH groups = %d: %s", response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), &group); err != nil {
		t.Fatalf("decode group: %v", err)
	}
	if group.Order != 5 || group.Names["ru"] != "Новая группа" || group.Names["en"] != "Test group" {
		t.Errorf("updated group = %+v", group)
	}
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres", map[string]any{
		"id": "test_genre", "groupId": "group:test", "names": map[string]string{"ru": "Тестовый жанр"},
	})
	if response.Code != http.StatusOK {
		t.Fatalf("POST genre in custom group = %d: %s", response.Code, response.Body.String())
	}
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/groups/delete", map[string]string{"id": "group:test"})
	if response.Code != http.StatusConflict {
		t.Errorf("delete non-empty group status = %d, want 409", response.Code)
	}
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/delete", map[string]string{"id": "test_genre"})
	if response.Code != http.StatusOK {
		t.Fatalf("delete genre = %d: %s", response.Code, response.Body.String())
	}
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/groups/delete", map[string]string{"id": "group:test"})
	if response.Code != http.StatusOK {
		t.Fatalf("delete empty group = %d: %s", response.Code, response.Body.String())
	}
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/groups/delete", map[string]string{"id": "group:prose"})
	if response.Code != http.StatusBadRequest {
		t.Errorf("delete builtin group status = %d, want 400", response.Code)
	}

	// Фильтры алиасов по origin/enabled.
	builtinID := aliasesBuiltinID(t, server)
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/aliases/delete", map[string]string{"id": builtinID})
	if response.Code != http.StatusOK {
		t.Fatalf("disable builtin alias = %d: %s", response.Code, response.Body.String())
	}
	response = performGenreRequest(t, server, http.MethodGet, "/api/v1/genres/aliases?origin=builtin&enabled=false", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("GET aliases filtered = %d: %s", response.Code, response.Body.String())
	}
	var disabled genres.AliasPage
	if err := json.Unmarshal(response.Body.Bytes(), &disabled); err != nil {
		t.Fatalf("decode filtered aliases: %v", err)
	}
	if disabled.Total == 0 {
		t.Error("expected at least one disabled builtin alias")
	}
	for _, alias := range disabled.Items {
		if alias.Origin != "builtin" || alias.Enabled {
			t.Errorf("unexpected alias in filtered page: %+v", alias)
		}
	}
	response = performGenreRequest(t, server, http.MethodGet, "/api/v1/genres/aliases?origin=unknown", nil)
	if response.Code != http.StatusBadRequest {
		t.Errorf("invalid origin status = %d, want 400", response.Code)
	}
	response = performGenreRequest(t, server, http.MethodGet, "/api/v1/genres/aliases?enabled=maybe", nil)
	if response.Code != http.StatusBadRequest {
		t.Errorf("invalid enabled status = %d, want 400", response.Code)
	}
}

func TestGenresRawAndCustomGenreAPI(t *testing.T) {
	server := newGenresTestServer(t)

	// Назначение несуществующего сырого значения — 404.
	response := performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/raw/assign", map[string]any{
		"rawIds": []int64{99999}, "genreId": "prose",
	})
	if response.Code != http.StatusNotFound {
		t.Errorf("assign missing raw status = %d, want 404; body: %s", response.Code, response.Body.String())
	}

	// Пользовательский жанр: создание, изменение названий, удаление.
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres", map[string]any{
		"id": "webnovel", "groupId": "group:prose", "order": 999,
		"names": map[string]string{"ru": "Веб-роман", "en": "Web novel"},
	})
	if response.Code != http.StatusOK {
		t.Fatalf("POST genre = %d: %s", response.Code, response.Body.String())
	}
	response = performGenreRequest(t, server, http.MethodPatch, "/api/v1/genres", map[string]any{
		"id": "webnovel", "names": map[string]string{"ru": "Сетевой роман"},
	})
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH genre = %d: %s", response.Code, response.Body.String())
	}
	var record genres.GenreRecord
	if err := json.Unmarshal(response.Body.Bytes(), &record); err != nil {
		t.Fatalf("decode genre record: %v", err)
	}
	if record.Names["ru"] != "Сетевой роман" || record.Names["en"] != "Web novel" {
		t.Errorf("genre names = %+v", record.Names)
	}
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/delete", map[string]string{"id": "webnovel"})
	if response.Code != http.StatusOK {
		t.Fatalf("POST genre delete = %d: %s", response.Code, response.Body.String())
	}
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/delete", map[string]string{"id": "sf_action"})
	if response.Code != http.StatusBadRequest {
		t.Errorf("delete builtin genre status = %d, want 400", response.Code)
	}

	// Полный пересчёт при пустой базе — успешный ответ.
	response = performGenreRequest(t, server, http.MethodPost, "/api/v1/genres/remap", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("POST remap = %d: %s", response.Code, response.Body.String())
	}
}
