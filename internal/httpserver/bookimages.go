package httpserver

import (
	"bytes"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/bookimages"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/content"
)

// handleBookResources без параметра name возвращает список внешних ресурсов
// книги (FLibrary images/covers), с name — байты ресурса.
//
//	@Summary		Внешние ресурсы книги
//	@Description	Возвращает список внешних ресурсов книги (id и номера записей) или, с параметром name, содержимое ресурса. Ресурсы резолвятся по конвенции FLibrary: images/<архив>.zip#<FILE>/<n> и covers/<архив>.zip#<FILE>.
//	@Tags			publications
//	@Produce		json
//	@Param			fileId	query	string	true	"UUID media-файла из publication.file.id"
//	@Param			name	query	string	false	"id ресурса (cover, 1, coverpg.jpg, …); без него возвращается список"
//	@Success		200	{object}	map[string][]bookimages.ImageRef	"Список ресурсов (без name)"
//	@Success		200	{file}	binary								"Содержимое ресурса (с name)"
//	@Failure		400	{object}	ErrorResponse
//	@Failure		404	{object}	ErrorResponse
//	@Failure		410	{object}	ErrorResponse
//	@Router			/api/v1/publications/resource [get]
func (s *Server) handleBookResources(w http.ResponseWriter, r *http.Request) {
	rawFileID := r.URL.Query().Get("fileId")
	if rawFileID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "fileId is required"})
		return
	}
	fileID, err := uuid.Parse(rawFileID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "fileId must be a valid UUID"})
		return
	}

	if name := r.URL.Query().Get("name"); name != "" {
		s.serveBookResource(w, r, fileID, name)
		return
	}

	refs, err := s.deps.BookImages.Index(r.Context(), fileID)
	if err != nil {
		s.writeBookResourceError(w, err, "list resources")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": refs})
}

// serveBookResource отдаёт байты одного внешнего ресурса книги через
// http.ServeContent (поддерживает Range и If-Modified-Since).
func (s *Server) serveBookResource(w http.ResponseWriter, r *http.Request, fileID uuid.UUID, name string) {
	s.logger.Debug("serve book resource", "file_id", fileID, "resource", name)
	resource, err := s.deps.BookImages.Resource(r.Context(), fileID, name)
	if err != nil {
		s.writeBookResourceError(w, err, "load resource")
		return
	}
	w.Header().Set("Content-Type", resource.ContentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(resource.Data))
}

// writeBookResourceError мапит ошибки внешних ресурсов на HTTP-статусы:
// media-файл не найден → 404, файл недоступен на диске → 410, ресурс не
// найден в архиве → 404, ошибки валидации → 400, остальное → 500.
func (s *Server) writeBookResourceError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, catalog.ErrMediaFileNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "media file not found"})
	case errors.Is(err, content.ErrFileUnavailable):
		writeJSON(w, http.StatusGone, map[string]string{"error": err.Error()})
	case errors.Is(err, bookimages.ErrNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "resource not found"})
	default:
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return
		}
		s.logger.Error(operation+" failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to " + operation})
	}
}
