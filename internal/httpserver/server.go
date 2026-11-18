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
)

const maxRequestBodySize = 1 << 20 // 1 MiB

type HealthChecker interface {
	PingContext(ctx context.Context) error
}

type Importer interface {
	ImportLibrary(ctx context.Context, request catalog.ImportLibraryRequest) (catalog.ImportResult, error)
	ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
}

type Dependencies struct {
	Catalog   *catalog.Service
	Importer  Importer
	Readiness HealthChecker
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
	s.mux.HandleFunc("GET /readyz", s.handleReadiness)
	s.mux.HandleFunc("GET /api/v1/health", s.handleReadiness)

	if s.deps.Catalog != nil {
		s.mux.HandleFunc("GET /api/v1/libraries", s.handleListLibraries)
		s.mux.HandleFunc("POST /api/v1/libraries", s.handleCreateLibrary)
	}
	if s.deps.Importer != nil {
		s.mux.HandleFunc("POST /api/v1/libraries/import", s.handleImportLibrary)
		s.mux.HandleFunc("GET /api/v1/libraries/publications", s.handleListPublications)
	}
}

func (s *Server) handleLiveness(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	if s.deps.Readiness == nil {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	if err := s.deps.Readiness.PingContext(r.Context()); err != nil {
		s.logger.Warn("readiness check failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "error",
			"error":  "database unavailable",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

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
	writeJSON(w, http.StatusOK, map[string]any{"items": libraries})
}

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

func (s *Server) handleListPublications(w http.ResponseWriter, r *http.Request) {
	queryValues := r.URL.Query()

	libraryID := uuid.Nil
	if rawLibraryID := queryValues.Get("libraryId"); rawLibraryID != "" {
		parsedLibraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
			return
		}
		libraryID = parsedLibraryID
	}

	rawPage := queryValues.Get("page")
	cursor := queryValues.Get("cursor")
	if cursor != "" && rawPage != "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "page and cursor cannot be used together"})
		return
	}

	page, err := parsePositiveQueryInt(rawPage, 0)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "page must be a positive integer"})
		return
	}
	pageSize, err := parsePositiveQueryInt(queryValues.Get("pageSize"), catalog.DefaultPublicationLimit)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "pageSize must be a positive integer"})
		return
	}

	query := catalog.PublicationQuery{
		LibraryID: libraryID,
		Search:    queryValues.Get("query"),
		Format:    queryValues.Get("format"),
		Sort:      catalog.PublicationSort(queryValues.Get("sort")),
		Order:     catalog.SortOrder(queryValues.Get("order")),
		Page:      page,
		PageSize:  pageSize,
		Cursor:    cursor,
	}
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		var validationErr catalog.ValidationError
		if errors.As(err, &validationErr) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "invalid publication query"})
		return
	}

	pageResult, err := s.deps.Importer.ListPublications(r.Context(), query)
	if err != nil {
		s.writeCatalogError(w, err, "list publications")
		return
	}
	writeJSON(w, http.StatusOK, pageResult)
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

func (s *Server) writeCatalogError(w http.ResponseWriter, err error, operation string) {
	var validationErr catalog.ValidationError
	if errors.As(err, &validationErr) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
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
