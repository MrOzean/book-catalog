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

// GetPublicationsBatchRequest — тело пакетной загрузки карточек публикаций.
type GetPublicationsBatchRequest struct {
	IDs []uuid.UUID `json:"ids"`
}

// GetPublicationsBatchResponse — карточки найденных публикаций.
type GetPublicationsBatchResponse struct {
	Items []catalog.Publication `json:"items"`
}

const maxPublicationsBatch = 200

// handleGetPublicationsBatch возвращает карточки публикаций по списку ID
// (локальные элементы личных полок и офлайн-кэша). Отсутствующие пропускаются,
// порядок восстанавливает клиент.
//
//	@Summary		Публикации пакетом
//	@Description	Возвращает карточки публикаций по списку UUID (до 200). Ненайденные ID пропускаются.
//	@Tags			publications
//	@Accept			json
//	@Produce		json
//	@Param			request	body		GetPublicationsBatchRequest	true	"Список UUID публикаций"
//	@Success		200		{object}	GetPublicationsBatchResponse
//	@Failure		400		{object}	ErrorResponse
//	@Router			/api/v1/publications/batch [post]
func (s *Server) handleGetPublicationsBatch(w http.ResponseWriter, r *http.Request) {
	var request GetPublicationsBatchRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if len(request.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ids is required"})
		return
	}
	if len(request.IDs) > maxPublicationsBatch {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many ids (max 200)"})
		return
	}
	publications, err := s.deps.Importer.ListPublicationsByIDs(r.Context(), request.IDs)
	if err != nil {
		s.logger.Error("batch load publications failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load publications"})
		return
	}
	if publications == nil {
		publications = []catalog.Publication{}
	}
	writeJSON(w, http.StatusOK, GetPublicationsBatchResponse{Items: publications})
}

// handleGetNextInSeries возвращает следующий том серии после заданной
// публикации (для фоновой предзагрузки читалкой). Следующего тома нет
// (последний том, серия без номера) — 204 без тела: для предзагрузки это
// штатное состояние, а не ошибка.
//
//	@Summary		Следующий том серии
//	@Description	Возвращает ближайший следующий том той же серии с доступным файлом. 204 — следующего тома нет.
//	@Tags			publications
//	@Produce		json
//	@Param			id	query		string	true	"UUID текущей публикации"
//	@Success		200	{object}	catalog.Publication
//	@Success		204
//	@Failure		400	{object}	ErrorResponse
//	@Failure		404	{object}	ErrorResponse
//	@Router			/api/v1/publications/next-in-series [get]
func (s *Server) handleGetNextInSeries(w http.ResponseWriter, r *http.Request) {
	publicationID, err := parseRequiredUUIDQuery(w, r, "id")
	if err != nil {
		return
	}
	publication, err := s.deps.Importer.NextInSeries(r.Context(), publicationID)
	if err != nil {
		if errors.Is(err, catalog.ErrNoNextInSeries) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if errors.Is(err, catalog.ErrPublicationNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "publication not found"})
			return
		}
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return
		}
		s.logger.Error("next in series failed", "publication_id", publicationID, "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to resolve next in series"})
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
