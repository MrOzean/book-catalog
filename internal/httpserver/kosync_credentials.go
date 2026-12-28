package httpserver

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"bookcatalog/internal/users"
)

// Пароли устройств KOSync в профиле текущего пользователя: те же правила
// управления, что у именованных OPDS-паролей (без возврата секретов в списке).

// CreateKOSyncCredentialRequest — имя устройства и пароль для нового
// пароля устройства KOSync текущего пользователя.
type CreateKOSyncCredentialRequest struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

// DeleteKOSyncCredentialRequest — UUID отзываемого пароля KOSync.
type DeleteKOSyncCredentialRequest struct {
	CredentialID uuid.UUID `json:"credentialId"`
}

// handleListKOSyncCredentials возвращает пароли устройств KOSync текущего
// пользователя без секретов.
//
//	@Summary		Пароли устройств KOSync
//	@Description	Возвращает именованные пароли устройств KOSync (KOReader) текущего пользователя: id, имя, createdAt, lastUsedAt. Сам пароль не возвращается.
//	@Tags			auth
//	@Produce		json
//	@Success		200	{object}	map[string][]users.KOSyncCredential
//	@Failure		401	{object}	ErrorResponse
//	@Router			/api/v1/profile/kosync-credentials [get]
func (s *Server) handleListKOSyncCredentials(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	credentials, err := s.deps.Users.ListKOSyncCredentials(r.Context(), user.ID)
	if err != nil {
		s.writeUserError(w, err, "list KOSync credentials")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": credentials})
}

// handleCreateKOSyncCredential создаёт именованный пароль устройства KOSync.
//
//	@Summary		Создать пароль устройства KOSync
//	@Description	Создаёт именованный отзываемый пароль устройства для KOReader KOSync (в KOReader вводятся логин пользователя и этот пароль; KOReader сам передаёт его MD5 в x-auth-key). Основной пароль аккаунта не используется. Действует политика BOOKCATALOG_KOSYNC_PASSWORD_POLICY.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		CreateKOSyncCredentialRequest	true	"Имя устройства и пароль"
//	@Success		201		{object}	users.KOSyncCredential
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/profile/kosync-credentials [post]
func (s *Server) handleCreateKOSyncCredential(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request CreateKOSyncCredentialRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	credential, err := s.deps.Users.CreateKOSyncCredential(r.Context(), user.ID, request.Name, request.Password)
	if err != nil {
		switch {
		case errors.As(err, new(users.ValidationError)):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		case errors.Is(err, users.ErrKOSyncCredentialLimit), errors.Is(err, users.ErrKOSyncCredentialNameTaken):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		default:
			s.writeUserError(w, err, "create KOSync credential")
		}
		return
	}
	writeJSON(w, http.StatusCreated, credential)
}

// handleDeleteKOSyncCredential отзывает пароль устройства KOSync текущего
// пользователя.
//
//	@Summary		Отозвать пароль устройства KOSync
//	@Description	Отзывает именованный пароль устройства KOSync. После отзыва x-auth-key, вычисленный от этого пароля, перестаёт приниматься.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		DeleteKOSyncCredentialRequest	true	"UUID пароля KOSync"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/profile/kosync-credentials/delete [post]
func (s *Server) handleDeleteKOSyncCredential(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request DeleteKOSyncCredentialRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if request.CredentialID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "credentialId is required"})
		return
	}
	if err := s.deps.Users.DeleteKOSyncCredential(r.Context(), user.ID, request.CredentialID); err != nil {
		if errors.Is(err, users.ErrKOSyncCredentialNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "KOSync credential not found"})
			return
		}
		s.writeUserError(w, err, "delete KOSync credential")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
