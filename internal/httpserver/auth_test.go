package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

func newAuthTestServer(t *testing.T, authMode string) (*Server, *users.Service) {
	t.Helper()

	database, err := sqlite.Open(t.TempDir()+"/users.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateUsers(context.Background(), database); err != nil {
		t.Fatalf("MigrateUsers() error = %v", err)
	}
	userService := users.NewService(
		userssqlite.NewStore(database),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		time.Hour,
	)
	if err := userService.LoadHasUsers(context.Background()); err != nil {
		t.Fatalf("LoadHasUsers() error = %v", err)
	}

	server := New(testLogger(), Dependencies{
		Catalog:  catalog.NewService(&fakeLibraryRepository{}),
		Users:    userService,
		AuthMode: authMode,
	})
	return server, userService
}

func loginAndGetToken(t *testing.T, handler http.Handler, login, password string) string {
	t.Helper()

	body := []byte(`{"login":"` + login + `","password":"` + password + `"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("login status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	var result LoginResponse
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if result.Token == "" {
		t.Fatal("login returned empty token")
	}
	return result.Token
}

func TestAuthOpenModeWithoutUsers(t *testing.T) {
	t.Parallel()

	handler, _ := newAuthTestServer(t, "auto")

	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil)
	response := httptest.NewRecorder()
	handler.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Errorf("GET /libraries without users status = %d, want 200 (open mode)", response.Code)
	}
}

func TestAuthRequiredAfterBootstrap(t *testing.T) {
	t.Parallel()

	server, userService := newAuthTestServer(t, "auto")
	if err := userService.BootstrapAdmin(context.Background(), "admin", "admin password"); err != nil {
		t.Fatalf("BootstrapAdmin() error = %v", err)
	}
	handler := server.Handler()

	// Без токена — 401.
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("GET /libraries without token status = %d, want 401", response.Code)
	}

	// Неверный пароль — 401 с единым сообщением.
	request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		bytes.NewReader([]byte(`{"login":"admin","password":"wrong"}`)))
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("login with wrong password status = %d, want 401", response.Code)
	}

	token := loginAndGetToken(t, handler, "admin", "admin password")

	// Bearer-токен — доступ.
	request = httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Errorf("GET /libraries with Bearer status = %d, want 200", response.Code)
	}

	// Куки-сессия — доступ (браузерный путь после OIDC/логина).
	request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Errorf("GET /auth/me with cookie status = %d, want 200", response.Code)
	}
	var me users.User
	if err := json.NewDecoder(response.Body).Decode(&me); err != nil {
		t.Fatalf("decode me: %v", err)
	}
	if me.Login != "admin" || me.Role != users.RoleAdmin {
		t.Errorf("me = %+v", me)
	}

	// Logout завершает сессию.
	request = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Errorf("logout status = %d, want 200", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("GET /libraries after logout status = %d, want 401", response.Code)
	}
}

func TestAuthAdminEndpointsRejectReader(t *testing.T) {
	t.Parallel()

	server, userService := newAuthTestServer(t, "required")
	if _, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "reader", Password: "reader password", Role: users.RoleReader,
	}); err != nil {
		t.Fatalf("Create(reader) error = %v", err)
	}
	if _, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "boss", Password: "boss password", Role: users.RoleAdmin,
	}); err != nil {
		t.Fatalf("Create(admin) error = %v", err)
	}
	handler := server.Handler()

	readerToken := loginAndGetToken(t, handler, "reader", "reader password")
	adminToken := loginAndGetToken(t, handler, "boss", "boss password")

	createBody := []byte(`{"name":"Own","kind":"books","sourceType":"folder","rootPath":"x"}`)

	// Reader может читать каталог.
	request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries", nil)
	request.Header.Set("Authorization", "Bearer "+readerToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Errorf("reader GET /libraries status = %d, want 200", response.Code)
	}

	// Не может создавать библиотеки.
	request = httptest.NewRequest(http.MethodPost, "/api/v1/libraries", bytes.NewReader(createBody))
	request.Header.Set("Authorization", "Bearer "+readerToken)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Errorf("reader POST /libraries status = %d, want 403", response.Code)
	}

	// Admin может.
	request = httptest.NewRequest(http.MethodPost, "/api/v1/libraries", bytes.NewReader(createBody))
	request.Header.Set("Authorization", "Bearer "+adminToken)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Errorf("admin POST /libraries status = %d, want 201", response.Code)
	}

	// Управление пользователями — только admin.
	request = httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	request.Header.Set("Authorization", "Bearer "+readerToken)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Errorf("reader GET /users status = %d, want 403", response.Code)
	}
}

func TestAuthLoginRateLimit(t *testing.T) {
	t.Parallel()

	server, userService := newAuthTestServer(t, "required")
	if _, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "victim", Password: "victim password",
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	handler := server.Handler()

	body := []byte(`{"login":"victim","password":"wrong password"}`)
	var lastStatus int
	for attempt := 0; attempt < 6; attempt++ {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		lastStatus = response.Code
	}
	if lastStatus != http.StatusTooManyRequests {
		t.Errorf("login attempt 6 status = %d, want 429", lastStatus)
	}
}

func TestAuthOIDCDisabledWithoutConfig(t *testing.T) {
	t.Parallel()

	handler, _ := newAuthTestServer(t, "auto")
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login", nil)
	response := httptest.NewRecorder()
	handler.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Errorf("GET /auth/oidc/login without config status = %d, want 404", response.Code)
	}
}
