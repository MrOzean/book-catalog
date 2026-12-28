package httpserver

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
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
	ListFolders(ctx context.Context, query catalog.ComicFolderQuery) (catalog.ComicFolderPage, error)
	ListFilterValues(ctx context.Context, query catalog.FilterValueQuery) (catalog.FilterValuePage, error)
	SearchIssues(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListSeriesByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.ComicSeries, error)
	ListSeriesIssues(ctx context.Context, seriesID uuid.UUID) ([]catalog.Publication, error)
}

// GetComicSeriesBatchRequest — тело пакетной загрузки серий комиксов.
type GetComicSeriesBatchRequest struct {
	IDs []uuid.UUID `json:"ids"`
}

// GetComicSeriesBatchResponse — найденные серии в порядке входного списка IDs.
type GetComicSeriesBatchResponse struct {
	Items []catalog.ComicSeries `json:"items"`
}

const maxComicSeriesBatch = 200

// handleGetComicSeriesBatch возвращает серии комиксов по списку ID в порядке
// входного среза (дубликаты схлопываются, ненайденные и удалённые пропускаются).
//
//	@Summary		Комиксные серии пакетом
//	@Description	Возвращает серии комиксов по списку UUID (до 200). Ответ восстановлен в порядок запроса, дубликаты и ненайденные/удалённые ID пропускаются.
//	@Tags			comics
//	@Accept			json
//	@Produce		json
//	@Param			request	body		GetComicSeriesBatchRequest	true	"Список UUID серий"
//	@Success		200		{object}	GetComicSeriesBatchResponse
//	@Failure		400		{object}	ErrorResponse
//	@Failure		401		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/comics/series/batch [post]
func (s *Server) handleGetComicSeriesBatch(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comics service is not configured"})
		return
	}
	var request GetComicSeriesBatchRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if len(request.IDs) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ids is required"})
		return
	}
	if len(request.IDs) > maxComicSeriesBatch {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "too many ids (max 200)"})
		return
	}
	series, err := s.deps.Comics.ListSeriesByIDs(r.Context(), request.IDs)
	if err != nil {
		s.logger.Error("batch load comic series failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load comic series"})
		return
	}
	if series == nil {
		series = []catalog.ComicSeries{}
	}
	writeJSON(w, http.StatusOK, GetComicSeriesBatchResponse{Items: series})
}

// handleSearchComicIssues возвращает страницу выпусков комиксов и манги.
//
//	@Summary		Поиск выпусков комиксов
//	@Description	Ищет выпуски по названию серии, метаданным ComicInfo и статусам чтения (аналог /search/publications?kind=comics).
//	@Tags			comics
//	@Produce		json
//	@Param			libraryId	query		[]string	false	"UUID комикс-библиотек"	collectionFormat(multi)
//	@Param			query		query		string		false	"Поисковый запрос"
//	@Param			medium		query		[]string	false	"Вид издания: comic или manga"	collectionFormat(multi)
//	@Param			publisher	query		[]string	false	"Издатель ComicInfo"	collectionFormat(multi)
//	@Param			imprint		query		[]string	false	"Импринт ComicInfo"	collectionFormat(multi)
//	@Param			ageRating	query		[]string	false	"Возрастной рейтинг ComicInfo"	collectionFormat(multi)
//	@Param			comicFormat	query		[]string	false	"Формат ComicInfo"	collectionFormat(multi)
//	@Param			storyArc	query		[]string	false	"Сюжетная арка ComicInfo"	collectionFormat(multi)
//	@Param			character	query		[]string	false	"Персонаж ComicInfo"	collectionFormat(multi)
//	@Param			team		query		[]string	false	"Команда ComicInfo"	collectionFormat(multi)
//	@Param			location	query		[]string	false	"Локация ComicInfo"	collectionFormat(multi)
//	@Param			writer		query		[]string	false	"Сценарист ComicInfo"	collectionFormat(multi)
//	@Param			artist		query		[]string	false	"Художник ComicInfo"	collectionFormat(multi)
//	@Param			inker		query		[]string	false	"Тушевщик ComicInfo"	collectionFormat(multi)
//	@Param			colorist	query		[]string	false	"Колорист ComicInfo"	collectionFormat(multi)
//	@Param			letterer	query		[]string	false	"Леттерер ComicInfo"	collectionFormat(multi)
//	@Param			editor		query		[]string	false	"Редактор ComicInfo"	collectionFormat(multi)
//	@Param			translator	query		[]string	false	"Переводчик ComicInfo"	collectionFormat(multi)
//	@Param			issueKind	query		[]string	false	"Вид выпуска"	collectionFormat(multi)
//	@Param			readingDirection	query	[]string	false	"Направление чтения (ltr/rtl)"	collectionFormat(multi)
//	@Param			specialOnly	query		bool	false	"Только специальные выпуски и one-shot"
//	@Param			yearMin		query		int			false	"Минимальный год выпуска"	minimum(0)
//	@Param			yearMax		query		int			false	"Максимальный год выпуска"	minimum(0)
//	@Param			hideRead	query		bool		false	"Скрыть прочитанные выпуски"
//	@Param			readingStatus	query	[]string	false	"Эффективный статус чтения (notstarted/want/reading/done)"	collectionFormat(multi)
//	@Param			sort		query		string		false	"Поле сортировки"	Enums(id,title,createdAt,relevance)
//	@Param			order		query		string		false	"Направление сортировки"	Enums(asc,desc)
//	@Param			page		query		int			false	"Номер страницы"	minimum(1)
//	@Param			cursor		query		string		false	"Курсор продолжения"
//	@Param			pageSize	query		int			false	"Размер страницы"	minimum(1)	maximum(200)
//	@Success		200			{object}	catalog.PublicationPage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		409			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/comics/issues [get]
func (s *Server) handleSearchComicIssues(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comics service is not configured"})
		return
	}
	query, ok := parsePublicationQuery(w, r)
	if !ok {
		return
	}
	hideRead, ok := parseReadingBool(w, r, "hideRead")
	if !ok {
		return
	}
	if hideRead || len(query.ReadingStatuses) > 0 {
		if user, hasUser := userFromContext(r.Context()); hasUser {
			query.HideRead = hideRead
			query.ReaderID = user.ID
		}
	}
	query.Kind = catalog.LibraryKindComics
	page, err := s.deps.Comics.SearchIssues(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "search comic issues")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleListComicFilters возвращает значения фасета серий комиксов.
//
//	@Summary		Фасеты серий комиксов
//	@Description	Возвращает значения фильтра серий (comicPublishers, comicWriters, comicCharacters и др.) с учётом библиотеки.
//	@Tags			comics
//	@Produce		json
//	@Param			field		query		string	true	"Поле фасета"	Enums(comicMediums,comicPublishers,comicImprints,comicAgeRatings,comicFormats,comicStoryArcs,comicCharacters,comicTeams,comicLocations,comicWriters,comicArtists,comicInkers,comicColorists,comicLetterers,comicEditors,comicTranslators,comicIssueKinds,comicReadingDirections)
//	@Param			query		query		string	false	"Строка поиска значения"	maxlength(500)
//	@Param			match		query		string	false	"Режим сопоставления"	Enums(contains,prefix)
//	@Param			libraryId	query		string	false	"UUID библиотеки"
//	@Param			limit		query		int		false	"Максимум значений"	minimum(1)	maximum(2000)
//	@Success		200			{object}	catalog.FilterValuePage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		409			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/comics/filters [get]
func (s *Server) handleListComicFilters(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comics service is not configured"})
		return
	}
	queryValues := r.URL.Query()
	query := catalog.FilterValueQuery{
		Field:  catalog.FilterValueField(queryValues.Get("field")),
		Search: queryValues.Get("query"),
		Match:  catalog.FilterValueMatch(queryValues.Get("match")),
	}
	if query.Field == "" {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "field is required"})
		return
	}
	if rawLibraryID := queryValues.Get("libraryId"); rawLibraryID != "" {
		libraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "libraryId must be a valid UUID"})
			return
		}
		query.LibraryID = libraryID
	}
	limit, err := parsePositiveQueryInt(queryValues.Get("limit"), 0)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "limit must be a positive integer"})
		return
	}
	query.Limit = limit
	if err := catalog.NormalizeFilterValueQuery(&query); err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: validationErr.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "invalid comic filter value query"})
		return
	}
	values, err := s.deps.Comics.ListFilterValues(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "list comic filter values")
		return
	}
	writeJSON(w, http.StatusOK, values)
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
//	@Description	Возвращает серии комиксов и манги с поиском, фильтрами ComicInfo по выпускам и личным статусам чтения (агрегация по выпускам серии).
//	@Tags			comics
//	@Produce		json
//	@Param			libraryId	query		[]string	false	"UUID комикс-библиотек"
//	@Param			search		query		string		false	"Поиск по названию серии, локализованному названию и метаданным выпусков"
//	@Param			publisher	query		[]string	false	"Издатель (по подстроке); параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			medium		query		[]string	false	"Вид издания: comic или manga"	collectionFormat(multi)
//	@Param			imprint		query		[]string	false	"Импринт ComicInfo"	collectionFormat(multi)
//	@Param			ageRating	query		[]string	false	"Возрастной рейтинг ComicInfo"	collectionFormat(multi)
//	@Param			comicFormat	query		[]string	false	"Формат ComicInfo"	collectionFormat(multi)
//	@Param			storyArc	query		[]string	false	"Сюжетная арка ComicInfo"	collectionFormat(multi)
//	@Param			character	query		[]string	false	"Персонаж ComicInfo"	collectionFormat(multi)
//	@Param			team		query		[]string	false	"Команда ComicInfo"	collectionFormat(multi)
//	@Param			location	query		[]string	false	"Локация ComicInfo"	collectionFormat(multi)
//	@Param			writer		query		[]string	false	"Сценарист ComicInfo"	collectionFormat(multi)
//	@Param			artist		query		[]string	false	"Художник ComicInfo"	collectionFormat(multi)
//	@Param			inker		query		[]string	false	"Тушевщик ComicInfo"	collectionFormat(multi)
//	@Param			colorist	query		[]string	false	"Колорист ComicInfo"	collectionFormat(multi)
//	@Param			letterer	query		[]string	false	"Леттерер ComicInfo"	collectionFormat(multi)
//	@Param			editor		query		[]string	false	"Редактор ComicInfo"	collectionFormat(multi)
//	@Param			translator	query		[]string	false	"Переводчик ComicInfo"	collectionFormat(multi)
//	@Param			issueKind	query		[]string	false	"Вид выпуска"	collectionFormat(multi)
//	@Param			readingDirection	query	[]string	false	"Направление чтения (ltr/rtl)"	collectionFormat(multi)
//	@Param			publisherExact	query		string		false	"Издатель (точное совпадение)"
//	@Param			emptyPublisher	query		bool		false	"Только серии без издателя"
//	@Param			yearMin		query		int			false	"Минимальный год начала серии"	minimum(0)
//	@Param			yearMax		query		int			false	"Максимальный год начала серии"	minimum(0)
//	@Param			hideRead	query		bool		false	"Скрыть серии, в которых прочитаны все доступные обычные выпуски"
//	@Param			readingStatus	query	[]string	false	"Статус чтения серии по выпускам (notstarted/want/reading/done)"	collectionFormat(multi)
//	@Param			seriesStatus	query	[]string	false	"Фильтр по явному статусу серии"	Enums(want,reading,done)	collectionFormat(multi)
//	@Param			sort		query		string		false	"Поле сортировки"	Enums(name,startingYear,updatedAt,relevance)
//	@Param			order		query		string		false	"Направление сортировки"	Enums(asc,desc)
//	@Param			page		query		int			false	"Номер страницы"	minimum(1)
//	@Param			pageSize	query		int			false	"Размер страницы"	minimum(1)	maximum(200)
//	@Success		200			{object}	catalog.ComicSeriesPage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		409			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/comics/series [get]
func (s *Server) handleListComicSeries(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comics service is not configured"})
		return
	}
	query, ok := parseComicSeriesQuery(w, r)
	if !ok {
		return
	}
	if publisherExact := r.URL.Query().Get("publisherExact"); publisherExact != "" {
		query.PublisherExact = publisherExact
	}
	emptyPublisher, ok := parseReadingBool(w, r, "emptyPublisher")
	if !ok {
		return
	}
	query.EmptyPublisher = emptyPublisher
	if rawStatuses, present := r.URL.Query()["seriesStatus"]; present {
		statuses := make([]string, 0, len(rawStatuses))
		seen := make(map[string]struct{}, len(rawStatuses))
		for _, raw := range rawStatuses {
			value := strings.ToLower(strings.TrimSpace(raw))
			if value == "" {
				continue
			}
			if value != "want" && value != "reading" && value != "done" {
				writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "seriesStatus must be want, reading or done"})
				return
			}
			if _, ok := seen[value]; !ok {
				seen[value] = struct{}{}
				statuses = append(statuses, value)
			}
		}
		if len(statuses) > 0 {
			if s.deps.ReadingState == nil {
				writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "reading service unavailable"})
				return
			}
			user, ok := userFromContext(r.Context())
			if !ok {
				writeJSON(w, http.StatusUnauthorized, ErrorResponse{Error: "authentication required"})
				return
			}
			ids, err := s.deps.ReadingState.ListSeriesStatusIDs(r.Context(), user.ID, statuses)
			if err != nil {
				s.writeReadingError(w, err, "list series status IDs")
				return
			}
			if ids == nil {
				ids = make([]uuid.UUID, 0)
			}
			// Не-nil пустой срез гарантирует пустой результат, а не отсутствие фильтра.
			query.IDs = ids
		}
	}
	page, err := s.deps.Comics.ListSeries(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "list comic series")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

// handleListComicFolders возвращает подпапки текущего уровня и серии в них.
//
//	@Summary		Навигация по папкам комиксов
//	@Description	Возвращает непосредственные подпапки parent и страницу серий текущего уровня (или всего поддерева при includeSubfolders=true). Без libraryId возвращает сводку по комикс-библиотекам.
//	@Tags			comics
//	@Produce		json
//	@Param			libraryId			query		string	false	"UUID комикс-библиотеки"
//	@Param			parent				query		string	false	"Относительный путь текущей папки (пусто — корень)"
//	@Param			includeSubfolders	query		bool	false	"Включать серии из вложенных папок"
//	@Param			search				query		string	false	"Поиск по названию серии, локализованному названию и метаданным выпусков"
//	@Param			publisher			query		[]string	false	"Издатель (по подстроке); параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			publisherExact		query		string	false	"Издатель (точное совпадение)"
//	@Param			emptyPublisher		query		bool	false	"Только серии без издателя"
//	@Param			medium				query		[]string	false	"Вид издания: comic или manga"	collectionFormat(multi)
//	@Param			imprint				query		[]string	false	"Импринт ComicInfo"	collectionFormat(multi)
//	@Param			ageRating			query		[]string	false	"Возрастной рейтинг ComicInfo"	collectionFormat(multi)
//	@Param			comicFormat			query		[]string	false	"Формат ComicInfo"	collectionFormat(multi)
//	@Param			storyArc			query		[]string	false	"Сюжетная арка ComicInfo"	collectionFormat(multi)
//	@Param			character			query		[]string	false	"Персонаж ComicInfo"	collectionFormat(multi)
//	@Param			team				query		[]string	false	"Команда ComicInfo"	collectionFormat(multi)
//	@Param			location			query		[]string	false	"Локация ComicInfo"	collectionFormat(multi)
//	@Param			writer				query		[]string	false	"Сценарист ComicInfo"	collectionFormat(multi)
//	@Param			artist				query		[]string	false	"Художник ComicInfo"	collectionFormat(multi)
//	@Param			inker				query		[]string	false	"Тушевщик ComicInfo"	collectionFormat(multi)
//	@Param			colorist			query		[]string	false	"Колорист ComicInfo"	collectionFormat(multi)
//	@Param			letterer			query		[]string	false	"Леттерер ComicInfo"	collectionFormat(multi)
//	@Param			editor				query		[]string	false	"Редактор ComicInfo"	collectionFormat(multi)
//	@Param			translator			query		[]string	false	"Переводчик ComicInfo"	collectionFormat(multi)
//	@Param			issueKind			query		[]string	false	"Вид выпуска"	collectionFormat(multi)
//	@Param			readingDirection	query		[]string	false	"Направление чтения (ltr/rtl)"	collectionFormat(multi)
//	@Param			yearMin				query		int			false	"Минимальный год начала серии"	minimum(0)
//	@Param			yearMax				query		int			false	"Максимальный год начала серии"	minimum(0)
//	@Param			hideRead			query		bool		false	"Скрыть серии, в которых прочитаны все доступные обычные выпуски"
//	@Param			readingStatus		query		[]string	false	"Статус чтения серии по выпускам (notstarted/want/reading/done)"	collectionFormat(multi)
//	@Param			sort				query		string		false	"Поле сортировки"	Enums(name,startingYear,updatedAt,relevance)
//	@Param			order				query		string		false	"Направление сортировки"	Enums(asc,desc)
//	@Param			page				query		int			false	"Номер страницы"	minimum(1)
//	@Param			pageSize			query		int			false	"Размер страницы"	minimum(1)	maximum(200)
//	@Success		200					{object}	catalog.ComicFolderPage
//	@Failure		400					{object}	ErrorResponse
//	@Failure		409					{object}	ErrorResponse
//	@Failure		500					{object}	ErrorResponse
//	@Router			/api/v1/comics/folders [get]
func (s *Server) handleListComicFolders(w http.ResponseWriter, r *http.Request) {
	if s.deps.Comics == nil {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "comics service is not configured"})
		return
	}
	seriesQuery, ok := parseComicSeriesQuery(w, r)
	if !ok {
		return
	}
	if publisherExact := r.URL.Query().Get("publisherExact"); publisherExact != "" {
		seriesQuery.PublisherExact = publisherExact
	}
	emptyPublisher, ok := parseReadingBool(w, r, "emptyPublisher")
	if !ok {
		return
	}
	seriesQuery.EmptyPublisher = emptyPublisher
	var libraryID uuid.UUID
	if raw := r.URL.Query().Get("libraryId"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "libraryId must be a valid UUID"})
			return
		}
		libraryID = id
	}
	includeSubfolders, ok := parseReadingBool(w, r, "includeSubfolders")
	if !ok {
		return
	}
	result, err := s.deps.Comics.ListFolders(r.Context(), catalog.ComicFolderQuery{
		LibraryID:         libraryID,
		Parent:            r.URL.Query().Get("parent"),
		IncludeSubfolders: includeSubfolders,
		Series:            seriesQuery,
	})
	if err != nil {
		s.writeCatalogError(w, err, "list comic folders")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func parseComicSeriesQuery(w http.ResponseWriter, r *http.Request) (catalog.ComicSeriesQuery, bool) {
	queryValues := r.URL.Query()
	query := catalog.ComicSeriesQuery{
		Search: queryValues.Get("search"),
		Comic: catalog.ComicIssueFilter{
			Mediums:           comicMediumsFromStrings(queryValues["medium"]),
			Publishers:        queryValues["publisher"],
			Imprints:          queryValues["imprint"],
			AgeRatings:        queryValues["ageRating"],
			Formats:           queryValues["comicFormat"],
			StoryArcs:         queryValues["storyArc"],
			Characters:        queryValues["character"],
			Teams:             queryValues["team"],
			Locations:         queryValues["location"],
			Writers:           queryValues["writer"],
			Artists:           queryValues["artist"],
			Inkers:            queryValues["inker"],
			Colorists:         queryValues["colorist"],
			Letterers:         queryValues["letterer"],
			Editors:           queryValues["editor"],
			Translators:       queryValues["translator"],
			IssueKinds:        comicIssueKindsFromStrings(queryValues["issueKind"]),
			ReadingDirections: comicReadingDirectionsFromStrings(queryValues["readingDirection"]),
		},
		ReadingStatuses: queryValues["readingStatus"],
		Sort:            queryValues.Get("sort"),
		Order:           catalog.SortOrder(queryValues.Get("order")),
	}
	for _, raw := range queryValues["libraryId"] {
		id, err := uuid.Parse(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "libraryId must be a valid UUID"})
			return catalog.ComicSeriesQuery{}, false
		}
		query.LibraryIDs = append(query.LibraryIDs, id)
	}
	var err error
	if query.Page, err = parsePositiveQueryInt(queryValues.Get("page"), 0); err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "page must be a positive integer"})
		return catalog.ComicSeriesQuery{}, false
	}
	if query.PageSize, err = parsePositiveQueryInt(queryValues.Get("pageSize"), 0); err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "pageSize must be a positive integer"})
		return catalog.ComicSeriesQuery{}, false
	}
	if query.YearMin, err = parseNonNegativeQueryInt(queryValues.Get("yearMin")); err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "yearMin must be a non-negative integer"})
		return catalog.ComicSeriesQuery{}, false
	}
	if query.YearMax, err = parseNonNegativeQueryInt(queryValues.Get("yearMax")); err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "yearMax must be a non-negative integer"})
		return catalog.ComicSeriesQuery{}, false
	}
	hideRead, ok := parseReadingBool(w, r, "hideRead")
	if !ok {
		return catalog.ComicSeriesQuery{}, false
	}
	if hideRead || len(query.ReadingStatuses) > 0 {
		if user, hasUser := userFromContext(r.Context()); hasUser {
			query.HideRead = hideRead
			query.ReaderID = user.ID
		}
	}
	if err := catalog.NormalizeComicSeriesQuery(&query); err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: validationErr.Error()})
			return catalog.ComicSeriesQuery{}, false
		}
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "invalid comic series query"})
		return catalog.ComicSeriesQuery{}, false
	}
	return query, true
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
