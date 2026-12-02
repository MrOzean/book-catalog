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

func TestAuthMethodsEndpoint(t *testing.T) {
	t.Parallel()

	handler, _ := newAuthTestServer(t, "auto")
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/methods", nil)
	response := httptest.NewRecorder()
	handler.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET /auth/methods status = %d, want 200", response.Code)
	}
	var methods AuthMethodsResponse
	if err := json.NewDecoder(response.Body).Decode(&methods); err != nil {
		t.Fatalf("decode methods: %v", err)
	}
	if !methods.Password || methods.OIDC {
		t.Errorf("methods = %+v, want password=true oidc=false", methods)
	}
}

func TestProfileEndpoints(t *testing.T) {
	t.Parallel()

	server, userService := newAuthTestServer(t, "required")
	user, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "paula", Password: "first password",
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	handler := server.Handler()
	token := loginAndGetToken(t, handler, "paula", "first password")
	otherToken := loginAndGetToken(t, handler, "paula", "first password")

	// Без токена профиль недоступен.
	request := httptest.NewRequest(http.MethodPatch, "/api/v1/profile", bytes.NewReader([]byte(`{"displayName":"X"}`)))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("PATCH /profile without token status = %d, want 401", response.Code)
	}

	// Смена отображаемого имени.
	request = httptest.NewRequest(http.MethodPatch, "/api/v1/profile", bytes.NewReader([]byte(`{"displayName":"Paula Reader"}`)))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("PATCH /profile status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	var updated users.User
	if err := json.NewDecoder(response.Body).Decode(&updated); err != nil {
		t.Fatalf("decode profile: %v", err)
	}
	if updated.ID != user.ID || updated.DisplayName != "Paula Reader" {
		t.Errorf("profile = %+v", updated)
	}

	// Неверный текущий пароль — 400, а не 401 (иначе UI разлогинит).
	request = httptest.NewRequest(http.MethodPost, "/api/v1/profile/password",
		bytes.NewReader([]byte(`{"currentPassword":"wrong","newPassword":"second password"}`)))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Errorf("change password with wrong current status = %d, want 400", response.Code)
	}

	// Успешная смена: текущая сессия живёт, другая завершена.
	request = httptest.NewRequest(http.MethodPost, "/api/v1/profile/password",
		bytes.NewReader([]byte(`{"currentPassword":"first password","newPassword":"second password"}`)))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("change password status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Errorf("current session after password change status = %d, want 200", response.Code)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.Header.Set("Authorization", "Bearer "+otherToken)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("other session after password change status = %d, want 401", response.Code)
	}
}

func TestSettingsEndpoints(t *testing.T) {
	t.Parallel()

	server, userService := newAuthTestServer(t, "required")
	if _, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "sam", Password: "sam password",
	}); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	handler := server.Handler()
	token := loginAndGetToken(t, handler, "sam", "sam password")

	// До сохранения — пустой объект.
	request := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != "{}\n" {
		t.Errorf("GET /settings = %d %q, want 200 {}", response.Code, response.Body.String())
	}

	// Сохранение и чтение документа.
	document := `{"reader":{"fontSize":18}}`
	request = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader([]byte(document)))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("PUT /settings status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Body.String() != document+"\n" {
		t.Errorf("GET /settings after put = %d %q", response.Code, response.Body.String())
	}

	// Не объект — 400.
	request = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader([]byte(`[1,2]`)))
	request.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Errorf("PUT /settings array status = %d, want 400", response.Code)
	}
}

func TestDeleteUserEndpoint(t *testing.T) {
	t.Parallel()

	server, userService := newAuthTestServer(t, "required")
	admin, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "tina", Password: "tina password", Role: users.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("Create(admin) error = %v", err)
	}
	reader, err := userService.Create(context.Background(), users.CreateUserInput{
		Login: "uma", Password: "uma password",
	})
	if err != nil {
		t.Fatalf("Create(reader) error = %v", err)
	}
	handler := server.Handler()
	adminToken := loginAndGetToken(t, handler, "tina", "tina password")
	readerToken := loginAndGetToken(t, handler, "uma", "uma password")

	delete := func(token, id string) *httptest.ResponseRecorder {
		body := []byte(`{"userId":"` + id + `"}`)
		request := httptest.NewRequest(http.MethodPost, "/api/v1/users/delete", bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	// Reader не может удалять пользователей.
	if response := delete(readerToken, admin.ID.String()); response.Code != http.StatusForbidden {
		t.Errorf("reader DELETE status = %d, want 403", response.Code)
	}
	// Admin не может удалить себя.
	if response := delete(adminToken, admin.ID.String()); response.Code != http.StatusBadRequest {
		t.Errorf("self DELETE status = %d, want 400", response.Code)
	}
	// Admin удаляет читателя; его сессия завершается.
	if response := delete(adminToken, reader.ID.String()); response.Code != http.StatusOK {
		t.Fatalf("admin DELETE reader status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.Header.Set("Authorization", "Bearer "+readerToken)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Errorf("deleted user session status = %d, want 401", response.Code)
	}
	// Повторное удаление — 404.
	if response := delete(adminToken, reader.ID.String()); response.Code != http.StatusNotFound {
		t.Errorf("repeated DELETE status = %d, want 404", response.Code)
	}
}

// TestOIDCIdentityEndpoints покрывает привязки OIDC без живого провайдера:
// идентичности создаются через сервис, HTTP-слой проверяется на unlink
// (self-service и admin) и admin relink.
func TestOIDCIdentityEndpoints(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	server, userService := newAuthTestServer(t, "required")
	admin, err := userService.Create(ctx, users.CreateUserInput{
		Login: "olga", Password: "olga password", Role: users.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("Create(admin) error = %v", err)
	}
	oidcUser, err := userService.UpsertOIDCUser(ctx, users.ExternalIdentity{
		Issuer: "https://idp.example.com", Subject: "subject-olga", Login: "olga-idp",
	})
	if err != nil {
		t.Fatalf("UpsertOIDCUser() error = %v", err)
	}
	handler := server.Handler()
	adminToken := loginAndGetToken(t, handler, "olga", "olga password")

	post := func(token, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(body)))
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}

	// Профиль OIDC-only пользователя: привязка есть, пароля нет.
	oidcSession, err := userService.CreateOIDCSession(ctx, oidcUser.ID)
	if err != nil {
		t.Fatalf("CreateOIDCSession() error = %v", err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	request.Header.Set("Authorization", "Bearer "+oidcSession.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("GET /auth/me status = %d, want 200", response.Code)
	}
	var me users.User
	if err := json.NewDecoder(response.Body).Decode(&me); err != nil {
		t.Fatalf("decode me: %v", err)
	}
	if me.HasPassword || len(me.Identities) != 1 {
		t.Errorf("me = %+v, want 1 identity и hasPassword=false", me)
	}

	// Последний способ входа отвязать нельзя — 409.
	unlinkBody := `{"issuer":"https://idp.example.com","subject":"subject-olga"}`
	if response := post(oidcSession.Token, "/api/v1/profile/oidc/unlink", unlinkBody); response.Code != http.StatusConflict {
		t.Errorf("unlink last auth method status = %d, want 409; body: %s", response.Code, response.Body.String())
	}

	// OIDC-only пользователь задаёт первый пароль без текущего.
	if response := post(oidcSession.Token, "/api/v1/profile/password",
		`{"newPassword":"local password"}`); response.Code != http.StatusOK {
		t.Fatalf("set initial password status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	// Теперь отвязка разрешена, и локальный вход работает.
	if response := post(oidcSession.Token, "/api/v1/profile/oidc/unlink", unlinkBody); response.Code != http.StatusOK {
		t.Errorf("unlink after password status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	if _, _, err := userService.Login(ctx, "olga-idp", "local password"); err != nil {
		t.Errorf("Login() with initial password error = %v", err)
	}
	// Повторная отвязка — 404.
	if response := post(oidcSession.Token, "/api/v1/profile/oidc/unlink", unlinkBody); response.Code != http.StatusNotFound {
		t.Errorf("repeated unlink status = %d, want 404", response.Code)
	}

	// Admin relink: провайдер «переехал» (новый issuer), вход создал учётку-
	// дубликат, привязку возвращаем на основную.
	if _, err := userService.UpsertOIDCUser(ctx, users.ExternalIdentity{
		Issuer: "https://moved-idp.example.com", Subject: "subject-olga", Login: "olga-new",
	}); err != nil {
		t.Fatalf("provision duplicate OIDC user error = %v", err)
	}
	relinkBody := `{"userId":"` + admin.ID.String() + `","issuer":"https://moved-idp.example.com","subject":"subject-olga"}`
	if response := post(adminToken, "/api/v1/users/oidc/relink", relinkBody); response.Code != http.StatusOK {
		t.Fatalf("admin relink status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	profile, err := userService.GetProfile(ctx, admin.ID)
	if err != nil {
		t.Fatalf("GetProfile(admin) error = %v", err)
	}
	if len(profile.Identities) != 1 || profile.Identities[0].Subject != "subject-olga" {
		t.Errorf("admin identities = %+v, want привязку subject-olga", profile.Identities)
	}
	// Admin unlink у пользователя с паролем разрешён.
	if response := post(adminToken, "/api/v1/users/oidc/unlink",
		`{"userId":"`+admin.ID.String()+`","issuer":"https://moved-idp.example.com","subject":"subject-olga"}`); response.Code != http.StatusOK {
		t.Errorf("admin unlink status = %d, want 200; body: %s", response.Code, response.Body.String())
	}
	// Admin не может отвязать последний способ входа у OIDC-only пользователя.
	oidcOnly, err := userService.UpsertOIDCUser(ctx, users.ExternalIdentity{
		Issuer: "https://idp.example.com", Subject: "subject-pete", Login: "pete",
	})
	if err != nil {
		t.Fatalf("UpsertOIDCUser(pete) error = %v", err)
	}
	if response := post(adminToken, "/api/v1/users/oidc/unlink",
		`{"userId":"`+oidcOnly.ID.String()+`","issuer":"https://idp.example.com","subject":"subject-pete"}`); response.Code != http.StatusConflict {
		t.Errorf("admin unlink last auth method status = %d, want 409", response.Code)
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
