package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/content"
	"bookcatalog/internal/convert"
	"bookcatalog/internal/covers"
	"bookcatalog/internal/i18n"
	"bookcatalog/internal/opds"
	"bookcatalog/internal/reading"
)

// registerOPDSRoutes регистрирует маршруты OPDS 1.2 (/opds) и OPDS 2.0
// (/opds/v2). Поддерево /opds* обслуживает отдельный ServeMux, обёрнутый
// в opdsAuth один раз на всё дерево. Выключенный OPDS отвечает 404 на всё
// поддерево /opds*.
func (s *Server) registerOPDSRoutes() {
	// Метод GET обязателен: бесметодный шаблон /opds/ конфликтует с GET /
	// (SPA fallback) по правилам специфичности ServeMux. GET покрывает и HEAD.
	if !s.deps.OPDSEnabled || s.deps.OPDS == nil {
		notFound := http.HandlerFunc(http.NotFound)
		s.mux.Handle("GET /opds", notFound)
		s.mux.Handle("GET /opds/", notFound)
		return
	}

	mux := http.NewServeMux()
	// Канонические корни версий — без завершающего слеша.
	mux.HandleFunc("GET /opds/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/opds", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /opds/v2/{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/opds/v2", http.StatusMovedPermanently)
	})
	// Бинарные ресурсы общие для OPDS 1.2 и 2.0.
	mux.HandleFunc("GET /opds/publications/{id}/cover", s.handleOPDSPublicationCover)
	mux.HandleFunc("GET /opds/files/{fileId}/{name...}", s.handleOPDSFile)
	// OpenSearch description есть только в OPDS 1.2.
	mux.HandleFunc("GET /opds/opensearch.xml", s.handleOPDSOpenSearch)

	s.registerOPDSVersion(mux, "/opds", false)
	s.registerOPDSVersion(mux, "/opds/v2", true)

	protected := s.opdsAuth(mux)
	s.mux.Handle("GET /opds", protected)
	s.mux.Handle("GET /opds/", protected)
}

// opdsUserIDKey — ключ контекста с UUID пользователя, которого положил opdsAuth.
type opdsUserIDKey struct{}

// opdsUserID возвращает UUID аутентифицированного OPDS-пользователя.
func opdsUserID(ctx context.Context) uuid.UUID {
	id, _ := ctx.Value(opdsUserIDKey{}).(uuid.UUID)
	return id
}

// opdsAuth закрывает всё поддерево /opds*: в open mode подставляет
// синтетического пользователя (Nil UUID), в закрытом режиме требует Basic
// Auth с именованным OPDS-паролем. Обычные сессии и основной пароль не
// принимаются. Неудачные попытки ограничиваются rate limit'ом.
func (s *Server) opdsAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.deps.Users == nil || s.authOpen() {
			ctx := context.WithValue(r.Context(), opdsUserIDKey{}, uuid.Nil)
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		login, password, ok := r.BasicAuth()
		if !ok {
			s.opdsUnauthorized(w, r)
			return
		}
		now := time.Now()
		key := loginRateKey(r, strings.ToLower(strings.TrimSpace(login)))
		if s.loginLimiter.blocked(key, now) {
			s.logger.Warn("OPDS auth rate limit exceeded", "login", login, "remote_addr", r.RemoteAddr)
			w.Header().Set("Retry-After", "60")
			http.Error(w, "too many authentication attempts, try again later", http.StatusTooManyRequests)
			return
		}
		user, err := s.deps.Users.AuthenticateOPDS(r.Context(), login, password)
		if err != nil {
			s.loginLimiter.fail(key, now)
			s.logger.Warn("OPDS authentication failed", "login", login, "remote_addr", r.RemoteAddr)
			s.opdsUnauthorized(w, r)
			return
		}
		s.loginLimiter.reset(key)
		ctx := context.WithValue(r.Context(), opdsUserIDKey{}, user.ID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) opdsUnauthorized(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("WWW-Authenticate", `Basic realm="Book Catalog OPDS", charset="UTF-8"`)
	http.Error(w, "authentication required", http.StatusUnauthorized)
}

// opdsBaseURL возвращает внешний базовый URL: настроенный PublicURL либо
// собранный из запроса (с учётом X-Forwarded-Proto за reverse proxy).
func (s *Server) opdsBaseURL(r *http.Request) string {
	if s.deps.PublicURL != "" {
		return strings.TrimRight(s.deps.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if forwarded := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); forwarded == "http" || forwarded == "https" {
		scheme = forwarded
	}
	host := r.Host
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

// opdsClientQuirk — поведение OPDS под конкретного клиента, выбираемое по
// подстроке User-Agent (нижний регистр). Таблица расширяемая: новый «кривой»
// клиент добавляется одной записью без изменения логики лент.
type opdsClientQuirk struct {
	name                    string
	userAgentSubstr         string
	navigationPagingEntries bool
}

// opdsClientQuirks — известные клиентские исключения. Специального механизма
// идентификации в OPDS нет, поэтому приходится опираться на HTTP User-Agent;
// Vary включает User-Agent, чтобы кэш не смешивал варианты ответа.
var opdsClientQuirks = []opdsClientQuirk{
	{name: "thorium", userAgentSubstr: "thorium", navigationPagingEntries: true},
}

func opdsClientNeedsNavigationPagingEntries(userAgent string) bool {
	ua := strings.ToLower(userAgent)
	for _, quirk := range opdsClientQuirks {
		if !quirk.navigationPagingEntries || quirk.userAgentSubstr == "" {
			continue
		}
		if strings.Contains(ua, strings.ToLower(quirk.userAgentSubstr)) {
			return true
		}
	}
	return false
}

func (s *Server) parseOPDSRequest(w http.ResponseWriter, r *http.Request) (opds.Request, bool) {
	values := r.URL.Query()
	page, err := parsePositiveQueryInt(values.Get("page"), 0)
	if err != nil {
		http.Error(w, "page must be a positive integer", http.StatusBadRequest)
		return opds.Request{}, false
	}
	pageSize, err := parsePositiveQueryInt(values.Get("pageSize"), 0)
	if err != nil {
		http.Error(w, "pageSize must be a positive integer", http.StatusBadRequest)
		return opds.Request{}, false
	}
	medium := catalog.ComicMedium(strings.ToLower(strings.TrimSpace(values.Get("medium"))))
	if medium != "" && medium != catalog.ComicMediumComic && medium != catalog.ComicMediumManga {
		http.Error(w, "medium must be \"comic\" or \"manga\"", http.StatusBadRequest)
		return opds.Request{}, false
	}
	language, _ := i18n.Negotiate(r.Header.Get("Accept-Language"))
	return opds.Request{
		BaseURL:                 s.opdsBaseURL(r),
		Language:                language,
		Page:                    page,
		PageSize:                pageSize,
		Format:                  strings.TrimSpace(values.Get("format")),
		Sort:                    strings.TrimSpace(values.Get("sort")),
		NavigationPagingEntries: opdsClientNeedsNavigationPagingEntries(r.UserAgent()),
		Medium:                  medium,
	}, true
}

func (s *Server) setOPDSCacheHeaders(w http.ResponseWriter, r *http.Request, public bool) {
	w.Header().Set("Vary", "Authorization, Accept-Language, User-Agent")
	if !s.authOpen() || !public {
		w.Header().Set("Cache-Control", "private, no-store")
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=60")
}

func (s *Server) opdsResponsePublic(public bool) bool {
	return public && s.authOpen()
}

// matchesOPDSETag проверяет If-None-Match слабым сравнением (RFC 9110):
// список тегов, W/-префикс и *.
func matchesOPDSETag(header, etag string) bool {
	if header == "" {
		return false
	}
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" {
			return true
		}
		candidate = strings.TrimPrefix(candidate, "W/")
		if candidate == etag {
			return true
		}
	}
	return false
}

// writeOPDSConditional выставляет ETag/Last-Modified для публичных ответов и
// отвечает 304 при совпадении условных заголовков. Приватные ответы
// (private, no-store) валидаторов не получают. Возвращает true, если 304 уже
// записан и тело отдавать не нужно.
func (s *Server) writeOPDSConditional(
	w http.ResponseWriter,
	r *http.Request,
	data []byte,
	public bool,
	lastModified time.Time,
) bool {
	if !s.opdsResponsePublic(public) {
		return false
	}
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", etag)
	hasLastModified := !lastModified.IsZero() && lastModified.After(time.Unix(0, 0))
	if hasLastModified {
		lastModified = lastModified.UTC().Truncate(time.Second)
		w.Header().Set("Last-Modified", lastModified.Format(http.TimeFormat))
	}
	if matchesOPDSETag(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	if r.Header.Get("If-None-Match") == "" && hasLastModified {
		if raw := r.Header.Get("If-Modified-Since"); raw != "" {
			if since, err := http.ParseTime(raw); err == nil && !lastModified.After(since) {
				w.WriteHeader(http.StatusNotModified)
				return true
			}
		}
	}
	return false
}

func (s *Server) writeOPDSError(w http.ResponseWriter, r *http.Request, err error, operation string) {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return
	case errors.Is(err, opds.ErrNotFound), errors.Is(err, catalog.ErrLibraryNotFound):
		http.Error(w, "not found", http.StatusNotFound)
	case errors.As(err, new(catalog.ValidationError)), errors.As(err, new(reading.ValidationError)):
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		s.logger.Error(operation+" failed", "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}
}

// opdsFeedFunc — метод opds.Service, строящий ленту для пользователя.
type opdsFeedFunc func(r *http.Request, userID uuid.UUID, request opds.Request) (opds.Feed, error)

// opdsFeedOptions — параметры маршрута ленты.
type opdsFeedOptions struct {
	// private — персональная лента: Cache-Control: private, no-store без ETag.
	private bool
}

// publicOPDSFeed адаптирует публичный метод opds.Service (без userID) под opdsFeedFunc.
func publicOPDSFeed(fn func(context.Context, opds.Request) (opds.Feed, error)) opdsFeedFunc {
	return func(r *http.Request, _ uuid.UUID, request opds.Request) (opds.Feed, error) {
		return fn(r.Context(), request)
	}
}

// personalOPDSFeed адаптирует персональный метод opds.Service под opdsFeedFunc.
func personalOPDSFeed(fn func(context.Context, uuid.UUID, opds.Request) (opds.Feed, error)) opdsFeedFunc {
	return func(r *http.Request, userID uuid.UUID, request opds.Request) (opds.Feed, error) {
		return fn(r.Context(), userID, request)
	}
}

// registerOPDSVersion регистрирует зеркальные маршруты OPDS 1.2 (base=/opds)
// и OPDS 2.0 (base=/opds/v2). Специфичные для 1.2 ресурсы (OpenSearch,
// обложки, файлы) регистрируются отдельно в registerOPDSRoutes.
func (s *Server) registerOPDSVersion(mux *http.ServeMux, base string, v2 bool) {
	public := opdsFeedOptions{}
	private := opdsFeedOptions{private: true}

	feed := func(path string, opts opdsFeedOptions, build opdsFeedFunc) {
		mux.HandleFunc("GET "+base+path, func(w http.ResponseWriter, r *http.Request) {
			s.serveOPDSFeed(w, r, v2, opts, build)
		})
	}
	uuidFeed := func(path, errMsg string, opts opdsFeedOptions, build func(id uuid.UUID) opdsFeedFunc) {
		mux.HandleFunc("GET "+base+path, func(w http.ResponseWriter, r *http.Request) {
			id, err := uuid.Parse(r.PathValue("id"))
			if err != nil {
				http.Error(w, errMsg, http.StatusBadRequest)
				return
			}
			s.serveOPDSFeed(w, r, v2, opts, build(id))
		})
	}

	feed("", public, publicOPDSFeed(s.deps.OPDS.Root))
	feed("/libraries", public, publicOPDSFeed(s.deps.OPDS.Libraries))
	uuidFeed("/libraries/{id}", "invalid library id", public, func(id uuid.UUID) opdsFeedFunc {
		return func(r *http.Request, _ uuid.UUID, req opds.Request) (opds.Feed, error) {
			return s.deps.OPDS.LibraryFeed(r.Context(), id, req)
		}
	})
	feed("/new", public, publicOPDSFeed(s.deps.OPDS.NewFeed))
	feed("/titles", public, publicOPDSFeed(s.deps.OPDS.TitlesFeed))
	feed("/authors", public, publicOPDSFeed(s.deps.OPDS.Authors))
	uuidFeed("/authors/{id}", "invalid author id", public, func(id uuid.UUID) opdsFeedFunc {
		return func(r *http.Request, _ uuid.UUID, req opds.Request) (opds.Feed, error) {
			return s.deps.OPDS.AuthorFeed(r.Context(), id, req)
		}
	})
	feed("/series", public, publicOPDSFeed(s.deps.OPDS.Series))
	feed("/series/{key}", public, func(r *http.Request, _ uuid.UUID, req opds.Request) (opds.Feed, error) {
		return s.deps.OPDS.SeriesFeed(r.Context(), r.PathValue("key"), req)
	})
	feed("/genres", public, publicOPDSFeed(s.deps.OPDS.Genres))
	feed("/genres/{id}", public, func(r *http.Request, _ uuid.UUID, req opds.Request) (opds.Feed, error) {
		return s.deps.OPDS.GenreFeed(r.Context(), r.PathValue("id"), req)
	})
	feed("/search", public, func(r *http.Request, _ uuid.UUID, req opds.Request) (opds.Feed, error) {
		return s.deps.OPDS.Search(r.Context(), parseOPDSSearchQuery(r, v2), req)
	})
	if s.deps.Comics != nil {
		comicFeed := func(path string, build func(r *http.Request, req opds.Request) (opds.Feed, error)) {
			feed(path, public, func(r *http.Request, _ uuid.UUID, req opds.Request) (opds.Feed, error) {
				req.Kind = catalog.LibraryKindComics
				return build(r, req)
			})
		}
		comicFeed("/comics", func(r *http.Request, req opds.Request) (opds.Feed, error) {
			return s.deps.OPDS.ComicRoot(r.Context(), req)
		})
		comicFeed("/comics/new", func(r *http.Request, req opds.Request) (opds.Feed, error) {
			return s.deps.OPDS.NewFeed(r.Context(), req)
		})
		comicFeed("/comics/titles", func(r *http.Request, req opds.Request) (opds.Feed, error) {
			return s.deps.OPDS.TitlesFeed(r.Context(), req)
		})
		comicFeed("/comics/series", func(r *http.Request, req opds.Request) (opds.Feed, error) {
			return s.deps.OPDS.ComicSeriesList(r.Context(), req)
		})
		feed("/comics/series/{id}", public, func(r *http.Request, _ uuid.UUID, req opds.Request) (opds.Feed, error) {
			id, err := uuid.Parse(r.PathValue("id"))
			if err != nil {
				return opds.Feed{}, opds.ErrNotFound
			}
			return s.deps.OPDS.ComicSeriesFeed(r.Context(), id, req)
		})
	}
	mux.HandleFunc("GET "+base+"/publications/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.serveOPDSPublication(w, r, v2)
	})

	feed("/me", private, personalOPDSFeed(s.deps.OPDS.PersonalRoot))
	feed("/me/reading", private, personalOPDSFeed(s.deps.OPDS.ReadingFeed))
	feed("/me/statuses/{status}", private, func(r *http.Request, userID uuid.UUID, req opds.Request) (opds.Feed, error) {
		return s.deps.OPDS.StatusFeed(r.Context(), userID, r.PathValue("status"), req)
	})
	feed("/me/shelves", private, personalOPDSFeed(s.deps.OPDS.ShelvesFeed))
	uuidFeed("/me/shelves/{id}", "invalid shelf id", private, func(id uuid.UUID) opdsFeedFunc {
		return func(r *http.Request, userID uuid.UUID, req opds.Request) (opds.Feed, error) {
			return s.deps.OPDS.ShelfFeed(r.Context(), userID, id, req)
		}
	})
	feed("/me/smart-lists", private, personalOPDSFeed(s.deps.OPDS.SmartListsFeed))
	uuidFeed("/me/smart-lists/{id}", "invalid smart list id", private, func(id uuid.UUID) opdsFeedFunc {
		return func(r *http.Request, userID uuid.UUID, req opds.Request) (opds.Feed, error) {
			return s.deps.OPDS.SmartListFeed(r.Context(), userID, id, req)
		}
	})
}

// parseOPDSSearchQuery собирает расширенный поисковый запрос. В OPDS 1.2
// основной параметр — q (алиас query из OpenSearch-шаблона), в OPDS 2.0 —
// query по спецификации (алиас q).
func parseOPDSSearchQuery(r *http.Request, v2 bool) opds.SearchQuery {
	values := r.URL.Query()
	primary, alias := "q", "query"
	if v2 {
		primary, alias = "query", "q"
	}
	q := strings.TrimSpace(values.Get(primary))
	if q == "" {
		q = strings.TrimSpace(values.Get(alias))
	}
	return opds.SearchQuery{
		Q:           q,
		Title:       strings.TrimSpace(values.Get("title")),
		Author:      strings.TrimSpace(values.Get("author")),
		Contributor: strings.TrimSpace(values.Get("contributor")),
		ISBN:        strings.TrimSpace(values.Get("isbn")),
	}
}

func (s *Server) serveOPDSFeed(w http.ResponseWriter, r *http.Request, v2 bool, opts opdsFeedOptions, build opdsFeedFunc) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	request.V2 = v2
	feed, err := build(r, opdsUserID(r.Context()), request)
	s.writeOPDSFeedCache(w, r, feed, err, !opts.private, v2)
}

func (s *Server) writeOPDSFeedCache(w http.ResponseWriter, r *http.Request, feed opds.Feed, err error, public, v2 bool) {
	if err != nil {
		s.writeOPDSError(w, r, err, "build OPDS feed")
		return
	}
	var data []byte
	mediaType := opds.MediaTypeAcquisition
	if v2 {
		data, err = opds.RenderJSONFeed(feed)
		mediaType = opds.MediaTypeOPDS2Feed
	} else {
		data, err = opds.RenderFeed(feed)
		if feed.Kind == opds.FeedKindNavigation {
			mediaType = opds.MediaTypeNavigation
		}
	}
	if err != nil {
		s.writeOPDSError(w, r, err, "render OPDS feed")
		return
	}
	s.setOPDSCacheHeaders(w, r, public)
	if s.writeOPDSConditional(w, r, data, public, feed.Updated) {
		return
	}
	w.Header().Set("Content-Type", mediaType+"; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

// serveOPDSPublication отдаёт полную запись публикации: Atom entry в OPDS 1.2
// или Readium Web Publication Manifest в OPDS 2.0.
func (s *Server) serveOPDSPublication(w http.ResponseWriter, r *http.Request, v2 bool) {
	publicationID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid publication id", http.StatusBadRequest)
		return
	}
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	request.V2 = v2
	entry, err := s.deps.OPDS.PublicationEntry(r.Context(), publicationID, request)
	if err != nil {
		s.writeOPDSError(w, r, err, "build OPDS publication")
		return
	}
	render := opds.RenderEntry
	mediaType := opds.MediaTypeEntry
	if v2 {
		render = opds.RenderJSONPublication
		mediaType = opds.MediaTypeOPDS2Publication
	}
	data, err := render(entry)
	if err != nil {
		s.writeOPDSError(w, r, err, "render OPDS publication")
		return
	}
	s.setOPDSCacheHeaders(w, r, true)
	if s.writeOPDSConditional(w, r, data, true, entry.Updated) {
		return
	}
	w.Header().Set("Content-Type", mediaType+"; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func (s *Server) handleOPDSOpenSearch(w http.ResponseWriter, r *http.Request) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	description := s.deps.OPDS.OpenSearch(request)
	data := opds.RenderOpenSearch(description.ShortName, description.Description, description.Template)
	s.setOPDSCacheHeaders(w, r, true)
	if s.writeOPDSConditional(w, r, data, true, time.Time{}) {
		return
	}
	w.Header().Set("Content-Type", opds.MediaTypeOpenSearch+"; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func (s *Server) handleOPDSPublicationCover(w http.ResponseWriter, r *http.Request) {
	publicationID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid publication id", http.StatusBadRequest)
		return
	}
	fileID, err := s.deps.OPDS.PublicationFileID(r.Context(), publicationID)
	if err != nil {
		s.writeOPDSError(w, r, err, "resolve OPDS cover publication")
		return
	}
	cover, err := s.deps.Covers.Cover(r.Context(), fileID)
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return
		case errors.Is(err, covers.ErrNotFound), errors.Is(err, catalog.ErrMediaFileNotFound):
			http.Error(w, "cover not found", http.StatusNotFound)
		case errors.Is(err, content.ErrFileUnavailable):
			http.Error(w, err.Error(), http.StatusGone)
		default:
			s.writeCatalogError(w, err, "load OPDS cover")
		}
		return
	}
	s.setOPDSCacheHeaders(w, r, true)
	w.Header().Set("Content-Type", cover.ContentType)
	http.ServeContent(w, r, "cover", time.Time{}, bytes.NewReader(cover.Data))
}

func (s *Server) handleOPDSFile(w http.ResponseWriter, r *http.Request) {
	fileID, err := uuid.Parse(r.PathValue("fileId"))
	if err != nil {
		http.Error(w, "invalid file id", http.StatusBadRequest)
		return
	}
	convertTo := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("convert")))
	if convertTo != "" && convertTo != "fb2" {
		http.Error(w, "convert currently supports only \"fb2\"", http.StatusBadRequest)
		return
	}
	capture := wrapFileDigestCapture(w, r)
	w = capture
	defer s.recordCapturedFileDigest(capture, fileID, convertTo)

	file, err := s.deps.Content.OpenFile(r.Context(), fileID, "")
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return
		case errors.Is(err, catalog.ErrMediaFileNotFound):
			http.Error(w, "media file not found", http.StatusNotFound)
		case errors.Is(err, content.ErrFileUnavailable):
			http.Error(w, err.Error(), http.StatusGone)
		default:
			s.writeCatalogError(w, err, "open OPDS publication file")
		}
		return
	}
	defer file.Reader.Close()

	if convertTo == "fb2" {
		s.serveOPDSConvertedFB2(w, r, fileID, file)
		return
	}
	s.setOPDSCacheHeaders(w, r, true)
	filename := opds.SanitizeFilename(file.Name)
	w.Header().Set("Content-Type", opds.FormatMIME(file.Format))
	w.Header().Set("Content-Disposition", opds.ContentDisposition(filename))
	if file.Hash != "" {
		w.Header().Set("X-Content-Hash", file.Hash)
	}
	if file.Seeker != nil {
		http.ServeContent(w, r, filename, file.ModTime, file.Seeker)
		return
	}
	if file.Size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(file.Size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, file.Reader); err != nil {
		s.logger.Error("stream OPDS publication file", "file_id", fileID, "error", err)
	}
}

func (s *Server) serveOPDSConvertedFB2(w http.ResponseWriter, r *http.Request, fileID uuid.UUID, file content.File) {
	data, err := io.ReadAll(io.LimitReader(file.Reader, convert.MaxInputBytes+1))
	if err != nil {
		s.writeCatalogError(w, err, "read OPDS file for conversion")
		return
	}
	if len(data) > convert.MaxInputBytes {
		http.Error(w, "file is too large to convert", http.StatusRequestEntityTooLarge)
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
		http.Error(w, "convert=fb2 supports only txt and md files", http.StatusBadRequest)
		return
	}
	if err != nil {
		s.writeCatalogError(w, err, "convert OPDS publication file")
		return
	}
	name := strings.TrimSuffix(opds.SanitizeFilename(file.Name), pathExtOf(file.Name)) + ".fb2"
	s.setOPDSCacheHeaders(w, r, true)
	w.Header().Set("Content-Type", opds.FormatMIME("fb2"))
	w.Header().Set("Content-Disposition", opds.ContentDisposition(name))
	w.Header().Set("Content-Length", strconv.Itoa(len(book)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := w.Write(book); err != nil {
		s.logger.Error("stream converted OPDS publication file", "file_id", fileID, "error", err)
	}
}

func pathExtOf(name string) string {
	index := strings.LastIndex(name, ".")
	if index <= 0 {
		return ""
	}
	return name[index:]
}
