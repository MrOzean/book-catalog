package httpserver

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/content"
)

// ComicService — операции над комиксными сериями и манифестом читалки.
type ComicService interface {
	ListSeries(ctx context.Context, query catalog.ComicSeriesQuery) (catalog.ComicSeriesPage, error)
	GetSeries(ctx context.Context, seriesID, userID uuid.UUID) (catalog.ComicSeriesDetail, error)
	GetManifest(ctx context.Context, fileID, userID uuid.UUID) (catalog.ComicManifest, error)
	ListPublishers(ctx context.Context, libraryID uuid.UUID) ([]catalog.ComicPublisherFacet, error)
}

// ComicPublishersResponse — список издателей комиксов.
type ComicPublishersResponse struct {
	Items []catalog.ComicPublisherFacet `json:"items"`
}

// handleListComicPublishers возвращает издателей комиксов.
//
//	@Summary		Издатели комиксов
//	@Description	Возвращает список издателей с числом серий и доступных выпусков.
//	@Tags			comics
//	@Produce		json
//	@Param			libraryId	query		string	false	"UUID комикс-библиотеки"
//	@Success		200			{object}	ComicPublishersResponse
//	@Failure		400			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/comics/publishers [get]
func (s *Server) handleListComicPublishers(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comics service is not configured"})
		return
	}
	var libraryID uuid.UUID
	if raw := r.URL.Query().Get("libraryId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "libraryId must be a valid UUID"})
			return
		}
		libraryID = id
	}
	items, err := s.deps.Comics.ListPublishers(r.Context(), libraryID)
	if err != nil {
		s.writeCatalogError(w, err, "list comic publishers")
		return
	}
	if items == nil {
		items = []catalog.ComicPublisherFacet{}
	}
	writeJSON(w, http.StatusOK, ComicPublishersResponse{Items: items})
}

// ComicPageService — выдача одной страницы архива.
type ComicPageService interface {
	ReadComicPage(ctx context.Context, fileID uuid.UUID, pageIndex int) ([]byte, string, catalog.ComicPage, error)
}

// handleListComicSeries возвращает страницу серий комиксов.
//
//	@Summary		Список комиксных серий
//	@Description	Возвращает серии комиксов и манги с фильтрами по библиотекам, издателю и названию.
//	@Tags			comics
//	@Produce		json
//	@Param			libraryId	query		[]string	false	"UUID комикс-библиотек"
//	@Param			search		query		string		false	"Поиск по названию серии"
//	@Param			publisher	query		string		false	"Издатель"
//	@Param			page		query		int			false	"Номер страницы"	minimum(1)
//	@Param			pageSize	query		int			false	"Размер страницы"	minimum(1)	maximum(200)
//	@Success		200			{object}	catalog.ComicSeriesPage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/comics/series [get]
func (s *Server) handleListComicSeries(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comics service is not configured"})
		return
	}
	queryValues := r.URL.Query()
	query := catalog.ComicSeriesQuery{
		Search:    queryValues.Get("search"),
		Publisher: queryValues.Get("publisher"),
	}
	for _, raw := range queryValues["libraryId"] {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "libraryId must be a valid UUID"})
			return
		}
		query.LibraryIDs = append(query.LibraryIDs, id)
	}
	var err error
	if query.Page, err = parsePositiveQueryInt(queryValues.Get("page"), 0); err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "page must be a positive integer"})
		return
	}
	if query.PageSize, err = parsePositiveQueryInt(queryValues.Get("pageSize"), 0); err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "pageSize must be a positive integer"})
		return
	}
	page, err := s.deps.Comics.ListSeries(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "list comic series")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleGetComicSeries возвращает карточку серии с выпусками и прогрессом.
//
//	@Summary		Карточка комиксной серии
//	@Description	Возвращает серию, выпуски в порядке чтения, тома, недостающие номера и личный прогресс.
//	@Tags			comics
//	@Produce		json
//	@Param			seriesId	query		string	true	"UUID серии"
//	@Success		200			{object}	catalog.ComicSeriesDetail
//	@Failure		400			{object}	ErrorResponse
//	@Failure		404			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/comics/series/detail [get]
func (s *Server) handleGetComicSeries(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comics service is not configured"})
		return
	}
	seriesID, err := parseRequiredUUIDQuery(w, r, "seriesId")
	if err != nil {
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, ErrorResponse{Error: "authentication required"})
		return
	}
	detail, err := s.deps.Comics.GetSeries(r.Context(), seriesID, user.ID)
	if err != nil {
		if errors.Is(err, catalog.ErrSeriesNotFound) {
			writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comic series not found"})
			return
		}
		s.writeCatalogError(w, err, "get comic series")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleGetComicManifest возвращает манифест читалки комикса.
//
//	@Summary		Манифест читалки комикса
//	@Description	Возвращает упорядоченный список страниц архива без их байтов, направление чтения и соседние выпуски.
//	@Tags			comics
//	@Produce		json
//	@Param			fileId	query		string	true	"UUID media-файла архива"
//	@Success		200		{object}	catalog.ComicManifest
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		410		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/comics/manifest [get]
func (s *Server) handleGetComicManifest(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comics service is not configured"})
		return
	}
	fileID, err := parseRequiredUUIDQuery(w, r, "fileId")
	if err != nil {
		return
	}
	user, ok := userFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, ErrorResponse{Error: "authentication required"})
		return
	}
	manifest, err := s.deps.Comics.GetManifest(r.Context(), fileID, user.ID)
	if err != nil {
		s.writeComicFileError(w, err, "load comic manifest")
		return
	}
	writeJSON(w, http.StatusOK, manifest)
}

// handleGetComicPage отдаёт одну страницу комикс-архива как изображение.
//
//	@Summary		Страница комикса
//	@Description	Отдаёт изображение одной страницы архива по её порядковому индексу в естественном порядке чтения. Не загружает архив целиком.
//	@Tags			comics
//	@Produce		image/jpeg
//	@Param			fileId	query		string	true	"UUID media-файла архива"
//	@Param			page	query		int		true	"Индекс страницы (0-based)"	minimum(0)
//	@Success		200		{string}	string
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		410		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/comics/page [get]
func (s *Server) handleGetComicPage(w http.ResponseWriter, r *http.Request) {
	if s.deps.ComicPages == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comic pages service is not configured"})
		return
	}
	fileID, err := parseRequiredUUIDQuery(w, r, "fileId")
	if err != nil {
		return
	}
	rawPage := r.URL.Query().Get("page")
	pageIndex, err := strconv.Atoi(rawPage)
	if err != nil || pageIndex < 0 {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "page must be a non-negative integer"})
		return
	}
	data, contentType, _, err := s.deps.ComicPages.ReadComicPage(r.Context(), fileID, pageIndex)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return
		}
		s.writeComicFileError(w, err, "read comic page")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "page", time.Time{}, bytes.NewReader(data))
}

func (s *Server) writeComicFileError(w http.ResponseWriter, err error, operation string) {
	switch {
	case errors.Is(err, catalog.ErrMediaFileNotFound), errors.Is(err, catalog.ErrPublicationNotFound):
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "not found"})
	case errors.Is(err, content.ErrFileUnavailable):
		writeJSON(w, http.StatusGone, ErrorResponse{Error: err.Error()})
	case errors.Is(err, content.ErrComicPageNotFound):
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: err.Error()})
	case errors.Is(err, comics.ErrArchiveLimitExceeded):
		writeJSON(w, http.StatusUnprocessableEntity, ErrorResponse{Error: err.Error()})
	default:
		s.writeCatalogError(w, err, operation)
	}
}
