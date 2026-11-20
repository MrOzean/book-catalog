package httpserver

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/jobs"
)

// handleGetPublication возвращает карточку одной публикации активного
// поколения по UUID из query-параметра id.
//
//	@Summary		Публикация по ID
//	@Description	Возвращает карточку публикации по UUID: метаданные, авторы, серия и файловый локатор.
//	@Tags			publications
//	@Produce		json
//	@Param			id	query		string	true	"UUID публикации"
//	@Success		200	{object}	catalog.Publication
//	@Failure		400	{object}	ErrorResponse
//	@Failure		404	{object}	ErrorResponse
//	@Router			/api/v1/publications [get]
func (s *Server) handleGetPublication(w http.ResponseWriter, r *http.Request) {
	publicationID, err := parseRequiredUUIDQuery(w, r, "id")
	if err != nil {
		return
	}
	publication, err := s.deps.Importer.GetPublication(r.Context(), publicationID)
	if err != nil {
		// Маппинг ошибок: публикация не найдена → 404, ошибки валидации
		// UUID → 400, остальное → 500 с Error-логом.
		if errors.Is(err, catalog.ErrPublicationNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "publication not found"})
			return
		}
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return
		}
		s.logger.Error("get publication failed", "publication_id", publicationID, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load publication"})
		return
	}
	writeJSON(w, http.StatusOK, publication)
}

// parseRequiredUUIDQuery читает обязательный UUID из query-параметра.
func parseRequiredUUIDQuery(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " is required"})
		return uuid.Nil, errors.New(name + " is required")
	}
	value, err := uuid.Parse(raw)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": name + " must be a valid UUID"})
		return uuid.Nil, err
	}
	return value, nil
}

// handleUpdateLibrary применяет частичное обновление библиотеки:
// имя, пути, coversPath, enabled, parserProfile. Тип библиотеки
// (kind/sourceType) неизменяем.
//
//	@Summary		Обновить библиотеку
//	@Description	Частично обновляет параметры библиотеки (name, rootPath, catalogPath, coversPath, enabled, parserProfile). Неизменяемые поля можно не передавать.
//	@Tags			libraries
//	@Accept			json
//	@Produce		json
//	@Param			request	body		catalog.UpdateLibraryInput	true	"UUID и обновляемые поля"
//	@Success		200		{object}	catalog.Library
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/libraries [patch]
func (s *Server) handleUpdateLibrary(w http.ResponseWriter, r *http.Request) {
	var input catalog.UpdateLibraryInput
	if err := decodeJSON(w, r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if input.ID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}
	library, err := s.deps.Catalog.UpdateLibrary(r.Context(), input.ID, input)
	if err != nil {
		s.writeCatalogError(w, err, "update library")
		return
	}
	s.logger.Info("library updated", "library_id", library.ID, "name", library.Name)
	writeJSON(w, http.StatusOK, library)
}

// handleRefreshAvailability ставит фоновую задачу пересчёта доступности
// архивных файлов библиотеки по фактическому набору архивов на диске.
//
//	@Summary		Обновить доступность архивов
//	@Description	Ставит фоновую задачу library.refresh_availability: сверяет индекс архивов библиотеки с диском и переводит media-файлы missing↔available. Полезно после дозакачки архивов без полного импорта.
//	@Tags			libraries
//	@Accept			json
//	@Produce		json
//	@Param			request	body		catalog.LibraryCleanupRequest	true	"UUID библиотеки"
//	@Success		202		{object}	jobs.Job
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/libraries/refresh-availability [post]
func (s *Server) handleRefreshAvailability(w http.ResponseWriter, r *http.Request) {
	var request catalog.LibraryCleanupRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.Catalog.ValidateLibraryOperation(r.Context(), request.LibraryID); err != nil {
		s.writeCatalogError(w, err, "refresh availability")
		return
	}
	job, err := s.deps.Jobs.Submit(jobs.SubmitOptions{
		Kind:      jobs.KindLibraryRefreshAvailability,
		LibraryID: request.LibraryID,
		Key:       libraryJobKey(jobs.KindLibraryRefreshAvailability, request.LibraryID),
		Run: func(ctx context.Context) (any, error) {
			return s.deps.Importer.RefreshAvailability(ctx, request.LibraryID)
		},
	})
	if err != nil {
		s.writeJobSubmitError(w, err, "refresh availability")
		return
	}
	s.logger.Info("availability refresh job submitted", "library_id", request.LibraryID, "job_id", job.ID)
	writeJSON(w, http.StatusAccepted, job)
}
