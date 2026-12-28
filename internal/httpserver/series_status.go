package httpserver

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

// ReadingSeriesStatusRequest — тело записи независимого статуса комиксной
// серии. Статус "none" удаляет статус (не затрагивает статусы выпусков).
type ReadingSeriesStatusRequest struct {
	SeriesID  uuid.UUID      `json:"seriesId"`
	Status    reading.Status `json:"status"`
	DeviceID  string         `json:"deviceId,omitempty"`
	UpdatedAt *time.Time     `json:"updatedAt,omitempty"`
	HLC       string         `json:"hlc,omitempty"`
}

// ReadingSeriesIssuesStatusRequest — тело массовой простановки статуса всем
// выпускам комиксной серии. Status "none" сбрасывает статусы выпусков.
type ReadingSeriesIssuesStatusRequest struct {
	SeriesID  uuid.UUID      `json:"seriesId"`
	Status    reading.Status `json:"status"`
	DeviceID  string         `json:"deviceId,omitempty"`
	UpdatedAt *time.Time     `json:"updatedAt,omitempty"`
	HLC       string         `json:"hlc,omitempty"`
}

// ReadingSeriesIssuesStatusResponse — число реально изменённых статусов выпусков.
type ReadingSeriesIssuesStatusResponse struct {
	Updated int `json:"updated"`
}

// handlePutReadingSeriesStatus записывает независимый статус чтения серии.
//
//	@Summary		Статус чтения серии (запись)
//	@Description	Задаёт явный статус комиксной серии (want/reading/done) или снимает его (none). Не меняет статусы отдельных выпусков и read_marks.
//	@Tags			reading
//	@Accept			json
//	@Produce		json
//	@Param			request	body		ReadingSeriesStatusRequest	true	"Статус серии"
//	@Success		200		{object}	reading.SeriesStatusRecord
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/reading/series-status [put]
func (s *Server) handlePutReadingSeriesStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request ReadingSeriesStatusRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	record, err := s.deps.ReadingState.PutSeriesStatus(r.Context(), user.ID, reading.SeriesStatusInput{
		SeriesID:  request.SeriesID,
		Status:    request.Status,
		DeviceID:  request.DeviceID,
		UpdatedAt: request.UpdatedAt,
		HLC:       request.HLC,
	})
	if err != nil {
		s.writeReadingError(w, err, "save series reading status")
		return
	}
	writeJSON(w, http.StatusOK, record)
}

// handleGetReadingSeriesStatus возвращает независимый статус чтения серии.
//
//	@Summary		Статус чтения серии
//	@Description	Возвращает явный статус комиксной серии текущего пользователя; если статус не задан — 404.
//	@Tags			reading
//	@Produce		json
//	@Param			seriesId	query		string	true	"UUID серии"
//	@Success		200			{object}	reading.SeriesStatusRecord
//	@Failure		400			{object}	ErrorResponse
//	@Failure		401			{object}	ErrorResponse
//	@Failure		404			{object}	ErrorResponse
//	@Router			/api/v1/reading/series-status [get]
func (s *Server) handleGetReadingSeriesStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	seriesID, err := uuid.Parse(r.URL.Query().Get("seriesId"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "seriesId must be a valid UUID"})
		return
	}
	record, err := s.deps.ReadingState.GetSeriesStatus(r.Context(), user.ID, seriesID)
	if errors.Is(err, reading.ErrStatusNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "series status not found"})
		return
	}
	if err != nil {
		s.writeReadingError(w, err, "get series reading status")
		return
	}
	writeJSON(w, http.StatusOK, record)
}

// handleBulkSetComicSeriesIssuesStatus массово ставит статус всем выпускам серии.
//
//	@Summary		Статус всех выпусков серии
//	@Description	Массово проставляет статус чтения всем выпускам комиксной серии одной транзакцией (none сбрасывает статусы выпусков). Обновляет read_marks и поисковые документы выпусков и серии. Не меняет явный статус самой серии.
//	@Tags			reading
//	@Accept			json
//	@Produce		json
//	@Param			request	body		ReadingSeriesIssuesStatusRequest	true	"Статус для выпусков серии"
//	@Success		200		{object}	ReadingSeriesIssuesStatusResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		503		{object}	ErrorResponse
//	@Router			/api/v1/reading/series/issues/status [post]
func (s *Server) handleBulkSetComicSeriesIssuesStatus(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "comics service unavailable"})
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	var request ReadingSeriesIssuesStatusRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if request.SeriesID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "seriesId is required"})
		return
	}
	status := reading.Status(strings.ToLower(strings.TrimSpace(string(request.Status))))
	switch status {
	case reading.StatusWant, reading.StatusReading, reading.StatusDone, reading.StatusNone:
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "status must be \"want\", \"reading\", \"done\" or \"none\""})
		return
	}

	issues, err := s.deps.Comics.ListSeriesIssues(r.Context(), request.SeriesID)
	if errors.Is(err, catalog.ErrSeriesNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "comic series not found"})
		return
	}
	if err != nil {
		s.writeCatalogError(w, err, "list comic series issues for bulk status")
		return
	}
	inputs := make([]reading.StatusInput, 0, len(issues))
	for _, issue := range issues {
		contentHash := ""
		if issue.File != nil {
			contentHash = issue.File.Hash
		}
		inputs = append(inputs, reading.StatusInput{
			PublicationID: issue.ID,
			Status:        status,
			ContentHash:   contentHash,
			DeviceID:      request.DeviceID,
			UpdatedAt:     request.UpdatedAt,
			HLC:           request.HLC,
		})
	}
	updated, err := s.deps.ReadingState.SetStatusesBulk(r.Context(), user.ID, inputs)
	if err != nil {
		s.writeReadingError(w, err, "bulk set comic series issues status")
		return
	}
	writeJSON(w, http.StatusOK, ReadingSeriesIssuesStatusResponse{Updated: updated})
}
