package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/search"
	"bookcatalog/internal/content"
	"bookcatalog/internal/maintenance"
)

const maxRequestBodySize = 1 << 20 // 1 MiB

type HealthResponse struct {
	Status string `json:"status"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}

type LibrariesResponse struct {
	Items []catalog.Library `json:"items"`
}

type HealthChecker interface {
	PingContext(ctx context.Context) error
}

type Importer interface {
	ImportLibrary(ctx context.Context, request catalog.ImportLibraryRequest) (catalog.ImportResult, error)
	ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListGenerations(ctx context.Context, query catalog.ImportGenerationQuery) (catalog.ImportGenerationPage, error)
	ListScanIssues(ctx context.Context, query catalog.ScanIssueQuery) (catalog.ScanIssuePage, error)
	ImportStatuses(ctx context.Context) []catalog.ImportStatus
	LibraryStats(ctx context.Context, libraryID uuid.UUID) (catalog.LibraryStats, error)
	CleanupImportGenerations(ctx context.Context, request catalog.ImportGenerationCleanupRequest) (int64, error)
	CleanupScanIssues(ctx context.Context, request catalog.ScanIssueCleanupRequest) (int64, error)
}

type PublicationSearcher interface {
	Search(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListFilterValues(ctx context.Context, query catalog.FilterValueQuery) (catalog.FilterValuePage, error)
	Reindex(ctx context.Context, request search.ReindexRequest) (search.ReindexResult, error)
}

// ContentService открывает физические файлы публикаций по файловому локатору.
type ContentService interface {
	OpenFile(ctx context.Context, fileID uuid.UUID, format string) (content.File, error)
}

// MaintenanceReporter возвращает состояние фонового обслуживания SQLite.
type MaintenanceReporter interface {
	Status() maintenance.Status
}

type Dependencies struct {
	Catalog         *catalog.Service
	Importer        Importer
	Search          PublicationSearcher
	Content         ContentService
	Maintenance     MaintenanceReporter
	Readiness       HealthChecker
	SwaggerUI       http.Handler
	OpenAPIDocument func() string
}

type Server struct {
	logger *slog.Logger
	deps   Dependencies
	mux    *http.ServeMux
}

func New(logger *slog.Logger, deps Dependencies) *Server {
	server := &Server{
		logger: logger,
		deps:   deps,
		mux:    http.NewServeMux(),
	}
	server.routes()
	return server
}

func (s *Server) Handler() http.Handler {
	return s.recoverPanics(s.logRequests(s.mux))
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleLiveness)
	if s.deps.SwaggerUI != nil {
		s.mux.Handle("GET /swagger/", s.deps.SwaggerUI)
	}
	if s.deps.OpenAPIDocument != nil {
		s.mux.HandleFunc("GET /api/v1/openapi.json", s.handleOpenAPIDocument)
	}
	s.mux.HandleFunc("GET /readyz", s.handleReadiness)
	s.mux.HandleFunc("GET /api/v1/health", s.handleAPIHealth)

	if s.deps.Catalog != nil {
		s.mux.HandleFunc("GET /api/v1/libraries", s.handleListLibraries)
		s.mux.HandleFunc("POST /api/v1/libraries", s.handleCreateLibrary)
		s.mux.HandleFunc("POST /api/v1/libraries/cleanup", s.handleCleanupLibrary)
		s.mux.HandleFunc("POST /api/v1/libraries/delete", s.handleDeleteLibrary)
	}
	if s.deps.Importer != nil {
		s.mux.HandleFunc("POST /api/v1/libraries/import", s.handleImportLibrary)
		s.mux.HandleFunc("GET /api/v1/libraries/import/status", s.handleImportStatuses)
		s.mux.HandleFunc("GET /api/v1/libraries/stats", s.handleLibraryStats)
		s.mux.HandleFunc("GET /api/v1/libraries/publications", s.handleListPublications)
		s.mux.HandleFunc("GET /api/v1/libraries/generations", s.handleListGenerations)
		s.mux.HandleFunc("POST /api/v1/libraries/generations/cleanup", s.handleCleanupImportGenerations)
		s.mux.HandleFunc("GET /api/v1/libraries/issues", s.handleListScanIssues)
		s.mux.HandleFunc("POST /api/v1/libraries/issues/cleanup", s.handleCleanupScanIssues)
	}
	if s.deps.Search != nil {
		s.mux.HandleFunc("GET /api/v1/search/publications", s.handleSearchPublications)
		s.mux.HandleFunc("GET /api/v1/search/filters", s.handleListSearchFilters)
		s.mux.HandleFunc("POST /api/v1/search/reindex", s.handleReindexSearch)
	}
	if s.deps.Content != nil {
		s.mux.HandleFunc("GET /api/v1/publications/file", s.handleDownloadPublicationFile)
	}
	if s.deps.Maintenance != nil {
		s.mux.HandleFunc("GET /api/v1/maintenance/status", s.handleMaintenanceStatus)
	}
}

// handleLiveness возвращает состояние процесса без проверки зависимостей.
//
//	@Summary		Liveness
//	@Description	Проверяет, что HTTP-процесс жив. Не проверяет SQLite и подходит для Docker healthcheck.
//	@Tags			system
//	@Produce		json
//	@Success		200	{object}	HealthResponse
//	@Router			/healthz [get]
func (s *Server) handleLiveness(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, HealthResponse{Status: "ok"})
}

// handleReadiness проверяет готовность API и доступность баз данных.
//
//	@Summary		Readiness
//	@Description	Проверяет catalog.sqlite и users.sqlite. Используется UI и оркестратором перед направлением трафика.
//	@Tags			system
//	@Produce		json
//	@Success		200	{object}	HealthResponse
//	@Failure		503	{object}	ErrorResponse
//	@Router			/readyz [get]
func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	if s.deps.Readiness == nil {
		writeJSON(w, http.StatusOK, HealthResponse{Status: "ok"})
		return
	}
	if err := s.deps.Readiness.PingContext(r.Context()); err != nil {
		s.logger.Warn("readiness check failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, ErrorResponse{Error: "database unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, HealthResponse{Status: "ok"})
}

// handleAPIHealth является API-вариантом readiness-проверки.
//
//	@Summary		Health API
//	@Description	Проверяет готовность API и доступность SQLite. Используется Angular UI.
//	@Tags			system
//	@Produce		json
//	@Success		200	{object}	HealthResponse
//	@Failure		503	{object}	ErrorResponse
//	@Router			/api/v1/health [get]
func (s *Server) handleAPIHealth(w http.ResponseWriter, r *http.Request) {
	s.handleReadiness(w, r)
}

// handleListLibraries возвращает все источники библиотек.
//
//	@Summary		Список библиотек
//	@Description	Возвращает источники книг и комиксов, включая тип источника, parser profile и активное поколение импорта.
//	@Tags			libraries
//	@Produce		json
//	@Success		200	{object}	LibrariesResponse
//	@Failure		500	{object}	ErrorResponse
//	@Router			/api/v1/libraries [get]
func (s *Server) handleListLibraries(w http.ResponseWriter, r *http.Request) {
	libraries, err := s.deps.Catalog.ListLibraries(r.Context())
	if err != nil {
		s.logger.Error("list libraries failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"error": "failed to list libraries",
		})
		return
	}
	if libraries == nil {
		libraries = []catalog.Library{}
	}
	writeJSON(w, http.StatusOK, LibrariesResponse{Items: libraries})
}

// handleCreateLibrary создаёт новый источник библиотеки.
//
//	@Summary		Создать библиотеку
//	@Description	Создаёт книжный INPX/folder-источник или комиксную folder-библиотеку с parser profile.
//	@Tags			libraries
//	@Accept			json
//	@Produce		json
//	@Param			request	body		catalog.CreateLibraryInput	true	"Параметры библиотеки"
//	@Success		201		{object}	catalog.Library
//	@Failure		400		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/libraries [post]
func (s *Server) handleCreateLibrary(w http.ResponseWriter, r *http.Request) {
	var input catalog.CreateLibraryInput
	if err := decodeJSON(w, r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	library, err := s.deps.Catalog.CreateLibrary(r.Context(), input)
	if err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return
		}

		s.logger.Error("create library failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"error": "failed to create library",
		})
		return
	}
	writeJSON(w, http.StatusCreated, library)
}

// handleOpenAPIDocument возвращает сгенерированную OpenAPI-схему.
//
//	@Summary		OpenAPI JSON
//	@Description	Возвращает OpenAPI 2.0 JSON, сгенерированный из аннотаций backend. Используется для генерации клиентов и внешних интеграций.
//	@Tags			system
//	@Produce		json
//	@Success		200	{string}	string
//	@Router			/api/v1/openapi.json [get]
func (s *Server) handleOpenAPIDocument(w http.ResponseWriter, r *http.Request) {
	document := s.deps.OpenAPIDocument()
	if document == "" {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "OpenAPI document is not available"})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = io.WriteString(w, document)
}

// handleCleanupLibrary удаляет старые данные импорта, сохраняя активный каталог.
//
//	@Summary		Очистить библиотеку
//	@Description	Удаляет неактивные import generations, неактивные и удалённые публикации, старые media files, scan issues и неиспользуемых авторов. Активный каталог и сама библиотека сохраняются.
//	@Tags			libraries
//	@Accept			json
//	@Produce		json
//	@Param			request	body		catalog.LibraryCleanupRequest	true	"UUID библиотеки"
//	@Success		200		{object}	catalog.CleanupResult
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/libraries/cleanup [post]
func (s *Server) handleCleanupLibrary(w http.ResponseWriter, r *http.Request) {
	var request catalog.LibraryCleanupRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	result, err := s.deps.Catalog.CleanupLibrary(r.Context(), request.LibraryID)
	if err != nil {
		s.writeCatalogError(w, err, "cleanup library")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleDeleteLibrary полностью удаляет библиотеку и её catalog-данные.
//
//	@Summary		Удалить библиотеку
//	@Description	Удаляет источник, публикации, media files, import generations и scan issues библиотеки. Для подтверждения confirm должен совпадать с именем библиотеки.
//	@Tags			libraries
//	@Accept			json
//	@Produce		json
//	@Param			request	body	catalog.DeleteLibraryRequest	true	"UUID библиотеки и подтверждение"
//	@Success		200		{object}	map[string]bool
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/libraries/delete [post]
func (s *Server) handleDeleteLibrary(w http.ResponseWriter, r *http.Request) {
	var request catalog.DeleteLibraryRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.Catalog.DeleteLibrary(r.Context(), request); err != nil {
		s.writeCatalogError(w, err, "delete library")
		return
	}
	if s.deps.Search != nil {
		if _, err := s.deps.Search.Reindex(r.Context(), search.ReindexRequest{LibraryID: request.LibraryID}); err != nil {
			s.writeCatalogError(w, err, "remove deleted library from search index")
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// handleImportLibrary запускает импорт выбранной библиотеки.
//
//	@Summary		Импортировать библиотеку
//	@Description	Создаёт новое import generation, сканирует источник и атомарно публикует его. Folder-импорт по умолчанию ищет FB2/EPUB рекурсивно.
//	@Tags			imports
//	@Accept			json
//	@Produce		json
//	@Param			request	body		catalog.ImportLibraryRequest	true	"UUID библиотеки и настройки импорта"
//	@Success		200		{object}	catalog.ImportResult
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/libraries/import [post]
func (s *Server) handleImportLibrary(w http.ResponseWriter, r *http.Request) {
	var request catalog.ImportLibraryRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if request.LibraryID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId is required"})
		return
	}

	result, err := s.deps.Importer.ImportLibrary(r.Context(), request)
	if err != nil {
		s.writeCatalogError(w, err, "import library")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleImportStatuses возвращает живое состояние импортов по библиотекам.
//
//	@Summary		Статус импорта
//	@Description	Возвращает последнее состояние импорта для каждой библиотеки. Пока импорт идёт, счётчики растут; после завершения зафиксированы итоговые значения. Опциональный фильтр по UUID библиотеки.
//	@Tags			imports
//	@Produce		json
//	@Param			libraryId	query		string	false	"UUID библиотеки; без параметра возвращаются все библиотеки"
//	@Success		200			{object}	catalog.ImportStatusPage
//	@Failure		400			{object}	ErrorResponse
//	@Router			/api/v1/libraries/import/status [get]
func (s *Server) handleImportStatuses(w http.ResponseWriter, r *http.Request) {
	statuses := s.deps.Importer.ImportStatuses(r.Context())
	if rawLibraryID := r.URL.Query().Get("libraryId"); rawLibraryID != "" {
		libraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
			return
		}
		filtered := make([]catalog.ImportStatus, 0, 1)
		for _, status := range statuses {
			if status.LibraryID == libraryID {
				filtered = append(filtered, status)
			}
		}
		statuses = filtered
	}
	writeJSON(w, http.StatusOK, catalog.ImportStatusPage{Items: statuses})
}

// handleLibraryStats возвращает агрегированную статистику библиотеки.
//
//	@Summary		Статистика библиотеки
//	@Description	Возвращает агрегаты по библиотеке: число публикаций, доступные/отсутствующие файлы, авторов, серий, issues, распределение по форматам, языкам и топ-100 жанров, последний импорт. Запросы тяжёлые, выполняются по требованию без кэша.
//	@Tags			libraries
//	@Produce		json
//	@Param			libraryId	query		string	true	"UUID библиотеки"
//	@Success		200			{object}	catalog.LibraryStats
//	@Failure		400			{object}	ErrorResponse
//	@Failure		404			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/libraries/stats [get]
func (s *Server) handleLibraryStats(w http.ResponseWriter, r *http.Request) {
	rawLibraryID := r.URL.Query().Get("libraryId")
	if rawLibraryID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId is required"})
		return
	}
	libraryID, err := uuid.Parse(rawLibraryID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
		return
	}
	stats, err := s.deps.Importer.LibraryStats(r.Context(), libraryID)
	if err != nil {
		s.writeCatalogError(w, err, "library stats")
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

// handleListPublications возвращает страницу публикаций каталога.
//
//	@Summary		Список публикаций
//	@Description	Возвращает публикации всех библиотек или одной библиотеки. Поддерживает нумерованные страницы через page/pageSize и бесконечный скролл через cursor.
//	@Tags			publications
//	@Produce		json
//	@Param			libraryId	query		string	false	"UUID библиотеки; без параметра возвращаются все библиотеки"
//	@Param			page		query		int		false	"Номер страницы, начиная с 1; нельзя сочетать с cursor"	minimum(1)
//	@Param			pageSize	query		int		false	"Размер страницы"	default(50)	minimum(1)	maximum(200)
//	@Param			cursor		query		string	false	"Cursor из nextCursor; режим бесконечного скролла"
//	@Param			query		query		string	false	"Поиск по названию и исходному пути"	maxlength(500)
//	@Param			format		query		string	false	"Фильтр формата"	Enums(fb2,epub)
//	@Param			availability	query	string	false	"Фильтр доступности файла"	Enums(available,missing)
//	@Param			language	query		string	false	"Фильтр языка, например ru или en"
//	@Param			author		query		string	false	"Фильтр автора"
//	@Param			series		query		string	false	"Фильтр серии"
//	@Param			genre		query		string	false	"Фильтр жанра"
//	@Param			keyword		query		string	false	"Фильтр ключевого слова"
//	@Param			isbn		query		string	false	"Фильтр ISBN"
//	@Param			year		query		int		false	"Фильтр года издания"	minimum(0)
//	@Param			rating		query		int		false	"Фильтр точной оценки"	minimum(0)	maximum(10)
//	@Param			ratingMin	query		int		false	"Минимальная оценка"	minimum(0)	maximum(10)
//	@Param			sort		query		string	false	"Поле сортировки"	Enums(id,title,createdAt)
//	@Param			order		query		string	false	"Направление сортировки"	Enums(asc,desc)
//	@Success		200			{object}	catalog.PublicationPage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		404			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/libraries/publications [get]
func (s *Server) handleListPublications(w http.ResponseWriter, r *http.Request) {
	query, ok := parsePublicationQuery(w, r)
	if !ok {
		return
	}
	pageResult, err := s.deps.Importer.ListPublications(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "list publications")
		return
	}
	writeJSON(w, http.StatusOK, pageResult)
}

// handleSearchPublications выполняет полнотекстовый поиск публикаций через Bleve.
//
//	@Summary		Поиск публикаций
//	@Description	Выполняет полнотекстовый поиск по названию, авторам, серии, жанрам и ключевым словам. Bleve возвращает ID, карточки загружаются из SQLite.
//	@Tags			search
//	@Produce		json
//	@Param			libraryId	query		string	false	"UUID библиотеки"
//	@Param			page		query		int		false	"Номер страницы"	minimum(1)
//	@Param			pageSize	query		int		false	"Размер страницы"	default(50)	minimum(1)	maximum(200)
//	@Param			query		query		string	false	"Поисковый запрос"	maxlength(500)
//	@Param			format		query		string	false	"Фильтр формата"	Enums(fb2,epub)
//	@Param			availability	query	string	false	"Фильтр доступности файла"	Enums(available,missing)
//	@Param			language	query		string	false	"Фильтр языка"	Enums(ru,en)
//	@Param			author		query		string	false	"Фильтр автора (по префиксу)"
//	@Param			series		query		string	false	"Фильтр серии (по префиксу)"
//	@Param			genre		query		string	false	"Фильтр жанра (по префиксу)"
//	@Param			keyword		query		string	false	"Фильтр ключевого слова (по префиксу)"
//	@Param			isbn		query		string	false	"Фильтр ISBN"
//	@Param			year		query		int		false	"Фильтр года издания"	minimum(0)
//	@Param			rating		query		int		false	"Фильтр точной оценки"	minimum(0)	maximum(10)
//	@Param			ratingMin	query		int		false	"Минимальная оценка"	minimum(0)	maximum(10)
//	@Param			sort		query		string	false	"Поле сортировки"	Enums(id,title,createdAt)
//	@Param			order		query		string	false	"Направление сортировки"	Enums(asc,desc)
//	@Param			hideDuplicates	query	bool	false	"Скрыть дубликаты: одна запись на группу «название + язык + авторы»;"
//	@Success		200			{object}	catalog.PublicationPage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		409			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/search/publications [get]
func (s *Server) handleSearchPublications(w http.ResponseWriter, r *http.Request) {
	query, ok := parsePublicationQuery(w, r)
	if !ok {
		return
	}
	if rawHideDuplicates := r.URL.Query().Get("hideDuplicates"); rawHideDuplicates != "" {
		hideDuplicates, err := strconv.ParseBool(rawHideDuplicates)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "hideDuplicates must be a boolean"})
			return
		}
		query.HideDuplicates = hideDuplicates
	}
	pageResult, err := s.deps.Search.Search(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "search publications")
		return
	}
	writeJSON(w, http.StatusOK, pageResult)
}

// handleDownloadPublicationFile отдаёт физический файл публикации
// (файл folder-источника или запись внутри архива INPX-источника).
// Обычные файлы отдаются через http.ServeContent с поддержкой Range;
// записи архивов читаются потоково без Range (случайный доступ к solid-7z
// требует подготовки кэша, см. архитектуру файлового слоя).
//
//	@Summary		Скачать файл публикации
//	@Description	Открывает файл по файловому локатору каталога. Для folder-источника поддерживается HTTP Range; для архивных записей — потоковая отдача всего файла.
//	@Tags			publications
//	@Produce		octet-stream
//	@Param			fileId	query	string	true	"UUID media-файла из publication.file.id"
//	@Param			format	query	string	false	"Ожидаемый формат; должен совпадать с форматом файла"
//	@Success		200	{file}	binary	"Содержимое файла"
//	@Failure		400	{object}	ErrorResponse
//	@Failure		404	{object}	ErrorResponse
//	@Failure		410	{object}	ErrorResponse
//	@Failure		500	{object}	ErrorResponse
//	@Router			/api/v1/publications/file [get]
func (s *Server) handleDownloadPublicationFile(w http.ResponseWriter, r *http.Request) {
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

	file, err := s.deps.Content.OpenFile(r.Context(), fileID, r.URL.Query().Get("format"))
	if err != nil {
		switch {
		case errors.Is(err, catalog.ErrMediaFileNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "media file not found"})
		case errors.Is(err, content.ErrFileUnavailable):
			writeJSON(w, http.StatusGone, map[string]string{"error": err.Error()})
		default:
			s.writeCatalogError(w, err, "open publication file")
		}
		return
	}
	defer file.Reader.Close()

	contentType := "application/octet-stream"
	switch file.Format {
	case "fb2":
		contentType = "application/xml"
	case "epub":
		contentType = "application/epub+zip"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", file.Name))

	if file.Seeker != nil {
		http.ServeContent(w, r, file.Name, file.ModTime, file.Seeker)
		return
	}
	if file.Size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(file.Size, 10))
	}
	if _, err := io.Copy(w, file.Reader); err != nil {
		s.logger.Error("stream publication file", "fileId", fileID, "error", err)
	}
}

// handleMaintenanceStatus возвращает состояние фонового обслуживания SQLite.
//
//	@Summary		Статус обслуживания
//	@Description	Возвращает состояние фонового maintenance-сервиса: включён ли, когда последний прогон чекпоинта WAL и optimize, сколько раз выполнялся, следующий запуск, последняя ошибка.
//	@Tags			system
//	@Produce		json
//	@Success		200	{object}	maintenance.Status
//	@Router			/api/v1/maintenance/status [get]
func (s *Server) handleMaintenanceStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.deps.Maintenance.Status())
}

// handleListSearchFilters возвращает значения фильтров для assisted search.
//
//	@Summary		Значения фильтров
//	@Description	Возвращает подсказки по авторам, сериям, жанрам, ключевым словам, языкам и форматам из агрегатов активного каталога.
//	@Tags			search
//	@Produce		json
//	@Param			field		query		string	true	"Тип значений"	Enums(authors,series,genres,keywords,languages,formats)
//	@Param			query		query		string	false	"Начало значения"	maxlength(500)
//	@Param			libraryId	query		string	false	"UUID библиотеки"
//	@Param			limit		query		int		false	"Максимум значений"	minimum(1)	maximum(100)
//	@Success		200			{object}	catalog.FilterValuePage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/search/filters [get]
func (s *Server) handleListSearchFilters(w http.ResponseWriter, r *http.Request) {
	queryValues := r.URL.Query()
	query := catalog.FilterValueQuery{
		Field:  catalog.FilterValueField(queryValues.Get("field")),
		Search: queryValues.Get("query"),
	}
	if query.Field == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "field is required"})
		return
	}
	if rawLibraryID := queryValues.Get("libraryId"); rawLibraryID != "" {
		libraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
			return
		}
		query.LibraryID = libraryID
	}
	limit, err := parsePositiveQueryInt(queryValues.Get("limit"), 0)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be a positive integer"})
		return
	}
	query.Limit = limit

	if err := catalog.NormalizeFilterValueQuery(&query); err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "invalid filter value query"})
		return
	}

	filterValues, err := s.deps.Search.ListFilterValues(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "list search filters")
		return
	}
	writeJSON(w, http.StatusOK, filterValues)
}

// handleReindexSearch перестраивает поисковый индекс.
//
//	@Summary		Перестроить поисковый индекс
//	@Description	Если libraryId не передан, индекс перестраивается для всех библиотек. Импорт также выполняет синхронизацию индекса автоматически.
//	@Tags			search
//	@Accept			json
//	@Produce		json
//	@Param			request	body		search.ReindexRequest	false	"UUID библиотеки; пустой объект означает полное пересоздание индекса со сбросом документов всех библиотек"
//	@Success		200		{object}	search.ReindexResult
//	@Failure		400		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/search/reindex [post]
func (s *Server) handleReindexSearch(w http.ResponseWriter, r *http.Request) {
	var request search.ReindexRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	result, err := s.deps.Search.Reindex(r.Context(), request)
	if err != nil {
		s.writeCatalogError(w, err, "reindex search")
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func parsePublicationQuery(w http.ResponseWriter, r *http.Request) (catalog.PublicationQuery, bool) {
	queryValues := r.URL.Query()

	libraryID := uuid.Nil
	if rawLibraryID := queryValues.Get("libraryId"); rawLibraryID != "" {
		parsedLibraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
			return catalog.PublicationQuery{}, false
		}
		libraryID = parsedLibraryID
	}

	rawPage := queryValues.Get("page")
	cursor := queryValues.Get("cursor")
	if cursor != "" && rawPage != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "page and cursor cannot be used together"})
		return catalog.PublicationQuery{}, false
	}

	page, err := parsePositiveQueryInt(rawPage, 0)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "page must be a positive integer"})
		return catalog.PublicationQuery{}, false
	}
	pageSize, err := parsePositiveQueryInt(queryValues.Get("pageSize"), catalog.DefaultPublicationLimit)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pageSize must be a positive integer"})
		return catalog.PublicationQuery{}, false
	}
	year, err := parseNonNegativeQueryInt(queryValues.Get("year"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "year must be a non-negative integer"})
		return catalog.PublicationQuery{}, false
	}
	rating, err := parseNonNegativeQueryInt(queryValues.Get("rating"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rating must be a non-negative integer"})
		return catalog.PublicationQuery{}, false
	}
	ratingMin, err := parseNonNegativeQueryInt(queryValues.Get("ratingMin"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ratingMin must be a non-negative integer"})
		return catalog.PublicationQuery{}, false
	}

	query := catalog.PublicationQuery{
		LibraryID:    libraryID,
		Search:       queryValues.Get("query"),
		Format:       queryValues.Get("format"),
		Language:     queryValues.Get("language"),
		Author:       queryValues.Get("author"),
		Series:       queryValues.Get("series"),
		Genre:        queryValues.Get("genre"),
		Keyword:      queryValues.Get("keyword"),
		ISBN:         queryValues.Get("isbn"),
		Availability: queryValues.Get("availability"),
		Year:         year,
		Rating:       rating,
		RatingMin:    ratingMin,
		Sort:         catalog.PublicationSort(queryValues.Get("sort")),
		Order:        catalog.SortOrder(queryValues.Get("order")),
		Page:         page,
		PageSize:     pageSize,
		Cursor:       cursor,
	}
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return catalog.PublicationQuery{}, false
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "invalid publication query"})
		return catalog.PublicationQuery{}, false
	}
	return query, true
}

// handleListGenerations возвращает историю импортов каталога.
//
//	@Summary		История импортов
//	@Description	Возвращает import generations одной библиотеки или всех библиотек, начиная с последних.
//	@Tags			imports
//	@Produce		json
//	@Param			libraryId	query	string	false	"UUID библиотеки"
//	@Param			page		query	int		false	"Номер страницы"	minimum(1)
//	@Param			pageSize	query	int		false	"Размер страницы"	minimum(1)	maximum(200)
//	@Success		200			{object}	catalog.ImportGenerationPage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		404			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/libraries/generations [get]
func (s *Server) handleListGenerations(w http.ResponseWriter, r *http.Request) {
	queryValues := r.URL.Query()

	query := catalog.ImportGenerationQuery{}
	if rawLibraryID := queryValues.Get("libraryId"); rawLibraryID != "" {
		libraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
			return
		}
		query.LibraryID = libraryID
	}
	page, err := parsePositiveQueryInt(queryValues.Get("page"), 0)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "page must be a positive integer"})
		return
	}
	pageSize, err := parsePositiveQueryInt(queryValues.Get("pageSize"), catalog.DefaultPublicationLimit)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pageSize must be a positive integer"})
		return
	}
	query.Page = page
	query.PageSize = pageSize

	if err := catalog.NormalizeImportGenerationQuery(&query); err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "invalid import generation query"})
		return
	}

	generationPage, err := s.deps.Importer.ListGenerations(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "list import generations")
		return
	}
	writeJSON(w, http.StatusOK, generationPage)
}

// handleCleanupImportGenerations удаляет старые неиспользуемые import generations.
//
//	@Summary		Очистить generations
//	@Description	Удаляет неактивные import generations, которые больше не связаны с публикациями, media files и scan issues. Активное поколение не удаляется.
//	@Tags			imports
//	@Accept			json
//	@Produce		json
//	@Param			request	body	catalog.ImportGenerationCleanupRequest	true	"UUID библиотеки"
//	@Success		200		{object}	map[string]int64
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/libraries/generations/cleanup [post]
func (s *Server) handleCleanupImportGenerations(w http.ResponseWriter, r *http.Request) {
	var request catalog.ImportGenerationCleanupRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if request.LibraryID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId is required"})
		return
	}
	removed, err := s.deps.Importer.CleanupImportGenerations(r.Context(), request)
	if err != nil {
		s.writeCatalogError(w, err, "cleanup import generations")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"removed": removed})
}

// handleCleanupScanIssues удаляет scan issues по выбранному фильтру.
//
//	@Summary		Очистить ошибки импорта
//	@Description	Удаляет scan issues по libraryId или generationId. Хотя бы один фильтр обязателен.
//	@Tags			imports
//	@Accept			json
//	@Produce		json
//	@Param			request	body	catalog.ScanIssueCleanupRequest	true	"Фильтр ошибок импорта"
//	@Success		200		{object}	map[string]int64
//	@Failure		400		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/libraries/issues/cleanup [post]
func (s *Server) handleCleanupScanIssues(w http.ResponseWriter, r *http.Request) {
	var request catalog.ScanIssueCleanupRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := request.Validate(); err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid scan issue cleanup request"})
		return
	}
	removed, err := s.deps.Importer.CleanupScanIssues(r.Context(), request)
	if err != nil {
		s.writeCatalogError(w, err, "cleanup scan issues")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"removed": removed})
}

// handleListScanIssues возвращает ошибки сканирования и разбора метаданных.
//
//	@Summary		Ошибки импорта
//	@Description	Возвращает scan issues для одной библиотеки, import generation или всего каталога.
//	@Tags			imports
//	@Produce		json
//	@Param			libraryId		query	string	false	"UUID библиотеки"
//	@Param			generationId	query	string	false	"UUID import generation"
//	@Param			page			query	int		false	"Номер страницы"	minimum(1)
//	@Param			pageSize		query	int		false	"Размер страницы"	minimum(1)	maximum(200)
//	@Success		200				{object}	catalog.ScanIssuePage
//	@Failure		400				{object}	ErrorResponse
//	@Failure		500				{object}	ErrorResponse
//	@Router			/api/v1/libraries/issues [get]
func (s *Server) handleListScanIssues(w http.ResponseWriter, r *http.Request) {
	queryValues := r.URL.Query()

	query := catalog.ScanIssueQuery{}
	if rawLibraryID := queryValues.Get("libraryId"); rawLibraryID != "" {
		libraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
			return
		}
		query.LibraryID = libraryID
	}
	if rawGenerationID := queryValues.Get("generationId"); rawGenerationID != "" {
		generationID, err := uuid.Parse(rawGenerationID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "generationId must be a valid UUID"})
			return
		}
		query.GenerationID = generationID
	}

	page, err := parsePositiveQueryInt(queryValues.Get("page"), 0)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "page must be a positive integer"})
		return
	}
	pageSize, err := parsePositiveQueryInt(queryValues.Get("pageSize"), catalog.DefaultPublicationLimit)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pageSize must be a positive integer"})
		return
	}
	query.Page = page
	query.PageSize = pageSize

	if err := catalog.NormalizeScanIssueQuery(&query); err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "invalid scan issue query"})
		return
	}

	issuePage, err := s.deps.Importer.ListScanIssues(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "list scan issues")
		return
	}
	writeJSON(w, http.StatusOK, issuePage)
}

func parsePositiveQueryInt(value string, fallback int) (int, error) {
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 1 {
		return 0, fmt.Errorf("invalid positive integer %q", value)
	}
	return parsed, nil
}

func parseNonNegativeQueryInt(value string) (int, error) {
	if value == "" {
		return 0, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < 0 {
		return 0, fmt.Errorf("invalid non-negative integer %q", value)
	}
	return parsed, nil
}

func (s *Server) writeCatalogError(w http.ResponseWriter, err error, operation string) {
	var validationErr catalog.ValidationError
	if errors.As(err, &validationErr) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
		return
	}
	if errors.Is(err, search.ErrIndexSchemaMismatch) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if errors.Is(err, catalog.ErrLibraryNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "library not found"})
		return
	}

	s.logger.Error(operation+" failed", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{
		"error": "failed to " + operation,
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodySize)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		startedAt := time.Now()
		next.ServeHTTP(w, r)
		s.logger.Debug("HTTP request",
			"method", r.Method,
			"path", r.URL.Path,
			"duration", time.Since(startedAt),
		)
	})
}

func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("panic while handling HTTP request",
					"method", r.Method,
					"path", r.URL.Path,
					"panic", recovered,
					"stack", string(debug.Stack()),
				)
				writeJSON(w, http.StatusInternalServerError, map[string]string{
					"error": "internal server error",
				})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
