package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/bookimages"
	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/search"
	"bookcatalog/internal/content"
	"bookcatalog/internal/convert"
	"bookcatalog/internal/covers"
	"bookcatalog/internal/enrich"
	"bookcatalog/internal/genres"
	"bookcatalog/internal/jobs"
	"bookcatalog/internal/kosync"
	"bookcatalog/internal/maintenance"
	"bookcatalog/internal/oidc"
	"bookcatalog/internal/opds"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/syncer"
	"bookcatalog/internal/users"
)

// maxRequestBodySize ограничивает тело JSON-запроса (1 MiB), чтобы
// декодирование body не потребляло неограниченную память.
const maxRequestBodySize = 1 << 20 // 1 MiB

// readinessPingTimeout ограничивает проверку баз в readiness-пробе: проба
// обязана отвечать быстро даже на перегруженном диске, иначе оркестратор
// будет ждать её дольше собственного таймаута.
const readinessPingTimeout = 2 * time.Second

// HealthResponse — ответ liveness/readiness-проб: статус процесса.
type HealthResponse struct {
	Status string `json:"status"`
}

// ErrorResponse — стандартное тело ошибки API.
type ErrorResponse struct {
	Error string `json:"error"`
}

// LibrariesResponse — список источников библиотек.
type LibrariesResponse struct {
	Items []catalog.Library `json:"items"`
}

// HealthChecker проверяет доступность зависимости (SQLite) для readiness.
type HealthChecker interface {
	PingContext(ctx context.Context) error
}

// Importer абстрагирует каталог для фоновых операций импорта и выборок.
type Importer interface {
	ImportLibrary(ctx context.Context, request catalog.ImportLibraryRequest) (catalog.ImportResult, error)
	GetPublication(ctx context.Context, id uuid.UUID) (catalog.Publication, error)
	// NextInSeries — следующий том серии для фоновой предзагрузки читалкой.
	NextInSeries(ctx context.Context, id uuid.UUID) (catalog.Publication, error)
	ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error)
	GetMediaFile(ctx context.Context, fileID uuid.UUID) (catalog.MediaFile, error)
	RefreshAvailability(ctx context.Context, libraryID uuid.UUID) (catalog.AvailabilityRefreshResult, error)
	ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListGenerations(ctx context.Context, query catalog.ImportGenerationQuery) (catalog.ImportGenerationPage, error)
	ListScanIssues(ctx context.Context, query catalog.ScanIssueQuery) (catalog.ScanIssuePage, error)
	ImportStatuses(ctx context.Context) []catalog.ImportStatus
	LibraryStats(ctx context.Context, libraryID uuid.UUID) (catalog.LibraryStats, error)
	CleanupImportGenerations(ctx context.Context, request catalog.ImportGenerationCleanupRequest) (int64, error)
	CleanupScanIssues(ctx context.Context, request catalog.ScanIssueCleanupRequest) (int64, error)
}

// Enricher обогащает файлы библиотеки одним проходом: контентные хэши +
// аннотации (задача library.enrich, заменившая пару library.hash_files и
// library.annotations). progress — колбэк прогресса (может быть nil).
type Enricher interface {
	EnrichLibrary(ctx context.Context, libraryID uuid.UUID, progress enrich.ProgressFunc) (enrich.Result, error)
}

// PublicationSearcher выполняет полнотекстовый поиск и выдачу фильтров.
type PublicationSearcher interface {
	Search(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListFilterValues(ctx context.Context, query catalog.FilterValueQuery) (catalog.FilterValuePage, error)
	Reindex(ctx context.Context, request search.ReindexRequest) (search.ReindexResult, error)
}

// ContentService открывает физические файлы публикаций по файловому локатору.
type ContentService interface {
	OpenFile(ctx context.Context, fileID uuid.UUID, format string) (content.File, error)
}

// OriginService возвращает диагностический снимок происхождения media-файла.
type OriginService interface {
	Origin(ctx context.Context, fileID uuid.UUID) (content.OriginInfo, error)
}

// CoverService отдаёт обложку публикации (встроенную в книгу или внешнюю).
type CoverService interface {
	Cover(ctx context.Context, fileID uuid.UUID) (content.Cover, error)
}

// BookImageService резолвит внешние ресурсы книг по конвенции FLibrary
// (images/<архив>.zip, covers/<архив>.zip и манифест packed EPUB).
type BookImageService interface {
	Index(ctx context.Context, fileID uuid.UUID) ([]bookimages.ImageRef, error)
	Resource(ctx context.Context, fileID uuid.UUID, name string) (content.Cover, error)
}

// MaintenanceReporter возвращает состояние фонового обслуживания SQLite.
type MaintenanceReporter interface {
	Status() maintenance.Status
}

// Dependencies — обязательные и опциональные зависимости HTTP-сервера.
// nil-зависимость означает, что соответствующая группа маршрутов
// не регистрируется (см. Server.routes).
type Dependencies struct {
	Catalog    *catalog.Service
	Importer   Importer
	Search     PublicationSearcher
	Content    ContentService
	Origin     OriginService
	Covers     CoverService
	BookImages BookImageService
	// Comics — навигация по комиксным сериям и манифест читалки (M5).
	Comics ComicService
	// ComicPages — выдача отдельных страниц комикс-архивов (M5).
	ComicPages  ComicPageService
	Maintenance MaintenanceReporter
	// ReadingState — личные данные чтения (прогресс, статусы, история);
	// nil — маршруты /api/v1/reading/* не регистрируются.
	ReadingState *reading.Service
	// Sync — cursor-based синхронизация личных данных (M3);
	// nil — маршруты /api/v1/sync/* не регистрируются.
	Sync *syncer.Service
	// Enricher — задача library.enrich (хэши + аннотации); nil — endpoint
	// /api/v1/libraries/enrich не регистрируется и после импорта задача
	// не ставится.
	Enricher Enricher
	// Genres — серверный справочник жанров (genres.sqlite); nil — маршруты
	// /api/v1/genres* не регистрируются.
	Genres *genres.Service
	// OPDS — сервис построения OPDS 1.2/2.0 лент. nil или OPDSEnabled=false
	// отдаёт 404 на всё поддерево /opds*.
	OPDS               *opds.Service
	OPDSEnabled        bool
	OPDSPasswordPolicy users.OPDSPasswordPolicy
	// KOSync — мост протокола KOSync v1 (KOReader) с общим прогрессом чтения.
	// nil или KOSyncEnabled=false отдаёт 404 на всё поддерево /kosync*.
	KOSync               *kosync.Bridge
	KOSyncEnabled        bool
	KOSyncPasswordPolicy users.OPDSPasswordPolicy
	// PublicURL — внешний базовый URL для абсолютных ссылок OPDS.
	PublicURL       string
	Jobs            *jobs.Manager
	Readiness       HealthChecker
	SwaggerUI       http.Handler
	OpenAPIDocument func() string
	UI              http.Handler

	// Users включает аутентификацию. AuthMode: "auto" (open mode, пока нет
	// пользователей), "open" или "required". OIDC — опциональный внешний
	// вход; UIBaseURL — куда перенаправлять после OIDC callback.
	Users     *users.Service
	OIDC      *oidc.Client
	AuthMode  string
	UIBaseURL string

	// APITimeout ограничивает время обработки JSON API-запросов: при занятой
	// базе или медленном диске клиент получает 503 вместо бесконечного
	// ожидания. Потоковые endpoint'ы (файл, обложка, ресурс книги) не
	// ограничиваются — они живут по своим лимитам. 0 отключает ограничение.
	APITimeout time.Duration

	// SlowRequestThreshold — порог Warn-логирования медленных запросов:
	// по нему в журнале видно, какие именно операции тормозят (и как долго),
	// ещё до того как сработает APITimeout. 0 отключает.
	SlowRequestThreshold time.Duration
}

// Server — HTTP-сервер каталога: маршруты, middleware и хендлеры.
type Server struct {
	logger       *slog.Logger
	deps         Dependencies
	mux          *http.ServeMux
	loginLimiter *loginRate
}

// New создаёт Server, регистрирует маршруты и возвращает готовый экземпляр.
func New(logger *slog.Logger, deps Dependencies) *Server {
	server := &Server{
		logger:       logger,
		deps:         deps,
		mux:          http.NewServeMux(),
		loginLimiter: newLoginRate(),
	}
	server.routes()
	return server
}

// Handler возвращает корневой http.Handler со всеми middleware
// (recoverPanics → logRequests → apiTimeout → mux).
func (s *Server) Handler() http.Handler {
	return s.recoverPanics(s.logRequests(s.apiTimeout(normalizeKOSyncPath(s.mux))))
}

// streamingPaths — endpoint'ы с длительной потоковой отдачей или тяжёлым
// извлечением: они легитимно длятся долго, поэтому исключены и из
// API-таймаута, и из логирования медленных запросов (у обложек и ресурсов
// есть собственный extract-таймаут, скачивание файла ограничивает клиент).
var streamingPaths = map[string]bool{
	"/api/v1/publications/file":     true,
	"/api/v1/publications/cover":    true,
	"/api/v1/publications/resource": true,
	"/api/v1/comics/page":           true,
	"/api/v1/comics/manifest":       true,
	"/api/v1/sync/events":           true,
}

// timeoutExemptPaths — endpoint'ы вне API-таймаута: потоковые плюс тяжёлые
// аналитические выборки, которым медлительность свойственна по устройству
// (статистика библиотеки — пачка агрегатов, список публикаций — OFFSET-
// пагинация по большому каталогу). От логирования медленных запросов они
// НЕ освобождены: их длительность как раз важно видеть в журнале.
var timeoutExemptPaths = map[string]bool{
	"/api/v1/publications/file":      true,
	"/api/v1/publications/cover":     true,
	"/api/v1/publications/resource":  true,
	"/api/v1/comics/page":            true,
	"/api/v1/comics/manifest":        true,
	"/api/v1/libraries/stats":        true,
	"/api/v1/libraries/publications": true,
	"/api/v1/sync/events":            true,
}

// apiTimeout ограничивает время обработки JSON API-запросов. Хендлеры и
// их зависимости работают с контекстом запроса (database/sql, Bleve),
// поэтому дедлайн прерывает ожидание соединения из пула и сами запросы;
// ошибка context.DeadlineExceeded мапится в 503 (writeCatalogError).
func (s *Server) apiTimeout(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.deps.APITimeout <= 0 ||
			!strings.HasPrefix(r.URL.Path, "/api/") ||
			timeoutExemptPaths[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.deps.APITimeout)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// routes регистрирует маршруты API; группа включается только при наличии
// соответствующей зависимости в Dependencies.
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

	// Открытые endpoint'ы аутентификации: доступны без сессии даже в
	// закрытом режиме. Остальной /api/v1 проходит через requireAuth.
	s.mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	s.mux.HandleFunc("GET /api/v1/auth/methods", s.handleAuthMethods)
	if s.deps.OIDC != nil && s.deps.OIDC.Enabled() {
		s.mux.HandleFunc("GET /api/v1/auth/oidc/login", s.handleOIDCLogin)
		s.mux.HandleFunc("GET /api/v1/auth/oidc/callback", s.handleOIDCCallback)
		if s.deps.Users != nil {
			s.mux.HandleFunc("GET /api/v1/auth/oidc/link", s.requireAuth(s.handleOIDCLink))
		}
	}
	if s.deps.Users != nil {
		s.mux.HandleFunc("POST /api/v1/auth/logout", s.requireAuth(s.handleLogout))
		s.mux.HandleFunc("GET /api/v1/auth/me", s.requireAuth(s.handleMe))

		s.mux.HandleFunc("PATCH /api/v1/profile", s.requireAuth(s.handleUpdateProfile))
		s.mux.HandleFunc("POST /api/v1/profile/password", s.requireAuth(s.handleChangeOwnPassword))
		s.mux.HandleFunc("POST /api/v1/profile/oidc/unlink", s.requireAuth(s.handleUnlinkOwnOIDC))
		s.mux.HandleFunc("GET /api/v1/settings", s.requireAuth(s.handleGetSettings))
		s.mux.HandleFunc("PUT /api/v1/settings", s.requireAuth(s.handlePutSettings))
		s.mux.HandleFunc("GET /api/v1/profile/opds-credentials", s.requireAuth(s.handleListOPDSCredentials))
		s.mux.HandleFunc("POST /api/v1/profile/opds-credentials", s.requireAuth(s.handleCreateOPDSCredential))
		s.mux.HandleFunc("POST /api/v1/profile/opds-credentials/delete", s.requireAuth(s.handleDeleteOPDSCredential))
		s.mux.HandleFunc("GET /api/v1/profile/kosync-credentials", s.requireAuth(s.handleListKOSyncCredentials))
		s.mux.HandleFunc("POST /api/v1/profile/kosync-credentials", s.requireAuth(s.handleCreateKOSyncCredential))
		s.mux.HandleFunc("POST /api/v1/profile/kosync-credentials/delete", s.requireAuth(s.handleDeleteKOSyncCredential))
		s.mux.HandleFunc("GET /api/v1/users", s.requireAdmin(s.handleListUsers))
		s.mux.HandleFunc("POST /api/v1/users", s.requireAdmin(s.handleCreateUser))
		s.mux.HandleFunc("POST /api/v1/users/password", s.requireAdmin(s.handleSetUserPassword))
		s.mux.HandleFunc("POST /api/v1/users/role", s.requireAdmin(s.handleSetUserRole))
		s.mux.HandleFunc("POST /api/v1/users/delete", s.requireAdmin(s.handleDeleteUser))
		s.mux.HandleFunc("POST /api/v1/users/oidc/relink", s.requireAdmin(s.handleRelinkOIDC))
		s.mux.HandleFunc("POST /api/v1/users/oidc/unlink", s.requireAdmin(s.handleAdminUnlinkOIDC))
	}

	if s.deps.Genres != nil {
		s.mux.HandleFunc("GET /api/v1/genres", s.requireAuth(s.handleGetGenres))
		s.mux.HandleFunc("GET /api/v1/genres/manage", s.requireAdmin(s.handleGetAdminGenres))
		s.mux.HandleFunc("POST /api/v1/genres", s.requireAdmin(s.handleCreateGenre))
		s.mux.HandleFunc("PATCH /api/v1/genres", s.requireAdmin(s.handleUpdateGenre))
		s.mux.HandleFunc("POST /api/v1/genres/delete", s.requireAdmin(s.handleDeleteGenre))
		s.mux.HandleFunc("POST /api/v1/genres/groups", s.requireAdmin(s.handleCreateGenreGroup))
		s.mux.HandleFunc("PATCH /api/v1/genres/groups", s.requireAdmin(s.handleUpdateGenreGroup))
		s.mux.HandleFunc("POST /api/v1/genres/groups/delete", s.requireAdmin(s.handleDeleteGenreGroup))
		s.mux.HandleFunc("GET /api/v1/genres/aliases", s.requireAdmin(s.handleListGenreAliases))
		s.mux.HandleFunc("POST /api/v1/genres/aliases", s.requireAdmin(s.handleCreateGenreAlias))
		s.mux.HandleFunc("PATCH /api/v1/genres/aliases", s.requireAdmin(s.handleUpdateGenreAlias))
		s.mux.HandleFunc("POST /api/v1/genres/aliases/delete", s.requireAdmin(s.handleDeleteGenreAlias))
		s.mux.HandleFunc("GET /api/v1/genres/raw", s.requireAdmin(s.handleListRawGenres))
		s.mux.HandleFunc("POST /api/v1/genres/raw/assign", s.requireAdmin(s.handleAssignRawGenre))
		s.mux.HandleFunc("POST /api/v1/genres/remap", s.requireAdmin(s.handleRemapGenres))
	}

	if s.deps.Catalog != nil {
		s.mux.HandleFunc("GET /api/v1/libraries", s.requireAuth(s.handleListLibraries))
		s.mux.HandleFunc("POST /api/v1/libraries", s.requireAdmin(s.handleCreateLibrary))
		s.mux.HandleFunc("PATCH /api/v1/libraries", s.requireAdmin(s.handleUpdateLibrary))
		s.mux.HandleFunc("POST /api/v1/libraries/cleanup", s.requireAdmin(s.handleCleanupLibrary))
		s.mux.HandleFunc("POST /api/v1/libraries/delete", s.requireAdmin(s.handleDeleteLibrary))
	}
	if s.deps.Importer != nil {
		s.mux.HandleFunc("POST /api/v1/libraries/import", s.requireAdmin(s.handleImportLibrary))
		s.mux.HandleFunc("POST /api/v1/libraries/refresh-availability", s.requireAdmin(s.handleRefreshAvailability))
		s.mux.HandleFunc("GET /api/v1/libraries/import/status", s.requireAuth(s.handleImportStatuses))
		s.mux.HandleFunc("GET /api/v1/libraries/stats", s.requireAuth(s.handleLibraryStats))
		s.mux.HandleFunc("GET /api/v1/libraries/publications", s.requireAuth(s.handleListPublications))
		s.mux.HandleFunc("GET /api/v1/libraries/generations", s.requireAuth(s.handleListGenerations))
		s.mux.HandleFunc("POST /api/v1/libraries/generations/cleanup", s.requireAdmin(s.handleCleanupImportGenerations))
		s.mux.HandleFunc("GET /api/v1/libraries/issues", s.requireAdmin(s.handleListScanIssues))
		s.mux.HandleFunc("POST /api/v1/libraries/issues/cleanup", s.requireAdmin(s.handleCleanupScanIssues))
		s.mux.HandleFunc("GET /api/v1/publications", s.requireAuth(s.handleGetPublication))
		s.mux.HandleFunc("GET /api/v1/publications/next-in-series", s.requireAuth(s.handleGetNextInSeries))
		s.mux.HandleFunc("POST /api/v1/publications/batch", s.requireAuth(s.handleGetPublicationsBatch))
	}
	if s.deps.Enricher != nil && s.deps.Jobs != nil {
		s.mux.HandleFunc("POST /api/v1/libraries/enrich", s.requireAdmin(s.handleEnrichLibrary))
	}
	if s.deps.ReadingState != nil && s.deps.Importer != nil && s.deps.Users != nil {
		// Личные данные чтения: прогресс по ReaderLocator, статусы,
		// «Продолжить чтение», история сессий. Конвенция API: чтение —
		// GET с query, мутации — PUT/POST с идентификатором в теле.
		s.mux.HandleFunc("PUT /api/v1/reading/progress", s.requireAuth(s.handlePutReadingProgress))
		s.mux.HandleFunc("GET /api/v1/reading/progress", s.requireAuth(s.handleGetReadingProgress))
		s.mux.HandleFunc("POST /api/v1/reading/progress/delete", s.requireAuth(s.handleDeleteReadingProgress))
		s.mux.HandleFunc("PUT /api/v1/reading/status", s.requireAuth(s.handlePutReadingStatus))
		s.mux.HandleFunc("GET /api/v1/reading/status", s.requireAuth(s.handleGetReadingStatus))
		s.mux.HandleFunc("PUT /api/v1/reading/series-status", s.requireAuth(s.handlePutReadingSeriesStatus))
		s.mux.HandleFunc("GET /api/v1/reading/series-status", s.requireAuth(s.handleGetReadingSeriesStatus))
		s.mux.HandleFunc("POST /api/v1/reading/series/issues/status", s.requireAuth(s.handleBulkSetComicSeriesIssuesStatus))
		s.mux.HandleFunc("GET /api/v1/reading/statuses", s.requireAuth(s.handleListReadingStatuses))
		s.mux.HandleFunc("GET /api/v1/reading/continue", s.requireAuth(s.handleListReadingContinue))
		s.mux.HandleFunc("GET /api/v1/reading/history", s.requireAuth(s.handleListReadingHistory))
		s.mux.HandleFunc("GET /api/v1/reading/annotations", s.requireAuth(s.handleListReadingAnnotations))
		s.mux.HandleFunc("POST /api/v1/reading/annotations", s.requireAuth(s.handleCreateReadingAnnotation))
		s.mux.HandleFunc("PATCH /api/v1/reading/annotations", s.requireAuth(s.handlePatchReadingAnnotation))
		s.mux.HandleFunc("POST /api/v1/reading/annotations/delete", s.requireAuth(s.handleDeleteReadingAnnotation))
	}
	if s.deps.ReadingState != nil && s.deps.Search != nil && s.deps.Users != nil {
		s.mux.HandleFunc("GET /api/v1/reading/smart-lists/publications", s.requireAuth(s.handleListSmartListPublications))
	}
	if s.deps.Sync != nil && s.deps.Users != nil {
		s.mux.HandleFunc("GET /api/v1/sync/pull", s.requireAuth(s.handleSyncPull))
		s.mux.HandleFunc("POST /api/v1/sync/push", s.requireAuth(s.handleSyncPush))
		s.mux.HandleFunc("GET /api/v1/sync/events", s.requireAuth(s.handleSyncEvents))
	}
	if s.deps.Search != nil {
		s.mux.HandleFunc("GET /api/v1/search/publications", s.requireAuth(s.handleSearchPublications))
		s.mux.HandleFunc("GET /api/v1/search/filters", s.requireAuth(s.handleListSearchFilters))
		s.mux.HandleFunc("POST /api/v1/search/reindex", s.requireAdmin(s.handleReindexSearch))
	}
	if s.deps.Content != nil {
		s.mux.HandleFunc("GET /api/v1/publications/file", s.requireAuth(s.handleDownloadPublicationFile))
	}
	if s.deps.Origin != nil {
		s.mux.HandleFunc("GET /api/v1/publications/origin", s.requireAuth(s.handleFileOrigin))
	}
	if s.deps.Covers != nil {
		s.mux.HandleFunc("GET /api/v1/publications/cover", s.requireAuth(s.handleDownloadCover))
	}
	if s.deps.BookImages != nil {
		s.mux.HandleFunc("GET /api/v1/publications/resource", s.requireAuth(s.handleBookResources))
	}
	if s.deps.Comics != nil && s.deps.Users != nil {
		s.mux.HandleFunc("GET /api/v1/comics/series", s.requireAuth(s.handleListComicSeries))
		s.mux.HandleFunc("POST /api/v1/comics/series/batch", s.requireAuth(s.handleGetComicSeriesBatch))
		s.mux.HandleFunc("GET /api/v1/comics/issues", s.requireAuth(s.handleSearchComicIssues))
		s.mux.HandleFunc("GET /api/v1/comics/filters", s.requireAuth(s.handleListComicFilters))
		s.mux.HandleFunc("GET /api/v1/comics/publishers", s.requireAuth(s.handleListComicPublishers))
		s.mux.HandleFunc("GET /api/v1/comics/folders", s.requireAuth(s.handleListComicFolders))
		s.mux.HandleFunc("GET /api/v1/comics/series/detail", s.requireAuth(s.handleGetComicSeries))
		s.mux.HandleFunc("GET /api/v1/comics/manifest", s.requireAuth(s.handleGetComicManifest))
	}
	if s.deps.ComicPages != nil {
		s.mux.HandleFunc("GET /api/v1/comics/page", s.requireAuth(s.handleGetComicPage))
	}
	if s.deps.Maintenance != nil {
		s.mux.HandleFunc("GET /api/v1/maintenance/status", s.requireAdmin(s.handleMaintenanceStatus))
	}
	if s.deps.Jobs != nil {
		s.mux.HandleFunc("GET /api/v1/jobs", s.requireAuth(s.handleListJobs))
		s.mux.HandleFunc("GET /api/v1/jobs/status", s.requireAuth(s.handleJobStatus))
		s.mux.HandleFunc("POST /api/v1/jobs/cancel", s.requireAdmin(s.handleCancelJob))
	}
	s.registerOPDSRoutes()
	s.registerKOSyncRoutes()
	if s.deps.UI != nil {
		// Корневой маршрут обслуживает статические ресурсы и SPA fallback.
		// Более специфичные API, healthcheck и Swagger маршруты имеют приоритет.
		s.mux.Handle("GET /", s.deps.UI)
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
	ctx, cancel := context.WithTimeout(r.Context(), readinessPingTimeout)
	defer cancel()
	if err := s.deps.Readiness.PingContext(ctx); err != nil {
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
//	@Description	Возвращает источники книг и комиксов, включая тип источника, parser profile и активное поколение импорта. Опциональный параметр kind фильтрует выдачу по типу содержимого (books или comics).
//	@Tags			libraries
//	@Produce		json
//	@Param			kind	query		string	false	"Тип содержимого: books или comics"
//	@Success		200	{object}	LibrariesResponse
//	@Failure		400	{object}	ErrorResponse
//	@Failure		500	{object}	ErrorResponse
//	@Router			/api/v1/libraries [get]
func (s *Server) handleListLibraries(w http.ResponseWriter, r *http.Request) {
	kindFilter := r.URL.Query().Get("kind")
	var libraries []catalog.Library
	var err error
	switch kindFilter {
	case "":
		libraries, err = s.deps.Catalog.ListLibraries(r.Context())
	case string(catalog.LibraryKindBooks):
		libraries, err = s.deps.Catalog.ListLibrariesByKind(r.Context(), catalog.LibraryKindBooks)
	case string(catalog.LibraryKindComics):
		libraries, err = s.deps.Catalog.ListLibrariesByKind(r.Context(), catalog.LibraryKindComics)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": fmt.Sprintf("kind must be %q or %q", catalog.LibraryKindBooks, catalog.LibraryKindComics),
		})
		return
	}
	if err != nil {
		s.writeCatalogError(w, err, "list libraries")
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
		s.writeCatalogError(w, err, "create library")
		return
	}
	s.logger.Info("library created", "library_id", library.ID, "name", library.Name)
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

// handleCleanupLibrary ставит фоновую задачу очистки старых данных импорта,
// сохраняя активный каталог.
//
//	@Summary		Очистить библиотеку
//	@Description	Ставит фоновую задачу library.cleanup: удаляет неактивные import generations, неактивные и удалённые публикации, старые media files, scan issues и неиспользуемых авторов. Активный каталог и сама библиотека сохраняются. Результат — через /api/v1/jobs.
//	@Tags			libraries
//	@Accept			json
//	@Produce		json
//	@Param			request	body		catalog.LibraryCleanupRequest	true	"UUID библиотеки"
//	@Success		202		{object}	jobs.Job
//	@Failure		400		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/libraries/cleanup [post]
func (s *Server) handleCleanupLibrary(w http.ResponseWriter, r *http.Request) {
	var request catalog.LibraryCleanupRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.Catalog.ValidateLibraryOperation(r.Context(), request.LibraryID); err != nil {
		s.writeCatalogError(w, err, "cleanup library")
		return
	}
	job, err := s.deps.Jobs.Submit(jobs.SubmitOptions{
		Kind:      jobs.KindLibraryCleanup,
		LibraryID: request.LibraryID,
		Key:       libraryJobKey(jobs.KindLibraryCleanup, request.LibraryID),
		Run: func(ctx context.Context) (any, error) {
			return s.deps.Catalog.CleanupLibrary(ctx, request.LibraryID)
		},
	})
	if err != nil {
		s.writeJobSubmitError(w, err, "cleanup library")
		return
	}
	s.logger.Info("library cleanup job submitted", "library_id", request.LibraryID, "job_id", job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

// handleDeleteLibrary ставит фоновую задачу полного удаления библиотеки.
// Синхронно проверяются существование библиотеки и confirm-подтверждение
// (имя библиотеки), дальше удаление каталога и синхронизация поискового
// индекса идут в фоне, отслеживаются через GET /api/v1/jobs.
//
//	@Summary		Удалить библиотеку
//	@Description	Ставит фоновую задачу library.delete: удаляет источник, публикации, media files, import generations и scan issues библиотеки, затем пересинхронизирует поисковый индекс. Для подтверждения confirm должен совпадать с именем библиотеки.
//	@Tags			libraries
//	@Accept			json
//	@Produce		json
//	@Param			request	body	catalog.DeleteLibraryRequest	true	"UUID библиотеки и подтверждение"
//	@Success		202		{object}	jobs.Job
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/libraries/delete [post]
func (s *Server) handleDeleteLibrary(w http.ResponseWriter, r *http.Request) {
	var request catalog.DeleteLibraryRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.deps.Catalog.ValidateDeleteRequest(r.Context(), request); err != nil {
		s.writeCatalogError(w, err, "delete library")
		return
	}

	job, err := s.deps.Jobs.Submit(jobs.SubmitOptions{
		Kind:      jobs.KindLibraryDelete,
		LibraryID: request.LibraryID,
		Key:       libraryJobKey(jobs.KindLibraryDelete, request.LibraryID),
		Exclusive: true,
		Run: func(ctx context.Context) (any, error) {
			if err := s.deps.Catalog.DeleteLibrary(ctx, request); err != nil {
				return nil, err
			}
			if s.deps.Search != nil {
				if _, err := s.deps.Search.Reindex(ctx, search.ReindexRequest{LibraryID: request.LibraryID}); err != nil {
					return nil, fmt.Errorf("remove deleted library from search index: %w", err)
				}
			}
			return map[string]bool{"deleted": true}, nil
		},
	})
	if err != nil {
		s.writeJobSubmitError(w, err, "delete library")
		return
	}
	s.logger.Info("library delete job submitted", "library_id", request.LibraryID, "job_id", job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

// handleImportLibrary ставит фоновую задачу импорта выбранной библиотеки.
// Импорт миллионного каталога занимает минуты, поэтому endpoint сразу
// возвращает 202 с задачей, а итог и живой прогресс доступны через
// GET /api/v1/jobs и GET /api/v1/libraries/import/status.
//
//	@Summary		Импортировать библиотеку
//	@Description	Ставит фоновую задачу library.import: создаёт новое import generation, сканирует источник и атомарно публикует его. Результат и ошибки — через /api/v1/jobs/{id}. Folder-импорт по умолчанию ищет FB2/EPUB рекурсивно.
//	@Tags			imports
//	@Accept			json
//	@Produce		json
//	@Param			request	body		catalog.ImportLibraryRequest	true	"UUID библиотеки и настройки импорта"
//	@Success		202		{object}	jobs.Job
//	@Failure		400		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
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

	job, err := s.deps.Jobs.Submit(jobs.SubmitOptions{
		Kind:      jobs.KindLibraryImport,
		LibraryID: request.LibraryID,
		Key:       libraryJobKey(jobs.KindLibraryImport, request.LibraryID),
		Exclusive: true,
		Run: func(ctx context.Context) (any, error) {
			result, err := s.deps.Importer.ImportLibrary(ctx, request)
			if err != nil {
				return nil, err
			}
			// Догоняющее обогащение (хэши + аннотации) — отдельной
			// неэксклюзивной задачей после публикации поколения: импорт не
			// платит за полное чтение файлов, а хэши и аннотации новых
			// файлов появляются сразу, не дожидаясь ручного запуска.
			if s.deps.Enricher != nil {
				if _, enrichErr := s.submitEnrichJob(request.LibraryID); enrichErr != nil &&
					!errors.Is(enrichErr, jobs.ErrJobAlreadyRunning) {
					s.logger.Warn("enrich job submit after import failed",
						"library_id", request.LibraryID, "error", enrichErr)
				}
			}
			return result, nil
		},
	})
	if err != nil {
		s.writeJobSubmitError(w, err, "import library")
		return
	}
	s.logger.Info("library import job submitted", "library_id", request.LibraryID, "job_id", job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

// EnrichLibraryRequest — тело запроса на обогащение файлов библиотеки.
type EnrichLibraryRequest struct {
	LibraryID uuid.UUID `json:"libraryId"`
}

// handleEnrichLibrary ставит фоновую задачу library.enrich: одним проходом
// по файлам библиотеки досчитываются контентные хэши (xxh64) и извлекаются
// аннотации из метаданных книг. Задача идемпотентна и возобновляема:
// обработанные файлы выпадают из выборок.
//
//	@Summary		Обогатить файлы библиотеки (хэши + аннотации)
//	@Description	Ставит фоновую задачу library.enrich: досчитывает контентные хэши файлов, дайджесты KOSync (partial_md5/filename_md5) и аннотации публикаций одним проходом. Автоматически запускается после каждого импорта. Прогресс и результат — через /api/v1/jobs.
//	@Tags			libraries
//	@Accept			json
//	@Produce		json
//	@Param			request	body		EnrichLibraryRequest	true	"UUID библиотеки"
//	@Success		202		{object}	jobs.Job
//	@Failure		400		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Router			/api/v1/libraries/enrich [post]
func (s *Server) handleEnrichLibrary(w http.ResponseWriter, r *http.Request) {
	var request EnrichLibraryRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if request.LibraryID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId is required"})
		return
	}
	job, err := s.submitEnrichJob(request.LibraryID)
	if err != nil {
		s.writeJobSubmitError(w, err, "enrich library")
		return
	}
	s.logger.Info("enrich job submitted", "library_id", request.LibraryID, "job_id", job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

// submitEnrichJob ставит задачу library.enrich для библиотеки.
// Независимая: поисковый индекс не трогает, распаковки ограничены
// собственным пулом воркеров enrich-сервиса, а защищённая запись
// результатов допускает параллельный импорт/удаление. Долгое обогащение
// не должно держать очередь эксклюзивных задач. Прогоны для разных
// библиотек сериализованы Serial-группой: параллельные декомпрессоры
// нескольких библиотек съедают весь CPU, поэтому задачи считаются друг
// за другом, как импорты.
func (s *Server) submitEnrichJob(libraryID uuid.UUID) (jobs.Job, error) {
	return s.deps.Jobs.Submit(jobs.SubmitOptions{
		Kind:        jobs.KindLibraryEnrich,
		LibraryID:   libraryID,
		Key:         libraryJobKey(jobs.KindLibraryEnrich, libraryID),
		Independent: true,
		Serial:      string(jobs.KindLibraryEnrich),
		Run: func(ctx context.Context) (any, error) {
			progress := func(processed, total, bytes int64) {
				jobs.ReportProgress(ctx, jobs.Progress{
					Processed: processed,
					Total:     total,
					Bytes:     bytes,
				})
			}
			return s.deps.Enricher.EnrichLibrary(ctx, libraryID, progress)
		},
	})
}

// handleImportStatuses возвращает живое состояние импортов по библиотекам.//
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
//	@Param			libraryId	query		[]string	false	"UUID библиотеки; параметр повторяется для нескольких библиотек (OR); без параметра возвращаются все библиотеки"	collectionFormat(multi)
//	@Param			page		query		int			false	"Номер страницы, начиная с 1; нельзя сочетать с cursor"	minimum(1)
//	@Param			pageSize	query		int			false	"Размер страницы"	default(50)	minimum(1)	maximum(200)
//	@Param			cursor		query		string		false	"Cursor из nextCursor; режим бесконечного скролла"
//	@Param			query		query		string		false	"Поиск по названию и исходному пути"	maxlength(500)
//	@Param			format		query		[]string	false	"Фильтр формата; параметр повторяется (OR)"	collectionFormat(multi)	Enums(fb2,epub,txt,md,pdf)
//	@Param			availability	query	string	false	"Фильтр доступности файла"	Enums(available,missing)
//	@Param			language	query		[]string	false	"Фильтр языка, например ru или en; параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			author		query		[]string	false	"Фильтр автора; параметр повторяется, объединение — authorOperation"	collectionFormat(multi)
//	@Param			authorOperation	query	string	false	"Объединение значений author"	Enums(or,and)
//	@Param			series		query		[]string	false	"Фильтр серии; параметр повторяется, объединение — seriesOperation"	collectionFormat(multi)
//	@Param			seriesOperation	query	string	false	"Объединение значений series"	Enums(or,and)
//	@Param			genre		query		[]string	false	"Фильтр жанра; параметр повторяется, объединение — genreOperation"	collectionFormat(multi)
//	@Param			genreOperation	query	string	false	"Объединение значений genre"	Enums(or,and)
//	@Param			keyword		query		[]string	false	"Фильтр ключевого слова; параметр повторяется, объединение — keywordOperation"	collectionFormat(multi)
//	@Param			keywordOperation	query	string	false	"Объединение значений keyword"	Enums(or,and)
//	@Param			isbn		query		[]string	false	"Фильтр ISBN; параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			year		query		int			false	"Фильтр точного года издания; несовместим с yearMin/yearMax"	minimum(0)
//	@Param			yearMin		query		int			false	"Минимальный год издания"	minimum(0)
//	@Param			yearMax		query		int			false	"Максимальный год издания"	minimum(0)
//	@Param			rating		query		int			false	"Фильтр точной оценки"	minimum(0)	maximum(10)
//	@Param			ratingMin	query		int			false	"Минимальная оценка"	minimum(0)	maximum(10)
//	@Param			sort		query		string		false	"Поле сортировки"	Enums(id,title,createdAt,relevance)
//	@Param			order		query		string		false	"Направление сортировки"	Enums(asc,desc)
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
//	@Param			libraryId	query		[]string	false	"UUID библиотеки; параметр повторяется для нескольких библиотек (OR)"	collectionFormat(multi)
//	@Param			kind		query		string		false	"Тип библиотеки"	Enums(books,comics)
//	@Param			page		query		int			false	"Номер страницы; нельзя сочетать с cursor. OFFSET-пагинация деградирует линейно с номером страницы — для последовательного листания используйте cursor"	minimum(1)
//	@Param			cursor		query		string		false	"Cursor из nextCursor предыдущей страницы; keyset-пагинация без деградации на глубоких страницах"
//	@Param			pageSize	query		int			false	"Размер страницы"	default(50)	minimum(1)	maximum(200)
//	@Param			query		query		string		false	"Поисковый запрос"	maxlength(500)
//	@Param			format		query		[]string	false	"Фильтр формата; параметр повторяется (OR)"	collectionFormat(multi)	Enums(fb2,epub,txt,md,pdf)
//	@Param			availability	query	string	false	"Фильтр доступности файла"	Enums(available,missing)
//	@Param			language	query		[]string	false	"Фильтр языка (ISO 639-1, например ru, en, uk); параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			author		query		[]string	false	"Фильтр автора (по подстроке); параметр повторяется, объединение — authorOperation"	collectionFormat(multi)
//	@Param			authorOperation	query	string	false	"Объединение значений author"	Enums(or,and)
//	@Param			series		query		[]string	false	"Фильтр серии (по подстроке); параметр повторяется, объединение — seriesOperation"	collectionFormat(multi)
//	@Param			seriesOperation	query	string	false	"Объединение значений series"	Enums(or,and)
//	@Param			genre		query		[]string	false	"Фильтр жанра (по подстроке); параметр повторяется, объединение — genreOperation"	collectionFormat(multi)
//	@Param			genreOperation	query	string	false	"Объединение значений genre"	Enums(or,and)
//	@Param			keyword		query		[]string	false	"Фильтр ключевого слова (по подстроке); параметр повторяется, объединение — keywordOperation"	collectionFormat(multi)
//	@Param			keywordOperation	query	string	false	"Объединение значений keyword"	Enums(or,and)
//	@Param			isbn		query		[]string	false	"Фильтр ISBN; параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			year		query		int			false	"Фильтр точного года издания; несовместим с yearMin/yearMax"	minimum(0)
//	@Param			yearMin		query		int			false	"Минимальный год издания"	minimum(0)
//	@Param			yearMax		query		int			false	"Максимальный год издания"	minimum(0)
//	@Param			rating		query		int			false	"Фильтр точной оценки"	minimum(0)	maximum(10)
//	@Param			ratingMin	query		int			false	"Минимальная оценка"	minimum(0)	maximum(10)
//	@Param			sort		query		string		false	"Поле сортировки"	Enums(id,title,createdAt,relevance)
//	@Param			order		query		string		false	"Направление сортировки"	Enums(asc,desc)
//	@Param			hideDuplicates	query	bool	false	"Скрыть дубликаты: одна запись на группу «название + язык + авторы»;"
//	@Param			hideRead	query		bool		false	"Скрыть прочитанные текущим пользователем (статус done или fraction ≥ 0.98)"
//	@Param			readingStatus	query		[]string	false	"Эффективный статус чтения (notstarted/want/reading/done); параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			medium		query		[]string	false	"Вид издания: comic или manga; параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			publisher	query		[]string	false	"Издатель ComicInfo (по подстроке); параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			imprint		query		[]string	false	"Импринт ComicInfo (по подстроке)"	collectionFormat(multi)
//	@Param			ageRating	query		[]string	false	"Возрастной рейтинг ComicInfo"	collectionFormat(multi)
//	@Param			comicFormat	query		[]string	false	"Формат ComicInfo (например, web, tpb)"	collectionFormat(multi)
//	@Param			storyArc	query		[]string	false	"Сюжетная арка ComicInfo"	collectionFormat(multi)
//	@Param			character	query		[]string	false	"Персонаж ComicInfo"	collectionFormat(multi)
//	@Param			team		query		[]string	false	"Команда ComicInfo"	collectionFormat(multi)
//	@Param			location	query		[]string	false	"Локация ComicInfo"	collectionFormat(multi)
//	@Param			writer		query		[]string	false	"Сценарист ComicInfo"	collectionFormat(multi)
//	@Param			artist		query		[]string	false	"Художник ComicInfo (Penciller или CoverArtist)"	collectionFormat(multi)
//	@Param			inker		query		[]string	false	"Тушевщик ComicInfo"	collectionFormat(multi)
//	@Param			colorist	query		[]string	false	"Колорист ComicInfo"	collectionFormat(multi)
//	@Param			letterer	query		[]string	false	"Леттерер ComicInfo"	collectionFormat(multi)
//	@Param			editor		query		[]string	false	"Редактор ComicInfo"	collectionFormat(multi)
//	@Param			translator	query		[]string	false	"Переводчик ComicInfo"	collectionFormat(multi)
//	@Param			issueKind	query		[]string	false	"Вид выпуска (regular/special/annual/one_shot/tpb/omnibus/extra/artbook)"	collectionFormat(multi)
//	@Param			readingDirection	query	[]string	false	"Направление чтения (ltr/rtl)"	collectionFormat(multi)
//	@Param			specialOnly	query		bool	false	"Только специальные выпуски и one-shot"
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
	hideRead, ok := parseReadingBool(w, r, "hideRead")
	if !ok {
		return
	}
	if hideRead || len(query.ReadingStatuses) > 0 {
		// Персональные фильтры текущего пользователя: «скрыть прочитанное»
		// и статус чтения. В open mode — синтетический пользователь с Nil
		// UUID, его отметки тоже работают.
		user, hasUser := userFromContext(r.Context())
		if hasUser {
			if hideRead {
				query.HideRead = true
			}
			query.ReaderID = user.ID
		} else {
			query.HideRead = false
			query.ReadingStatuses = nil
		}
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
//	@Param			convert	query	string	false	"Конвертация: fb2 (из txt/md) или cbz (из cbz/cbr/cb7/zip/rar/7z)"
//	@Success		200	{file}	binary	"Содержимое файла"
//	@Failure		400	{object}	ErrorResponse
//	@Failure		404	{object}	ErrorResponse
//	@Failure		410	{object}	ErrorResponse
//	@Failure		413	{object}	ErrorResponse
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
	convertTo := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("convert")))
	if convertTo != "" && convertTo != "fb2" && convertTo != "cbz" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "convert supports only \"fb2\" and \"cbz\""})
		return
	}
	capture := wrapFileDigestCapture(w, r)
	w = capture
	defer s.recordCapturedFileDigest(capture, fileID, convertTo)

	if convertTo == "cbz" {
		s.serveConvertedCBZ(w, r, fileID)
		return
	}

	file, err := s.deps.Content.OpenFile(r.Context(), fileID, r.URL.Query().Get("format"))
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			// Клиент ушёл в середине распаковки книги: ответ не нужен.
			return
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

	// Детали выдачи логируем на Debug: file_id, формат и Range-заголовок.
	s.logger.Debug("serve publication file",
		"file_id", fileID,
		"format", file.Format,
		"convert", convertTo,
		"range", r.Header.Get("Range"),
	)

	if convertTo == "fb2" {
		s.serveConvertedFB2(w, fileID, file)
		return
	}

	contentType := "application/octet-stream"
	switch file.Format {
	case "fb2":
		contentType = "application/xml"
	case "epub":
		contentType = "application/epub+zip"
	case "pdf":
		contentType = "application/pdf"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", file.Name))
	// Контентный хэш оригинала — клиентский DownloadManager сверяет им
	// скачанный файл (для convert байты другие, там хэш не выставляется).
	if file.Hash != "" {
		w.Header().Set("X-Content-Hash", file.Hash)
	}

	// Seekable-файлы (обычные файлы folder-источника) отдаются через
	// http.ServeContent: он сам разбирает Range и выставляет Content-Length.
	if file.Seeker != nil {
		http.ServeContent(w, r, file.Name, file.ModTime, file.Seeker)
		return
	}
	// Потоковые записи архивов идут через io.Copy; без явного Content-Length
	// ответ получил бы chunked-кодировку, поэтому размер задаём вручную.
	if file.Size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(file.Size, 10))
	}
	if _, err := io.Copy(w, file.Reader); err != nil {
		s.logger.Error("stream publication file", "file_id", fileID, "error", err)
	}
}

// ComicCBZPreparer — подготовка комикс-архива к выдаче как CBZ.
type ComicCBZPreparer interface {
	PrepareComicCBZ(ctx context.Context, fileID uuid.UUID) (string, catalog.MediaFile, bool, error)
}

// serveConvertedCBZ отдаёт комикс-архив (в т.ч. RAR/7z) как ZIP (CBZ):
// браузерная читалка и DownloadManager работают только с ZIP-контейнером.
// RAR/7z перепаковываются в дисковый кэш, откуда файл отдаётся с Range.
func (s *Server) serveConvertedCBZ(w http.ResponseWriter, r *http.Request, fileID uuid.UUID) {
	preparer, ok := s.deps.Content.(ComicCBZPreparer)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "convert=cbz is not supported"})
		return
	}
	preparedPath, mediaFile, _, err := preparer.PrepareComicCBZ(r.Context(), fileID)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return
		case errors.Is(err, catalog.ErrMediaFileNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "media file not found"})
		case errors.Is(err, content.ErrFileUnavailable):
			writeJSON(w, http.StatusGone, map[string]string{"error": err.Error()})
		default:
			s.writeCatalogError(w, err, "prepare CBZ for download")
		}
		return
	}
	handle, err := os.Open(preparedPath)
	if err != nil {
		s.writeCatalogError(w, err, "open prepared CBZ")
		return
	}
	defer handle.Close()
	stat, err := handle.Stat()
	if err != nil {
		s.writeCatalogError(w, err, "stat prepared CBZ")
		return
	}
	name := strings.TrimSuffix(path.Base(filepath.ToSlash(mediaFile.RelativePath)), path.Ext(mediaFile.RelativePath)) + ".cbz"
	w.Header().Set("Content-Type", "application/vnd.comicbook+zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	http.ServeContent(w, r, name, stat.ModTime(), handle)
}

// serveConvertedFB2 отдаёт TXT/Markdown-публикацию как FB2, сконвертированный
// на лету (читалка foliate-js не открывает эти форматы). Конвертация идёт
// целиком в память, поэтому ответ получает честный Content-Length, а
// детерминированный выход конвертера сохраняет стабильные CFI-позиции чтения.
func (s *Server) serveConvertedFB2(w http.ResponseWriter, fileID uuid.UUID, file content.File) {
	data, err := io.ReadAll(io.LimitReader(file.Reader, convert.MaxInputBytes+1))
	if err != nil {
		s.writeCatalogError(w, err, "read publication file for conversion")
		return
	}
	if len(data) > convert.MaxInputBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "file is too large to convert"})
		return
	}
	title := convertedBookTitle(file.Name)
	var book []byte
	switch file.Format {
	case "txt":
		book, err = convert.TXTToFB2(data, title)
	case "md":
		book, err = convert.MDToFB2(data, title)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "convert=fb2 supports only txt and md files"})
		return
	}
	if err != nil {
		s.writeCatalogError(w, err, "convert publication file")
		return
	}
	name := strings.TrimSuffix(file.Name, path.Ext(file.Name)) + ".fb2"
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Content-Length", strconv.Itoa(len(book)))
	if _, err := w.Write(book); err != nil {
		s.logger.Error("stream converted publication file", "file_id", fileID, "error", err)
	}
}

// convertedBookTitle — общий с индексацией дайджестов KOSync вывод заголовка
// из имени файла (делегирует в convert, чтобы заголовок FB2 не разошёлся).
func convertedBookTitle(name string) string {
	return convert.BookTitleFromFileName(name)
}

// handleDownloadCover отдаёт обложку публикации: встроенную в FB2/EPUB или
// внешнюю из каталога обложек библиотеки (Traum covers/images). Результат
// кэшируется на диске в cacheDir/covers, поэтому повторные запросы не
// распаковывают архив заново.
//
//	@Summary		Обложка публикации
//	@Description	Возвращает обложку по UUID media-файла. Сначала проверяется внешний каталог обложек библиотеки (если настроен), затем извлекается встроенная обложка FB2/EPUB. Если обложки нет — 204 без тела (штатная ситуация, чтобы <img> в браузере не логировал ошибки).
//	@Tags			publications
//	@Produce		jpeg
//	@Param			fileId	query	string	true	"UUID media-файла из publication.file.id"
//	@Success		200	{file}	binary	"Изображение обложки"
//	@Success		204	"Обложка отсутствует"
//	@Failure		400	{object}	ErrorResponse
//	@Failure		404	{object}	ErrorResponse
//	@Failure		410	{object}	ErrorResponse
//	@Failure		500	{object}	ErrorResponse
//	@Router			/api/v1/publications/cover [get]
func (s *Server) handleDownloadCover(w http.ResponseWriter, r *http.Request) {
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

	cover, err := s.deps.Covers.Cover(r.Context(), fileID)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			// Клиент оборвал соединение (быстрая навигация по каталогу):
			// ответ некому читать, шум в логе и 500 не нужны — тихо выходим.
			return
		case errors.Is(err, catalog.ErrMediaFileNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "media file not found"})
		case errors.Is(err, content.ErrFileUnavailable):
			writeJSON(w, http.StatusGone, map[string]string{"error": err.Error()})
		case errors.Is(err, covers.ErrNotFound):
			// Отсутствие обложки — штатная ситуация. 204 не засоряет консоль
			// браузера ошибками (в отличие от 404 на <img>) и кэшируется,
			// поэтому повторные просмотры не дёргают сервер.
			w.Header().Set("Cache-Control", "private, max-age=86400")
			w.WriteHeader(http.StatusNoContent)
		default:
			s.writeCatalogError(w, err, "load cover")
		}
		return
	}
	w.Header().Set("Content-Type", cover.ContentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "cover", time.Time{}, bytes.NewReader(cover.Data))
}

// handleFileOrigin возвращает диагностический снимок происхождения
// media-файла: локатор, библиотека, публикация и состояние архива на диске.
//
//	@Summary		Происхождение файла
//	@Description	Возвращает файловый локатор, контекст библиотеки и публикации media-файла, а также фактическое состояние архива на диске (exists/size/mtime).
//	@Tags			publications
//	@Produce		json
//	@Param			fileId	query		string	true	"UUID media-файла"
//	@Success		200		{object}	content.OriginInfo
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/publications/origin [get]
func (s *Server) handleFileOrigin(w http.ResponseWriter, r *http.Request) {
	fileID, err := parseRequiredUUIDQuery(w, r, "fileId")
	if err != nil {
		return
	}
	info, err := s.deps.Origin.Origin(r.Context(), fileID)
	if err != nil {
		if errors.Is(err, catalog.ErrMediaFileNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "media file not found"})
			return
		}
		s.writeCatalogError(w, err, "load file origin")
		return
	}
	writeJSON(w, http.StatusOK, info)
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
//	@Param			query		query		string	false	"Строка поиска значения"	maxlength(500)
//	@Param			match		query		string	false	"Режим сопоставления: contains — подстрока (по умолчанию), prefix — значения, у которых со строки начинается любое слово"	Enums(contains,prefix)
//	@Param			libraryId	query		string	false	"UUID библиотеки"
//	@Param			kind		query		string	false	"Тип библиотеки"	Enums(books,comics)
//	@Param			limit		query		int		false	"Максимум значений"	minimum(1)	maximum(2000)
//	@Success		200			{object}	catalog.FilterValuePage
//	@Failure		400			{object}	ErrorResponse
//	@Failure		500			{object}	ErrorResponse
//	@Router			/api/v1/search/filters [get]
func (s *Server) handleListSearchFilters(w http.ResponseWriter, r *http.Request) {
	queryValues := r.URL.Query()
	query := catalog.FilterValueQuery{
		Field:  catalog.FilterValueField(queryValues.Get("field")),
		Search: queryValues.Get("query"),
		Match:  catalog.FilterValueMatch(queryValues.Get("match")),
		Kind:   catalog.LibraryKind(queryValues.Get("kind")),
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

// handleReindexSearch ставит фоновую задачу перестроения поискового индекса.
//
//	@Summary		Перестроить поисковый индекс
//	@Description	Ставит фоновую задачу search.reindex: если libraryId не передан, индекс перестраивается для всех библиотек. Импорт также выполняет синхронизацию индекса автоматически. Результат — через /api/v1/jobs.
//	@Tags			search
//	@Accept			json
//	@Produce		json
//	@Param			request	body		search.ReindexRequest	false	"UUID библиотеки; пустой объект означает полное пересоздание индекса со сбросом документов всех библиотек"
//	@Success		202		{object}	jobs.Job
//	@Failure		400		{object}	ErrorResponse
//	@Failure		409		{object}	ErrorResponse
//	@Failure		500		{object}	ErrorResponse
//	@Router			/api/v1/search/reindex [post]
func (s *Server) handleReindexSearch(w http.ResponseWriter, r *http.Request) {
	var request search.ReindexRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	job, err := s.deps.Jobs.Submit(jobs.SubmitOptions{
		Kind:      jobs.KindSearchReindex,
		LibraryID: request.LibraryID,
		Key:       libraryJobKey(jobs.KindSearchReindex, request.LibraryID),
		Exclusive: true,
		Run: func(ctx context.Context) (any, error) {
			return s.deps.Search.Reindex(ctx, request)
		},
	})
	if err != nil {
		s.writeJobSubmitError(w, err, "reindex search")
		return
	}
	s.logger.Info("search reindex job submitted", "library_id", request.LibraryID, "job_id", job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

// parsePublicationQuery разбирает общие query-параметры выдачи публикаций
// (пагинация, фильтры, сортировка). При ошибке пишет 400 и возвращает ok=false.
func parsePublicationQuery(w http.ResponseWriter, r *http.Request) (catalog.PublicationQuery, bool) {
	queryValues := r.URL.Query()

	// Фильтры-списки передаются повторением параметра (format=fb2&format=epub):
	// старые одиночные запросы остаются валидными частным случаем.
	var libraryIDs []uuid.UUID
	for _, rawLibraryID := range queryValues["libraryId"] {
		if rawLibraryID == "" {
			continue
		}
		parsedLibraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
			return catalog.PublicationQuery{}, false
		}
		libraryIDs = append(libraryIDs, parsedLibraryID)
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
	yearMin, err := parseNonNegativeQueryInt(queryValues.Get("yearMin"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "yearMin must be a non-negative integer"})
		return catalog.PublicationQuery{}, false
	}
	yearMax, err := parseNonNegativeQueryInt(queryValues.Get("yearMax"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "yearMax must be a non-negative integer"})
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
		LibraryIDs:       libraryIDs,
		Kind:             catalog.LibraryKind(queryValues.Get("kind")),
		Search:           queryValues.Get("query"),
		Formats:          queryValues["format"],
		Languages:        queryValues["language"],
		Authors:          queryValues["author"],
		Series:           queryValues["series"],
		Genres:           queryValues["genre"],
		Keywords:         queryValues["keyword"],
		ISBNs:            queryValues["isbn"],
		AuthorOperation:  catalog.FilterOperation(queryValues.Get("authorOperation")),
		SeriesOperation:  catalog.FilterOperation(queryValues.Get("seriesOperation")),
		GenreOperation:   catalog.FilterOperation(queryValues.Get("genreOperation")),
		KeywordOperation: catalog.FilterOperation(queryValues.Get("keywordOperation")),
		Availability:     queryValues.Get("availability"),
		ReadingStatuses:  queryValues["readingStatus"],
		Year:             year,
		YearMin:          yearMin,
		YearMax:          yearMax,
		Rating:           rating,
		RatingMin:        ratingMin,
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
			SpecialOnly:       queryValues.Get("specialOnly") == "true",
		},
		Sort:     catalog.PublicationSort(queryValues.Get("sort")),
		Order:    catalog.SortOrder(queryValues.Get("order")),
		Page:     page,
		PageSize: pageSize,
		Cursor:   cursor,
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

func comicMediumsFromStrings(values []string) []catalog.ComicMedium {
	if len(values) == 0 {
		return nil
	}
	result := make([]catalog.ComicMedium, len(values))
	for i, value := range values {
		result[i] = catalog.ComicMedium(value)
	}
	return result
}

func comicIssueKindsFromStrings(values []string) []catalog.ComicIssueKind {
	if len(values) == 0 {
		return nil
	}
	result := make([]catalog.ComicIssueKind, len(values))
	for i, value := range values {
		result[i] = catalog.ComicIssueKind(value)
	}
	return result
}

func comicReadingDirectionsFromStrings(values []string) []catalog.ComicReadingDirection {
	if len(values) == 0 {
		return nil
	}
	result := make([]catalog.ComicReadingDirection, len(values))
	for i, value := range values {
		result[i] = catalog.ComicReadingDirection(value)
	}
	return result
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
	s.logger.Info("import generations cleaned up", "library_id", request.LibraryID, "removed", removed)
	writeJSON(w, http.StatusOK, map[string]int64{"removed": removed})
}

// handleCleanupScanIssues удаляет scan issues по выбранному фильтру.
//
//	@Summary		Очистить ошибки импорта
//	@Description	Удаляет scan issues по libraryId, generationId и необязательному списку кодов codes. Хотя бы один из фильтров libraryId или generationId обязателен.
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
	s.logger.Info("scan issues cleaned up", "library_id", request.LibraryID, "removed", removed)
	writeJSON(w, http.StatusOK, map[string]int64{"removed": removed})
}

// handleListScanIssues возвращает ошибки сканирования и разбора метаданных.
//
//	@Summary		Ошибки импорта
//	@Description	Возвращает scan issues (только для администратора) для одной библиотеки, import generation или всего каталога. Поле byCode содержит сводку количества по кодам без учёта фильтра code; active=true ограничивает активным поколением библиотеки.
//	@Tags			imports
//	@Produce		json
//	@Param			libraryId		query		string		false	"UUID библиотеки"
//	@Param			generationId	query		string		false	"UUID import generation"
//	@Param			code			query		[]string	false	"Фильтр по коду проблемы; параметр повторяется (OR)"	collectionFormat(multi)
//	@Param			active			query		bool	false	"Только активное поколение библиотеки (требует libraryId)"	default(false)
//	@Param			page			query		int		false	"Номер страницы"	minimum(1)
//	@Param			pageSize		query		int		false	"Размер страницы"	minimum(1)	maximum(200)
//	@Success		200				{object}	catalog.ScanIssuePage
//	@Failure		400				{object}	ErrorResponse
//	@Failure		403				{object}	ErrorResponse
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
	query.Codes = queryValues["code"]
	query.ActiveOnly = queryValues.Get("active") == "true"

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

// parsePositiveQueryInt парсит query-параметр как целое >= 1; пустое
// значение заменяется fallback.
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

// parseNonNegativeQueryInt парсит query-параметр как целое >= 0; пустое
// значение трактуется как 0.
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

// handleListJobs возвращает фоновые задачи, от новых к старым.
//
//	@Summary		Список фоновых задач
//	@Description	Возвращает задачи импорта, удаления, очистки библиотек и перестроения индекса. Поддерживает фильтры kind, libraryId, status и limit.
//	@Tags			jobs
//	@Produce		json
//	@Param			kind		query		string	false	"Тип задачи"	Enums(library.import,library.delete,library.cleanup,search.reindex)
//	@Param			libraryId	query		string	false	"UUID библиотеки"
//	@Param			status		query		string	false	"Статус задачи"	Enums(queued,running,succeeded,failed,canceled)
//	@Param			limit		query		int		false	"Максимум задач"	minimum(1)	maximum(500)
//	@Success		200			{object}	jobs.JobPage
//	@Failure		400			{object}	ErrorResponse
//	@Router			/api/v1/jobs [get]
func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	filter, ok := parseJobFilter(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, jobs.JobPage{Items: s.deps.Jobs.List(filter)})
}

// handleJobStatus возвращает состояние одной фоновой задачи.
//
//	@Summary		Статус фоновой задачи
//	@Description	Возвращает снимок задачи: статус, счётчики ошибок и результат завершённой операции (catalog.ImportResult, catalog.CleanupResult, search.ReindexResult).
//	@Tags			jobs
//	@Produce		json
//	@Param			jobId	query		string	true	"UUID задачи"
//	@Success		200		{object}	jobs.Job
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/jobs/status [get]
func (s *Server) handleJobStatus(w http.ResponseWriter, r *http.Request) {
	jobID, ok := parseJobID(w, r)
	if !ok {
		return
	}
	job, err := s.deps.Jobs.Get(jobID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	writeJSON(w, http.StatusOK, job)
}

// handleCancelJob отменяет выполняющуюся или ожидающую задачу.
//
//	@Summary		Отменить фоновую задачу
//	@Description	Отменяет задачу по UUID. Операция замечает отмену через контекст; задача переходит в статус canceled.
//	@Tags			jobs
//	@Accept			json
//	@Produce		json
//	@Param			request	body		jobs.CancelRequest	true	"UUID задачи"
//	@Success		200		{object}	jobs.Job
//	@Failure		400		{object}	ErrorResponse
//	@Failure		404		{object}	ErrorResponse
//	@Router			/api/v1/jobs/cancel [post]
func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	var request jobs.CancelRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	job, err := s.deps.Jobs.Cancel(request.JobID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "job not found"})
		return
	}
	s.logger.Info("job canceled", "job_id", request.JobID)
	writeJSON(w, http.StatusOK, job)
}

// parseJobID читает обязательный UUID задачи из query-параметра jobId.
// При ошибке пишет 400 и возвращает ok=false.
func parseJobID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	rawJobID := r.URL.Query().Get("jobId")
	if rawJobID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "jobId is required"})
		return uuid.Nil, false
	}
	jobID, err := uuid.Parse(rawJobID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "jobId must be a valid UUID"})
		return uuid.Nil, false
	}
	return jobID, true
}

// parseJobFilter разбирает фильтры списка задач (kind, libraryId, status,
// limit). При ошибке пишет 400 и возвращает ok=false.
func parseJobFilter(w http.ResponseWriter, r *http.Request) (jobs.Filter, bool) {
	queryValues := r.URL.Query()
	filter := jobs.Filter{
		Kind:   jobs.Kind(queryValues.Get("kind")),
		Status: jobs.Status(queryValues.Get("status")),
	}
	if rawLibraryID := queryValues.Get("libraryId"); rawLibraryID != "" {
		libraryID, err := uuid.Parse(rawLibraryID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "libraryId must be a valid UUID"})
			return jobs.Filter{}, false
		}
		filter.LibraryID = libraryID
	}
	limit, err := parsePositiveQueryInt(queryValues.Get("limit"), 0)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be a positive integer"})
		return jobs.Filter{}, false
	}
	filter.Limit = limit
	return filter, true
}

// libraryJobKey формирует дедуп-ключ операции библиотеки: одна библиотека
// не может параллельно импортироваться, удаляться и чиститься дважды.
func libraryJobKey(kind jobs.Kind, libraryID uuid.UUID) string {
	return string(kind) + ":" + libraryID.String()
}

// writeJobSubmitError мапит ошибки постановки задачи на HTTP-статусы.
func (s *Server) writeJobSubmitError(w http.ResponseWriter, err error, operation string) {
	if errors.Is(err, jobs.ErrJobAlreadyRunning) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	s.logger.Error(operation+" job submit failed", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{
		"error": "failed to " + operation,
	})
}

// writeCatalogError мапит ошибки каталога на HTTP-статусы:
// ValidationError → 400, рассинхрон схемы поискового индекса → 409,
// отсутствие библиотеки → 404, истёкший дедлайн запроса → 503,
// остальное → 500 с Error-логом.
func (s *Server) writeCatalogError(w http.ResponseWriter, err error, operation string) {
	var validationErr catalog.ValidationError
	if errors.As(err, &validationErr) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": validationErr.Error()})
		return
	}
	if errors.Is(err, search.ErrIndexSchemaMismatch) ||
		errors.Is(err, search.ErrIndexSchemaMismatchReadUsers) ||
		errors.Is(err, search.ErrIndexSchemaMismatchReadingStatus) ||
		errors.Is(err, search.ErrIndexSchemaMismatchComic) ||
		errors.Is(err, search.ErrComicIndexSchemaMismatch) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if errors.Is(err, catalog.ErrLibraryNotFound) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "library not found"})
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		// Дедлайн запроса (занятая импортом база, медленный диск): быстрый
		// 503 вместо вечного спиннера; клиент может повторить позже.
		s.logger.Warn(operation+" timed out", "error", err)
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "server is busy, try again later",
		})
		return
	}

	s.logger.Error(operation+" failed", "error", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{
		"error": "failed to " + operation,
	})
}

// decodeJSON декодирует тело запроса в destination: ограничение 1 MiB,
// запрет неизвестных полей и требование ровно одного JSON-объекта.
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

// logRequests логирует каждый HTTP-запрос методом/path/статусом/длительностью.
// Покрывает в том числе обычные GET-выборки, поэтому хендлеры их не логируют.
// Медленные запросы (дольше SlowRequestThreshold) логируются Warn'ом — по
// журналу сразу видно, какая операция тормозит и насколько; потоковые
// endpoint'ы (скачивание, обложки) из этого исключены — они легитимно
// длительные и ограничены собственными лимитами.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		startedAt := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		duration := time.Since(startedAt)
		// 5xx — первый случай, когда запрос логируется выше Debug:
		// обычно это уже обработанная хендлером ошибка, но важно видеть и
		// запросы, до хендлера не дошедшие.
		if recorder.status >= http.StatusInternalServerError {
			s.logger.Warn("HTTP request failed",
				"method", r.Method,
				"path", r.URL.Path,
				"status", recorder.status,
				"duration", duration,
			)
			return
		}
		if s.deps.SlowRequestThreshold > 0 &&
			duration >= s.deps.SlowRequestThreshold &&
			!streamingPaths[r.URL.Path] {
			s.logger.Warn("slow HTTP request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", recorder.status,
				"duration", duration,
				"threshold", s.deps.SlowRequestThreshold,
			)
			return
		}
		s.logger.Debug("HTTP request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", recorder.status,
			"duration", duration,
		)
	})
}

// statusRecorder перехватывает WriteHeader, чтобы middleware видели
// итоговый статус ответа. Write и WriteHeader без явного статуса
// (вызов Write до WriteHeader) оставляют дефолт 200 OK.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

// WriteHeader фиксирует статус ответа и пробрасывает его дальше.
func (recorder *statusRecorder) WriteHeader(status int) {
	recorder.status = status
	recorder.ResponseWriter.WriteHeader(status)
}

// Flush пробрасывает сброс буфера в нижележащий ResponseWriter: без него
// обёртка statusRecorder скрывала бы http.Flusher и ломала SSE-стриминг.
func (recorder *statusRecorder) Flush() {
	_ = http.NewResponseController(recorder.ResponseWriter).Flush()
}

// Unwrap позволяет http.ResponseController разворачивать обёртку.
func (recorder *statusRecorder) Unwrap() http.ResponseWriter {
	return recorder.ResponseWriter
}

// recoverPanics перехватывает паники хендлеров: логирует стек и возвращает
// клиенту 500 вместо обрыва соединения.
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

// writeJSON пишет JSON-ответ с заданным статусом. Ошибку Encode
// игнорируем: на этом этапе заголовки уже отправлены.
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
