package httpserver

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"bookcatalog/internal/users"
)

// CreateOPDSCredentialRequest — имя клиента и пароль для нового именованного
// OPDS-пароля текущего пользователя.
type CreateOPDSCredentialRequest struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

// DeleteOPDSCredentialRequest — UUID отзываемого OPDS-пароля.
type DeleteOPDSCredentialRequest struct {
	CredentialID uuid.UUID `json:"credentialId"`
}

// handleListOPDSCredentials возвращает именованные OPDS-пароли текущего
// пользователя без секретов.
//
//	@Summary		OPDS-пароли
//	@Description	Возвращает именованные OPDS-пароли текущего пользователя: id, имя, createdAt, lastUsedAt. Сам пароль не возвращается.
//	@Tags			auth
//	@Produce		json
//	@Success		200	{object}	map[string][]users.OPDSCredential
//	@Failure		401	{object}	ErrorResponse
//	@Router			/api/v1/profile/opds-credentials [get]
func (s *Server) handleListOPDSCredentials(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	credentials, err := s.deps.Users.ListOPDSCredentials(r.Context(), user.ID)
	if err != nil {
		s.writeUserError(w, err, "list OPDS credentials")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": credentials})
}

// handleCreateOPDSCredential создаёт именованный OPDS-пароль для текущего
// пользователя.
//
//	@Summary		Создать OPDS-пароль
//	@Description	Создаёт именованный отзываемый OPDS-пароль для Basic Auth OPDS-клиента. Пользователь задаёт имя и пароль сам; основной пароль аккаунта не используется. Действует политика BOOKCATALOG_OPDS_PASSWORD_POLICY.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		CreateOPDSCredentialRequest	true	"Имя клиента и пароль"
//	@Success		201		{object}	users.OPDSCredential
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/profile/opds-credentials [post]
func (s *Server) handleCreateOPDSCredential(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request CreateOPDSCredentialRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	credential, err := s.deps.Users.CreateOPDSCredential(r.Context(), user.ID, request.Name, request.Password)
	if err != nil {
		switch {
		case errors.As(err, new(users.ValidationError)):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		case errors.Is(err, users.ErrOPDSCredentialLimit), errors.Is(err, users.ErrOPDSCredentialNameTaken):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		default:
			s.writeUserError(w, err, "create OPDS credential")
		}
		return
	}
	writeJSON(w, http.StatusCreated, credential)
}

// handleDeleteOPDSCredential отзывает именованный OPDS-пароль текущего
// пользователя.
//
//	@Summary		Отозвать OPDS-пароль
//	@Description	Отзывает именованный OPDS-пароль текущего пользователя. После отзыва Basic Auth с ним перестаёт работать.
//	@Tags			auth
//	@Accept			json
//	@Produce		json
//	@Param			request	body		DeleteOPDSCredentialRequest	true	"UUID OPDS-пароля"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/profile/opds-credentials/delete [post]
func (s *Server) handleDeleteOPDSCredential(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request DeleteOPDSCredentialRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if request.CredentialID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "credentialId is required"})
		return
	}
	if err := s.deps.Users.DeleteOPDSCredential(r.Context(), user.ID, request.CredentialID); err != nil {
		if errors.Is(err, users.ErrOPDSCredentialNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "OPDS credential not found"})
			return
		}
		s.writeUserError(w, err, "delete OPDS credential")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
