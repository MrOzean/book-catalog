package httpserver

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/oidc"
	"bookcatalog/internal/users"
)

// sessionCookie — HttpOnly-куки браузерной сессии. Bearer-токен из
// Authorization используется API-клиентами (OPDS, KOSync, будущий sync).
const sessionCookie = "bookcatalog_session"

// userContextKey — ключ контекста, под которым requireAuth кладёт
// аутентифицированного пользователя.
type userContextKey struct{}

// openModeUser — синтетический пользователь режима открытого доступа: роль
// admin, чтобы поведение open mode совпадало с поведением единственного
// локального админа ранних версий.
var openModeUser = users.User{
	ID:    uuid.Nil,
	Login: "open-mode",
	Role:  users.RoleAdmin,
}

// userFromContext возвращает пользователя, положенного requireAuth,
// и признак его наличия.
func userFromContext(ctx context.Context) (users.User, bool) {
	user, ok := ctx.Value(userContextKey{}).(users.User)
	return user, ok
}

// authOpen сообщает, требуется ли авторизация для данного запроса.
// nil Users (тесты, служебные сборки) означает полностью открытый доступ.
func (s *Server) authOpen() bool {
	if s.deps.Users == nil {
		return true
	}
	switch s.deps.AuthMode {
	case "open":
		return true
	case "required":
		return false
	default: // "auto"
		return !s.deps.Users.HasUsers()
	}
}

// requireAuth пропускает запрос с пользователем в контексте. В open mode
// контекст получает синтетического админа; в закрытом режиме без валидного
// токена запрос отклоняется 401.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.deps.Users == nil {
			next(w, r)
			return
		}
		if s.authOpen() {
			ctx := context.WithValue(r.Context(), userContextKey{}, openModeUser)
			next(w, r.WithContext(ctx))
			return
		}
		token := sessionToken(r)
		if token == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		user, err := s.deps.Users.ValidateToken(r.Context(), token)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid or expired session"})
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey{}, user)
		next(w, r.WithContext(ctx))
	}
}

// requireAdmin дополнительно требует роль admin (open mode её гарантирует).
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		user, ok := userFromContext(r.Context())
		if ok && user.Role != users.RoleAdmin {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin role is required"})
			return
		}
		next(w, r)
	})
}

// sessionToken извлекает токен сессии: Bearer-токен из Authorization
// (API-клиенты) либо значение сессионной куки (браузер).
func sessionToken(r *http.Request) string {
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
	}
	cookie, err := r.Cookie(sessionCookie)
	if err == nil {
		return cookie.Value
	}
	return ""
}

// setSessionCookie устанавливает HttpOnly-куки сессии с временем жизни.
func setSessionCookie(w http.ResponseWriter, token string, expiresAt time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		Expires:  expiresAt,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearSessionCookie инвалидирует куки в браузере (пустое значение, MaxAge<0).
func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// LoginRequest — логин и пароль для входа по паролю.
type LoginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

// LoginResponse — Bearer-токен сессии и профиль пользователя.
type LoginResponse struct {
	Token     string     `json:"token"`
	ExpiresAt time.Time  `json:"expiresAt"`
	User      users.User `json:"user"`
}

// handleLogin аутентифицирует локального пользователя по паролю.
// Rate limit: не более 5 попыток в минуту с одного адреса.
//
//	@Summary		Вход
//	@Description	Аутентифицирует пользователя по логину и паролю, возвращает Bearer-токен и устанавливает сессионную куки. При включённом open mode вход не требуется.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		LoginRequest	true	"Логин и пароль"
//	@Success		200		{object}	LoginResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		429		{object}	ErrorResponse
//	@Router			/api/v1/auth/login [post]
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.deps.Users == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "authentication is not configured"})
		return
	}
	var request LoginRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	key := loginRateKey(r, request.Login)
	if !s.loginLimiter.allow(key, time.Now()) {
		// Rate limit сработал — Warn: это 4xx-ситуация, требующая внимания
		// (возможный перебор паролей). Логин логируем, пароль — нет.
		s.logger.Warn("login rate limit exceeded", "login", request.Login, "remote_addr", r.RemoteAddr)
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many login attempts, try again later"})
		return
	}
	session, user, err := s.deps.Users.Login(r.Context(), request.Login, request.Password)
	if err != nil {
		if errors.Is(err, users.ErrInvalidCredentials) {
			s.logger.Warn("login failed: invalid credentials", "login", request.Login)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid login or password"})
			return
		}
		s.logger.Error("login failed", "login", request.Login, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to login"})
		return
	}
	// Пароль и токен сессии в лог не пишем — только логин и id пользователя.
	s.logger.Info("user logged in", "login", user.Login, "user_id", user.ID)
	setSessionCookie(w, session.Token, session.ExpiresAt)
	writeJSON(w, http.StatusOK, LoginResponse{
		Token:     session.Token,
		ExpiresAt: session.ExpiresAt,
		User:      user,
	})
}

// handleLogout завершает текущую сессию.
//
//	@Summary		Выход
//	@Description	Инвалидирует сессию из Bearer-токена или куки и очищает куки.
//	@Tags			auth
//	@Produce		json
//	@Success		200	{object}	map[string]bool
//	@Failure		401	{object}	ErrorResponse
//	@Router			/api/v1/auth/logout [post]
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	token := sessionToken(r)
	if token != "" && s.deps.Users != nil && !s.authOpen() {
		if err := s.deps.Users.Logout(r.Context(), token); err != nil {
			s.logger.Warn("logout failed", "error", err)
		} else if user, ok := userFromContext(r.Context()); ok {
			s.logger.Info("user logged out", "login", user.Login, "user_id", user.ID)
		}
	}
	clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleMe возвращает текущего пользователя.
//
//	@Summary		Текущий пользователь
//	@Description	Возвращает пользователя активной сессии. В open mode возвращает синтетического админа.
//	@Tags			auth
//	@Produce		json
//	@Success		200	{object}	users.User
//	@Failure		401	{object}	ErrorResponse
//	@Router			/api/v1/auth/me [get]
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	writeJSON(w, http.StatusOK, user)
}

// CreateUserRequest — параметры создания локального пользователя (admin).
type CreateUserRequest struct {
	Login       string     `json:"login"`
	Password    string     `json:"password"`
	Role        users.Role `json:"role"`
	DisplayName string     `json:"displayName,omitempty"`
}

// SetUserPasswordRequest — UUID пользователя и новый пароль (admin).
type SetUserPasswordRequest struct {
	UserID   uuid.UUID `json:"userId"`
	Password string    `json:"password"`
}

// SetUserRoleRequest — UUID пользователя и новая роль (admin).
type SetUserRoleRequest struct {
	UserID uuid.UUID  `json:"userId"`
	Role   users.Role `json:"role"`
}

// handleListUsers возвращает всех пользователей (admin).
//
//	@Summary		Список пользователей
//	@Description	Возвращает локальных и OIDC-пользователей. Только для admin.
//	@Tags			auth
//	@Produce		json
//	@Success		200	{object}	map[string][]users.User
//	@Failure		403	{object}	ErrorResponse
//	@Router			/api/v1/users [get]
func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	usersList, err := s.deps.Users.List(r.Context())
	if err != nil {
		s.logger.Error("list users failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to list users"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": usersList})
}

// handleCreateUser создаёт локального пользователя (admin).
//
//	@Summary		Создать пользователя
//	@Description	Создаёт локального пользователя с паролем и ролью admin или reader. Только для admin.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		CreateUserRequest	true	"Параметры пользователя"
//	@Success		201		{object}	users.User
//	@Failure		400		{object}	ErrorResponse
//	@Failure		403		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/users [post]
func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var request CreateUserRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	user, err := s.deps.Users.Create(r.Context(), users.CreateUserInput{
		Login:       request.Login,
		Password:    request.Password,
		Role:        request.Role,
		DisplayName: request.DisplayName,
	})
	if err != nil {
		switch {
		case errors.Is(err, users.ErrLoginTaken):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		case errors.As(err, new(users.ValidationError)):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		default:
			s.logger.Error("create user failed", "login", request.Login, "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create user"})
		}
		return
	}
	s.logger.Info("user created", "login", user.Login, "user_id", user.ID, "role", string(user.Role))
	writeJSON(w, http.StatusCreated, user)
}

// handleSetUserPassword меняет пароль пользователя (admin).
//
//	@Summary		Сменить пароль
//	@Description	Устанавливает новый пароль локальному пользователю. Только для admin.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		SetUserPasswordRequest	true	"UUID пользователя и новый пароль"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		403		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/users/password [post]
func (s *Server) handleSetUserPassword(w http.ResponseWriter, r *http.Request) {
	var request SetUserPasswordRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.Users.SetPassword(r.Context(), request.UserID, request.Password); err != nil {
		s.writeUserError(w, err, "set password")
		return
	}
	s.logger.Info("user password changed", "user_id", request.UserID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleSetUserRole меняет роль пользователя (admin).
//
//	@Summary		Сменить роль
//	@Description	Назначает пользователю роль admin или reader. Только для admin.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		SetUserRoleRequest	true	"UUID пользователя и новая роль"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		403		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/users/role [post]
func (s *Server) handleSetUserRole(w http.ResponseWriter, r *http.Request) {
	var request SetUserRoleRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.Users.SetRole(r.Context(), request.UserID, request.Role); err != nil {
		s.writeUserError(w, err, "set role")
		return
	}
	s.logger.Info("user role changed", "user_id", request.UserID, "role", string(request.Role))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// writeUserError мапит ошибки users-сервиса на HTTP-статусы:
// ошибки валидации и слабый пароль → 400, отсутствие пользователя → 404,
// остальное → 500 с Error-логом.
func (s *Server) writeUserError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.As(err, new(users.ValidationError)), errors.Is(err, users.ErrWeakPassword):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, users.ErrUserNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
	default:
		s.logger.Error(operation+" failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to " + operation})
	}
}

// handleOIDCLogin перенаправляет браузер на authorization endpoint провайдера.
//
//	@Summary		Вход через OIDC
//	@Description	Перенаправляет на внешнего провайдера (Authelia, Keycloak, Authentik, PocketID). Требуется конфигурация BOOKCATALOG_OIDC_ISSUER.
//	@Tags			auth
//	@Produce		plain
//	@Success		302	{string}	string	"Redirect на провайдера"
//	@Failure		404	{object}	ErrorResponse
//	@Failure		502	{object}	ErrorResponse
//	@Router			/api/v1/auth/oidc/login [get]
func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	if s.deps.OIDC == nil || !s.deps.OIDC.Enabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "OIDC is not configured"})
		return
	}
	loginURL, err := s.deps.OIDC.LoginURL(r.Context())
	if err != nil {
		s.logger.Error("build OIDC login URL failed", "error", err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "OIDC provider is unavailable"})
		return
	}
	http.Redirect(w, r, loginURL, http.StatusFound)
}

// handleOIDCCallback завершает OIDC-вход: верифицирует ID-токен,
// создаёт/обновляет пользователя и сессию, перенаправляет в UI.
//
//	@Summary		OIDC callback
//	@Description	Точка возврата провайдера: обменивает код на ID-токен, создаёт сессию и перенаправляет в UI.
//	@Tags			auth
//	@Produce		plain
//	@Param			code	query	string	true	"Authorization code"
//	@Param			state	query	string	true	"Login state"
//	@Success		302	{string}	string	"Redirect в UI с сессионной куки"
//	@Failure		400	{object}	ErrorResponse
//	@Failure		502	{object}	ErrorResponse
//	@Router			/api/v1/auth/oidc/callback [get]
func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if s.deps.OIDC == nil || !s.deps.OIDC.Enabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "OIDC is not configured"})
		return
	}
	query := r.URL.Query()
	if providerError := query.Get("error"); providerError != "" {
		s.logger.Warn("OIDC provider returned an error", "error", providerError,
			"description", query.Get("error_description"))
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "OIDC login failed: " + providerError,
		})
		return
	}
	// HandleCallback обменивает code на ID-токен и верифицирует state и nonce:
	// state сверяется с одноразовым значением, сохранённым при построении
	// LoginURL (защита от CSRF), nonce — с claim'ом ID-токена (защита от
	// replay). Невалидный state мапится на 400, сбой провайдера — на 502.
	identity, err := s.deps.OIDC.HandleCallback(r.Context(), query.Get("state"), query.Get("code"))
	if err != nil {
		s.logger.Warn("OIDC callback failed", "error", err)
		status := http.StatusBadGateway
		if errors.Is(err, oidc.ErrUnknownState) {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"error": "OIDC login failed"})
		return
	}
	user, err := s.deps.Users.UpsertOIDCUser(r.Context(), users.ExternalIdentity{
		Issuer:      identity.Issuer,
		Subject:     identity.Subject,
		Login:       identity.Login,
		DisplayName: identity.DisplayName,
		Admin:       identity.Admin,
	})
	if err != nil {
		s.logger.Error("upsert OIDC user failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to provision user"})
		return
	}
	session, err := s.deps.Users.CreateOIDCSession(r.Context(), user.ID)
	if err != nil {
		s.logger.Error("create OIDC session failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create session"})
		return
	}
	setSessionCookie(w, session.Token, session.ExpiresAt)
	s.logger.Info("user logged in via OIDC", "login", user.Login, "user_id", user.ID)
	http.Redirect(w, r, s.deps.UIBaseURL, http.StatusFound)
}

// loginRate — простой in-memory rate limiter для попыток входа.
type loginRate struct {
	mu       sync.Mutex
	attempts map[string]loginAttempts
}

// loginAttempts — счётчик попыток входа внутри текущего окна rate limit.
type loginAttempts struct {
	count   int
	resetAt time.Time
}

// Лимит входа: не более loginRateMaxAttempts попыток за loginRateWindow
// с одного ключа (адрес + логин), далее 429 до конца окна.
const (
	loginRateMaxAttempts = 5
	loginRateWindow      = time.Minute
)

// newLoginRate создаёт пустой in-memory rate limiter входа.
func newLoginRate() *loginRate {
	return &loginRate{attempts: make(map[string]loginAttempts)}
}

// allow разрешает попытку входа, если для ключа не исчерпан лимит.
// Окно начинается заново после resetAt; старые записи не удаляются —
// map маленькая и перезаписывается по мере поступления попыток.
func (limiter *loginRate) allow(key string, now time.Time) bool {
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	window, ok := limiter.attempts[key]
	if !ok || now.After(window.resetAt) {
		limiter.attempts[key] = loginAttempts{count: 1, resetAt: now.Add(loginRateWindow)}
		return true
	}
	window.count++
	limiter.attempts[key] = window
	return window.count <= loginRateMaxAttempts
}

// loginRateKey формирует ключ лимитера: IP-адрес клиента плюс логин
// (в нижнем регистре). Так перебор одного логина с разных адресов и
// разных логинов с одного адреса лимитируются независимо.
func loginRateKey(r *http.Request, login string) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return host + "|" + strings.ToLower(strings.TrimSpace(login))
}
