package httpserver

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"bookcatalog/internal/users"
)

// AuthMethodsResponse — доступные способы входа. UI запрашивает их до
// показа формы входа, чтобы не рисовать кнопку OIDC и настройки OPDS  при выключенном
// провайдере.
type AuthMethodsResponse struct {
	Password             bool   `json:"password"`
	OIDC                 bool   `json:"oidc"`
	OPDS                 bool   `json:"opds"`
	OPDSPasswordPolicy   string `json:"opdsPasswordPolicy,omitempty"`
	KOSync               bool   `json:"kosync"`
	KOSyncPasswordPolicy string `json:"kosyncPasswordPolicy,omitempty"`
}

// handleAuthMethods возвращает доступные способы аутентификации.
//
//	@Summary		Способы входа
//	@Description	Возвращает доступные способы аутентификации: локальный пароль и OIDC. Открытый endpoint, используется страницей входа.
//	@Tags			auth
//	@Produce		json
//	@Success		200	{object}	AuthMethodsResponse
//	@Router			/api/v1/auth/methods [get]
func (s *Server) handleAuthMethods(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, AuthMethodsResponse{
		Password:             s.deps.Users != nil,
		OIDC:                 s.deps.OIDC != nil && s.deps.OIDC.Enabled(),
		OPDS:                 s.deps.OPDSEnabled,
		OPDSPasswordPolicy:   string(s.deps.OPDSPasswordPolicy),
		KOSync:               s.deps.KOSyncEnabled && s.deps.KOSync != nil,
		KOSyncPasswordPolicy: string(s.deps.KOSyncPasswordPolicy),
	})
}

// UpdateProfileRequest — редактируемые поля собственного профиля.
type UpdateProfileRequest struct {
	DisplayName string `json:"displayName"`
}

// handleUpdateProfile меняет отображаемое имя текущего пользователя.
//
//	@Summary		Обновить профиль
//	@Description	Меняет отображаемое имя текущего пользователя.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		UpdateProfileRequest	true	"Новое отображаемое имя"
//	@Success		200		{object}	users.User
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/profile [patch]
func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request UpdateProfileRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	updated, err := s.deps.Users.UpdateProfile(r.Context(), user.ID, request.DisplayName)
	if err != nil {
		s.writeUserError(w, err, "update profile")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

// ChangeOwnPasswordRequest — текущий и новый пароль для self-service смены.
type ChangeOwnPasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

// handleChangeOwnPassword меняет пароль текущего пользователя с проверкой
// текущего пароля. Текущая сессия сохраняется, остальные завершаются.
//
//	@Summary		Сменить свой пароль
//	@Description	Меняет пароль текущего пользователя после проверки текущего пароля. Если локальный пароль ещё не задан (OIDC-only), первый пароль устанавливается без текущего — активная сессия уже подтвердила личность. Текущая сессия сохраняется, остальные сессии завершаются. Неверный текущий пароль возвращает 400 (не 401), чтобы UI не разлогинивал пользователя.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		ChangeOwnPasswordRequest	true	"Текущий и новый пароль"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Router			/api/v1/profile/password [post]
func (s *Server) handleChangeOwnPassword(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request ChangeOwnPasswordRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	err := s.deps.Users.ChangeOwnPassword(r.Context(), user.ID, request.CurrentPassword, request.NewPassword, sessionToken(r))
	if err != nil {
		switch {
		case errors.Is(err, users.ErrInvalidCredentials):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "current password is incorrect"})
		default:
			s.writeUserError(w, err, "change password")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// UnlinkOwnOIDCRequest — issuer/subject отвязываемой привязки текущего
// пользователя.
type UnlinkOwnOIDCRequest struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

// handleUnlinkOwnOIDC отвязывает OIDC-идентичность от текущего пользователя.
// Последний способ входа отвязать нельзя (409): сначала задайте пароль.
//
//	@Summary		Отвязать OIDC
//	@Description	Удаляет внешнюю идентичность (issuer+subject) у текущего пользователя. Последний способ входа отвязать нельзя — сначала задайте локальный пароль.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		UnlinkOwnOIDCRequest	true	"Привязка"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/profile/oidc/unlink [post]
func (s *Server) handleUnlinkOwnOIDC(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request UnlinkOwnOIDCRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.Users.UnlinkOIDCIdentity(r.Context(), user.ID, request.Issuer, request.Subject); err != nil {
		s.writeOIDCLinkError(w, err, "unlink OIDC identity")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// DeleteUserRequest — UUID удаляемого пользователя (admin).
type DeleteUserRequest struct {
	UserID uuid.UUID `json:"userId"`
}

// handleDeleteUser удаляет пользователя (admin). Нельзя удалить себя и
// последнего администратора.
//
//	@Summary		Удалить пользователя
//	@Description	Удаляет пользователя вместе с сессиями и настройками. Нельзя удалить собственную учётную запись и последнего администратора. Только для admin.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		DeleteUserRequest	true	"UUID пользователя"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		403		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/users/delete [post]
func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	var request DeleteUserRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	userID := request.UserID
	actor, _ := userFromContext(r.Context())
	if err := s.deps.Users.DeleteUser(r.Context(), actor.ID, userID); err != nil {
		switch {
		case errors.Is(err, users.ErrCannotDeleteSelf):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		case errors.Is(err, users.ErrLastAdmin):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		default:
			s.writeUserError(w, err, "delete user")
		}
		return
	}
	s.logger.Info("user deleted", "user_id", userID, "actor_id", actor.ID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleGetSettings возвращает JSON-документ настроек текущего пользователя
// (настройки читалки и прочие клиентские предпочтения). Пока настройки не
// сохранялись, возвращается пустой объект.
//
//	@Summary		Настройки пользователя
//	@Description	Возвращает JSON-документ персональных настроек текущего пользователя. Пока настройки не сохранялись — пустой объект.
//	@Tags			auth
//	@Produce		json
//	@Success		200	{object}	map[string]interface{}
//	@Failure		401	{object}	ErrorResponse
//	@Router			/api/v1/settings [get]
func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	settings, err := s.deps.Users.GetSettings(r.Context(), user.ID)
	if err != nil {
		s.writeUserError(w, err, "load settings")
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(settings))
}

// handlePutSettings сохраняет JSON-документ настроек текущего пользователя.
// Документ заменяется целиком: слияние отдельных ключей — забота клиента.
//
//	@Summary		Сохранить настройки пользователя
//	@Description	Заменяет JSON-документ персональных настроек текущего пользователя. Документ обязан быть JSON-объектом размером до 64 КиБ.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			settings	body		map[string]interface{}	true	"JSON-объект настроек"
//	@Success		200			{object}	map[string]bool
//	@Failure		400			{object}	ErrorResponse
//	@Failure		401			{object}	ErrorResponse
//	@Router			/api/v1/settings [put]
func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var settings json.RawMessage
	if err := decodeJSON(w, r, &settings); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.Users.PutSettings(r.Context(), user.ID, settings); err != nil {
		s.writeUserError(w, err, "save settings")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
