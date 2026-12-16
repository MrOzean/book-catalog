package httpserver

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"bookcatalog/internal/genres"
	"bookcatalog/internal/jobs"
)

// handleGetGenres возвращает дерево групп и жанров со всеми локализованными
// названиями. Используется UI вместо i18n-справочника и будущим OPDS.
//
//	@Summary		Справочник жанров
//	@Description	Возвращает группы (только навигация) и листовые жанры с локализованными названиями и алиасами по умолчанию.
//	@Tags			genres
//	@Produce		json
//	@Success		200	{object}	genres.Dictionary
//	@Failure		500	{object}	ErrorResponse
//	@Router			/api/v1/genres [get]
func (s *Server) handleGetGenres(w http.ResponseWriter, r *http.Request) {
	dictionary, err := s.deps.Genres.GetDictionary(r.Context())
	if err != nil {
		s.writeGenreError(w, err, "get genres")
		return
	}
	writeJSON(w, http.StatusOK, dictionary)
}

// handleGetAdminGenres возвращает полный админский справочник: группы и
// жанры с порядком, происхождением и локализованными названиями.
//
//	@Summary		Админский справочник жанров
//	@Description	Группы и жанры с order/origin/names для управления справочником в админке.
//	@Tags			genres
//	@Produce		json
//	@Success		200	{object}	genres.AdminCatalog
//	@Failure		500	{object}	ErrorResponse
//	@Router			/api/v1/genres/manage [get]
func (s *Server) handleGetAdminGenres(w http.ResponseWriter, r *http.Request) {
	catalog, err := s.deps.Genres.GetAdminCatalog(r.Context())
	if err != nil {
		s.writeGenreError(w, err, "get admin genres")
		return
	}
	writeJSON(w, http.StatusOK, catalog)
}

// handleCreateGenreGroup создаёт пользовательскую группу жанров.
//
//	@Summary		Создать группу жанров
//	@Description	Создаёт пользовательскую группу (навигация) с локализованными названиями.
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		genres.CreateGroupInput	true	"Группа"
//	@Success		200		{object}	genres.GroupRecord
//	@Failure		400		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/genres/groups [post]
func (s *Server) handleCreateGenreGroup(w http.ResponseWriter, r *http.Request) {
	var request genres.CreateGroupInput
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	record, err := s.deps.Genres.CreateGroup(r.Context(), request)
	if err != nil {
		s.writeGenreError(w, err, "create genre group")
		return
	}
	writeJSON(w, http.StatusOK, record)
}

// handleUpdateGenreGroup изменяет порядок и названия группы.
//
//	@Summary		Изменить группу жанров
//	@Description	Обновляет порядок и локализованные названия группы жанров.
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		genres.UpdateGroupInput	true	"Изменения группы"
//	@Success		200		{object}	genres.GroupRecord
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/genres/groups [patch]
func (s *Server) handleUpdateGenreGroup(w http.ResponseWriter, r *http.Request) {
	var request genres.UpdateGroupInput
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	record, err := s.deps.Genres.UpdateGroup(r.Context(), request)
	if err != nil {
		s.writeGenreError(w, err, "update genre group")
		return
	}
	writeJSON(w, http.StatusOK, record)
}

// DeleteGenreGroupRequest — удаление пользовательской группы.
type DeleteGenreGroupRequest struct {
	ID string `json:"id"`
}

// handleDeleteGenreGroup удаляет пустую пользовательскую группу.
//
//	@Summary		Удалить группу жанров
//	@Description	Удаляет пользовательскую группу жанров (встроенные и непустые удалить нельзя).
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		DeleteGenreGroupRequest	true	"ID группы"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/genres/groups/delete [post]
func (s *Server) handleDeleteGenreGroup(w http.ResponseWriter, r *http.Request) {
	var request DeleteGenreGroupRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(request.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}
	if err := s.deps.Genres.DeleteGroup(r.Context(), request.ID); err != nil {
		s.writeGenreError(w, err, "delete genre group")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// CreateGenreAliasRequest — создание алиаса жанра.
type CreateGenreAliasRequest struct {
	Alias   string `json:"alias"`
	GenreID string `json:"genreId"`
}

// GenreAliasResponse — результат изменения алиаса и ID поставленной задачи
// пересчёта (если задачи включены).
type GenreAliasResponse struct {
	Alias genres.Alias `json:"alias"`
	JobID string       `json:"jobId,omitempty"`
}

// handleListGenreAliases возвращает страницу алиасов жанров.
//
//	@Summary		Список алиасов жанров
//	@Description	Админский список алиасов с фильтрами по жанру и подстроке.
//	@Tags			genres
//	@Produce		json
//	@Param			genreId	query		string	false	"Фильтр по ID жанра"
//	@Param			search	query		string	false	"Поиск по нормализованному алиасу"
//	@Param			origin	query		string	false	"Происхождение: builtin или custom"
//	@Param			enabled	query		bool	false	"Фильтр по включённости"
//	@Param			page	query		int		false	"Страница (с 1)"
//	@Param			pageSize	query	int		false	"Размер страницы"
//	@Success		200	{object}	genres.AliasPage
//	@Failure		400	{object}	ErrorResponse
//	@Failure		500	{object}	ErrorResponse
//	@Router			/api/v1/genres/aliases [get]
func (s *Server) handleListGenreAliases(w http.ResponseWriter, r *http.Request) {
	page, pageSize, ok := parseGenrePagination(w, r)
	if !ok {
		return
	}
	query := genres.AliasQuery{
		GenreID:  r.URL.Query().Get("genreId"),
		Search:   r.URL.Query().Get("search"),
		Origin:   strings.TrimSpace(r.URL.Query().Get("origin")),
		Page:     page,
		PageSize: pageSize,
	}
	if rawEnabled := strings.TrimSpace(r.URL.Query().Get("enabled")); rawEnabled != "" {
		enabled, err := strconv.ParseBool(rawEnabled)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "enabled must be a boolean"})
			return
		}
		query.Enabled = &enabled
	}
	result, err := s.deps.Genres.ListAliases(r.Context(), query)
	if err != nil {
		s.writeGenreError(w, err, "list genre aliases")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleCreateGenreAlias добавляет алиас и ставит пересчёт публикаций.
//
//	@Summary		Создать алиас жанра
//	@Description	Добавляет сопоставление сырого значения с каноническим жанром и ставит фоновый пересчёт затронутых публикаций.
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		CreateGenreAliasRequest	true	"Алиас и ID жанра"
//	@Success		200		{object}	GenreAliasResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/genres/aliases [post]
func (s *Server) handleCreateGenreAlias(w http.ResponseWriter, r *http.Request) {
	var request CreateGenreAliasRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	alias, norms, err := s.deps.Genres.CreateAlias(r.Context(), request.Alias, request.GenreID)
	if err != nil {
		s.writeGenreError(w, err, "create genre alias")
		return
	}
	jobID := s.queueGenreRemap(r.Context(), norms, false)
	writeJSON(w, http.StatusOK, GenreAliasResponse{Alias: alias, JobID: jobID})
}

// UpdateGenreAliasRequest — изменение алиаса.
type UpdateGenreAliasRequest struct {
	ID      string  `json:"id"`
	Alias   *string `json:"alias,omitempty"`
	GenreID *string `json:"genreId,omitempty"`
	Enabled *bool   `json:"enabled,omitempty"`
}

// handleUpdateGenreAlias меняет алиас/жанр/включённость.
//
//	@Summary		Изменить алиас жанра
//	@Description	Меняет значение, жанр или включённость алиаса и ставит пересчёт затронутых публикаций.
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		UpdateGenreAliasRequest	true	"Поля алиаса"
//	@Success		200		{object}	GenreAliasResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/genres/aliases [patch]
func (s *Server) handleUpdateGenreAlias(w http.ResponseWriter, r *http.Request) {
	var request UpdateGenreAliasRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(request.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}
	alias, norms, err := s.deps.Genres.UpdateAlias(r.Context(), genres.UpdateAliasInput{
		ID:      request.ID,
		Alias:   request.Alias,
		GenreID: request.GenreID,
		Enabled: request.Enabled,
	})
	if err != nil {
		s.writeGenreError(w, err, "update genre alias")
		return
	}
	jobID := s.queueGenreRemap(r.Context(), norms, false)
	writeJSON(w, http.StatusOK, GenreAliasResponse{Alias: alias, JobID: jobID})
}

// DeleteGenreAliasRequest — удаление/отключение алиаса.
type DeleteGenreAliasRequest struct {
	ID string `json:"id"`
}

// GenreJobResponse — ответ мутации с идентификатором фоновой задачи.
type GenreJobResponse struct {
	JobID string `json:"jobId,omitempty"`
}

// handleDeleteGenreAlias удаляет пользовательский или отключает встроенный
// алиас.
//
//	@Summary		Удалить алиас жанра
//	@Description	Удаляет пользовательский алиас или отключает встроенный и ставит пересчёт публикаций.
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		DeleteGenreAliasRequest	true	"ID алиаса"
//	@Success		200		{object}	GenreJobResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/genres/aliases/delete [post]
func (s *Server) handleDeleteGenreAlias(w http.ResponseWriter, r *http.Request) {
	var request DeleteGenreAliasRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(request.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}
	norms, err := s.deps.Genres.DeleteAlias(r.Context(), request.ID)
	if err != nil {
		s.writeGenreError(w, err, "delete genre alias")
		return
	}
	writeJSON(w, http.StatusOK, GenreJobResponse{JobID: s.queueGenreRemap(r.Context(), norms, false)})
}

// handleListRawGenres возвращает страницу сырых значений жанров.
//
//	@Summary		Сырые жанры
//	@Description	Нераспознанные значения жанров с числом активных публикаций.
//	@Tags			genres
//	@Produce		json
//	@Param			search		query	string	false	"Поиск по нормализованному значению"
//	@Param			libraryId	query	string	false	"Фильтр по UUID библиотеки"
//	@Param			page		query	int		false	"Страница (с 1)"
//	@Param			pageSize	query	int		false	"Размер страницы"
//	@Success		200			{object}	genres.RawGenrePage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/genres/raw [get]
func (s *Server) handleListRawGenres(w http.ResponseWriter, r *http.Request) {
	page, pageSize, ok := parseGenrePagination(w, r)
	if !ok {
		return
	}
	query := genres.RawGenreQuery{
		Search:   r.URL.Query().Get("search"),
		Page:     page,
		PageSize: pageSize,
	}
	if rawLibraryID := strings.TrimSpace(r.URL.Query().Get("libraryId")); rawLibraryID != "" {
		libraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
			return
		}
		query.LibraryID = libraryID
	}
	result, err := s.deps.Genres.ListRawGenres(r.Context(), query)
	if err != nil {
		s.writeGenreError(w, err, "list raw genres")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// AssignRawGenreRequest — назначение сырых значений на канонический жанр.
type AssignRawGenreRequest struct {
	RawIDs  []int64 `json:"rawIds"`
	GenreID string  `json:"genreId"`
}

// AssignRawGenreResponse — итог назначения сырых жанров.
type AssignRawGenreResponse struct {
	Assigned int    `json:"assigned"`
	JobID    string `json:"jobId,omitempty"`
}

// handleAssignRawGenre создаёт алиасы для выбранных сырых значений и ставит
// пересчёт публикаций.
//
//	@Summary		Назначить сырые жанры
//	@Description	Создаёт алиасы для сырых значений на указанный жанр и ставит фоновый пересчёт.
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		AssignRawGenreRequest	true	"ID сырых значений и жанр"
//	@Success		200		{object}	AssignRawGenreResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/genres/raw/assign [post]
func (s *Server) handleAssignRawGenre(w http.ResponseWriter, r *http.Request) {
	var request AssignRawGenreRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if len(request.RawIDs) == 0 || len(request.RawIDs) > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rawIds must contain from 1 to 100 items"})
		return
	}
	assigned, norms, err := s.deps.Genres.AssignRawGenres(r.Context(), request.RawIDs, request.GenreID)
	if err != nil {
		s.writeGenreError(w, err, "assign raw genre")
		return
	}
	jobID := s.queueGenreRemap(r.Context(), norms, false)
	writeJSON(w, http.StatusOK, AssignRawGenreResponse{Assigned: assigned, JobID: jobID})
}

// RemapGenresRequest — запуск пересчёта жанров (опционально только для
// указанных нормализованных значений).
type RemapGenresRequest struct {
	Values []string `json:"values,omitempty"`
}

// handleRemapGenres ставит фоновую задачу пересчёта жанров.
//
//	@Summary		Пересчитать жанры публикаций
//	@Description	Пересчитывает канонические/сырые жанры публикаций по исходным значениям и обновляет поисковый индекс.
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		RemapGenresRequest	false	"Опционально: значения для точечного пересчёта"
//	@Success		202		{object}	jobs.Job
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/genres/remap [post]
func (s *Server) handleRemapGenres(w http.ResponseWriter, r *http.Request) {
	var request RemapGenresRequest
	if r.ContentLength > 0 {
		if err := decodeJSON(w, r, &request); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	if s.deps.Jobs == nil {
		var result genres.RemapResult
		var err error
		if len(request.Values) != 0 {
			result, err = s.deps.Genres.RemapValues(r.Context(), request.Values, nil)
		} else {
			result, err = s.deps.Genres.RemapAll(r.Context(), nil)
		}
		if err != nil {
			s.writeGenreError(w, err, "remap genres")
			return
		}
		writeJSON(w, http.StatusOK, result)
		return
	}
	full := len(request.Values) == 0
	job, err := s.submitGenresRemapJob(request.Values, full)
	if err != nil {
		s.writeJobSubmitError(w, err, "remap genres")
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

// handleCreateGenre создаёт пользовательский жанр.
//
//	@Summary		Создать жанр
//	@Description	Создаёт пользовательский листовой жанр с локализованными названиями.
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		genres.CreateGenreInput	true	"Жанр"
//	@Success		200		{object}	genres.GenreRecord
//	@Failure		400		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/genres [post]
func (s *Server) handleCreateGenre(w http.ResponseWriter, r *http.Request) {
	var request genres.CreateGenreInput
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	record, err := s.deps.Genres.CreateGenre(r.Context(), request)
	if err != nil {
		s.writeGenreError(w, err, "create genre")
		return
	}
	writeJSON(w, http.StatusOK, record)
}

// handleUpdateGenre обновляет жанр/его названия.
//
//	@Summary		Изменить жанр
//	@Description	Обновляет группу/порядок и локализованные названия жанра.
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		genres.UpdateGenreInput	true	"Изменения жанра"
//	@Success		200		{object}	genres.GenreRecord
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/genres [patch]
func (s *Server) handleUpdateGenre(w http.ResponseWriter, r *http.Request) {
	var request genres.UpdateGenreInput
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	record, err := s.deps.Genres.UpdateGenre(r.Context(), request)
	if err != nil {
		s.writeGenreError(w, err, "update genre")
		return
	}
	writeJSON(w, http.StatusOK, record)
}

// DeleteGenreRequest — удаление пользовательского жанра.
type DeleteGenreRequest struct {
	ID string `json:"id"`
}

// GenreDeletedResponse — ответ удаления жанра.
type GenreDeletedResponse struct {
	Deleted bool   `json:"deleted"`
	JobID   string `json:"jobId,omitempty"`
}

// handleDeleteGenre удаляет пользовательский жанр.
//
//	@Summary		Удалить жанр
//	@Description	Удаляет пользовательский жанр (встроенные жанры удалить нельзя).
//	@Tags			genres
//	@Accept			json
//	@Produce		json
//	@Param			request	body		DeleteGenreRequest	true	"ID жанра"
//	@Success		200		{object}	GenreDeletedResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/genres/delete [post]
func (s *Server) handleDeleteGenre(w http.ResponseWriter, r *http.Request) {
	var request DeleteGenreRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if strings.TrimSpace(request.ID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "id is required"})
		return
	}
	norms, err := s.deps.Genres.DeleteGenre(r.Context(), request.ID)
	if err != nil {
		s.writeGenreError(w, err, "delete genre")
		return
	}
	jobID := s.queueGenreRemap(r.Context(), norms, false)
	writeJSON(w, http.StatusOK, GenreDeletedResponse{Deleted: true, JobID: jobID})
}

func (s *Server) queueGenreRemap(ctx context.Context, norms []string, full bool) string {
	if s.deps.Jobs == nil {
		if full {
			if _, err := s.deps.Genres.RemapAll(ctx, nil); err != nil {
				s.logger.Warn("synchronous genre remap failed", "error", err)
			}
		} else if len(norms) != 0 {
			if _, err := s.deps.Genres.RemapValues(ctx, norms, nil); err != nil {
				s.logger.Warn("synchronous genre remap failed", "error", err)
			}
		}
		return ""
	}
	job, err := s.submitGenresRemapJob(norms, full)
	if err != nil {
		s.logger.Warn("submit genre remap job failed", "error", err)
		return ""
	}
	return job.ID.String()
}

func (s *Server) submitGenresRemapJob(norms []string, full bool) (jobs.Job, error) {
	values := append([]string(nil), norms...)
	return s.deps.Jobs.Submit(jobs.SubmitOptions{
		Kind:      jobs.KindGenresRemap,
		Exclusive: true,
		Serial:    string(jobs.KindGenresRemap),
		Run: func(ctx context.Context) (any, error) {
			progress := func(processed, total int64) {
				jobs.ReportProgress(ctx, jobs.Progress{Processed: processed, Total: total})
			}
			if full {
				return s.deps.Genres.RemapAll(ctx, progress)
			}
			return s.deps.Genres.RemapValues(ctx, values, progress)
		},
	})
}

func (s *Server) writeGenreError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, genres.ErrValidation):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	case errors.Is(err, genres.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, genres.ErrConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, context.DeadlineExceeded):
		s.logger.Warn(operation+" timed out", "error", err)
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "server is busy, try again later"})
	default:
		s.logger.Error(operation+" failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to " + operation})
	}
}

func parseGenrePagination(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	page := 1
	pageSize := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("page")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "page must be a positive integer"})
			return 0, 0, false
		}
		page = parsed
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("pageSize")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pageSize must be a positive integer"})
			return 0, 0, false
		}
		if parsed > 200 {
			parsed = 200
		}
		pageSize = parsed
	}
	return page, pageSize, true
}
