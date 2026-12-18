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

// registerOPDSRoutes регистрирует OPDS 1.2 маршруты. Выключенный OPDS
// отвечает 404 на всё поддерево /opds*.
func (s *Server) registerOPDSRoutes() {
	if !s.deps.OPDSEnabled {
		notFound := func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}
		s.mux.HandleFunc("/opds", notFound)
		s.mux.HandleFunc("/opds/", notFound)
		return
	}
	s.mux.HandleFunc("GET /opds", s.opdsAuth(s.handleOPDSRoot))
	s.mux.HandleFunc("GET /opds/opensearch.xml", s.opdsAuth(s.handleOPDSOpenSearch))
	s.mux.HandleFunc("GET /opds/libraries", s.opdsAuth(s.handleOPDSLibraries))
	s.mux.HandleFunc("GET /opds/libraries/{id}", s.opdsAuth(s.handleOPDSLibrary))
	s.mux.HandleFunc("GET /opds/new", s.opdsAuth(s.handleOPDSNew))
	s.mux.HandleFunc("GET /opds/titles", s.opdsAuth(s.handleOPDSTitles))
	s.mux.HandleFunc("GET /opds/authors", s.opdsAuth(s.handleOPDSAuthors))
	s.mux.HandleFunc("GET /opds/authors/{id}", s.opdsAuth(s.handleOPDSAuthor))
	s.mux.HandleFunc("GET /opds/series", s.opdsAuth(s.handleOPDSSeries))
	s.mux.HandleFunc("GET /opds/series/{key}", s.opdsAuth(s.handleOPDSSeriesFeed))
	s.mux.HandleFunc("GET /opds/genres", s.opdsAuth(s.handleOPDSGenres))
	s.mux.HandleFunc("GET /opds/genres/{id}", s.opdsAuth(s.handleOPDSGenre))
	s.mux.HandleFunc("GET /opds/search", s.opdsAuth(s.handleOPDSSearch))
	s.mux.HandleFunc("GET /opds/publications/{id}", s.opdsAuth(s.handleOPDSPublication))
	s.mux.HandleFunc("GET /opds/publications/{id}/cover", s.opdsAuth(s.handleOPDSPublicationCover))
	s.mux.HandleFunc("GET /opds/files/{fileId}/{name...}", s.opdsAuth(s.handleOPDSFile))
	s.mux.HandleFunc("GET /opds/me", s.opdsAuth(s.handleOPDSPersonalRoot))
	s.mux.HandleFunc("GET /opds/me/reading", s.opdsAuth(s.handleOPDSReading))
	s.mux.HandleFunc("GET /opds/me/statuses/{status}", s.opdsAuth(s.handleOPDSStatus))
	s.mux.HandleFunc("GET /opds/me/shelves", s.opdsAuth(s.handleOPDSShelves))
	s.mux.HandleFunc("GET /opds/me/shelves/{id}", s.opdsAuth(s.handleOPDSShelf))
	s.mux.HandleFunc("GET /opds/me/smart-lists", s.opdsAuth(s.handleOPDSSmartLists))
	s.mux.HandleFunc("GET /opds/me/smart-lists/{id}", s.opdsAuth(s.handleOPDSSmartList))
}

type opdsHandler func(w http.ResponseWriter, r *http.Request, user opdsUser)

// opdsUser — минимальная информация о пользователе для OPDS-хендлеров.
type opdsUser struct {
	ID uuid.UUID
}

// opdsAuth закрывает всё поддерево /opds*: в open mode подставляет
// синтетического пользователя (Nil UUID), в закрытом режиме требует Basic
// Auth с именованным OPDS-паролем. Обычные сессии и основной пароль не
// принимаются. Неудачные попытки ограничиваются rate limit'ом.
func (s *Server) opdsAuth(next opdsHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.deps.OPDSEnabled {
			http.NotFound(w, r)
			return
		}
		if s.deps.Users == nil || s.authOpen() {
			next(w, r, opdsUser{ID: uuid.Nil})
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
		next(w, r, opdsUser{ID: user.ID})
	}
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
	language, _ := i18n.Negotiate(r.Header.Get("Accept-Language"))
	return opds.Request{
		BaseURL:                 s.opdsBaseURL(r),
		Language:                language,
		Page:                    page,
		PageSize:                pageSize,
		Format:                  strings.TrimSpace(values.Get("format")),
		Sort:                    strings.TrimSpace(values.Get("sort")),
		NavigationPagingEntries: opdsClientNeedsNavigationPagingEntries(r.UserAgent()),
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

func (s *Server) writeOPDSFeed(w http.ResponseWriter, r *http.Request, feed opds.Feed, err error) {
	s.writeOPDSFeedCache(w, r, feed, err, true)
}

func (s *Server) writeOPDSFeedPrivate(w http.ResponseWriter, r *http.Request, feed opds.Feed, err error) {
	s.writeOPDSFeedCache(w, r, feed, err, false)
}

func (s *Server) writeOPDSFeedCache(w http.ResponseWriter, r *http.Request, feed opds.Feed, err error, public bool) {
	if err != nil {
		s.writeOPDSError(w, r, err, "build OPDS feed")
		return
	}
	data, err := opds.RenderFeed(feed)
	if err != nil {
		s.writeOPDSError(w, r, err, "render OPDS feed")
		return
	}
	mediaType := opds.MediaTypeAcquisition
	if feed.Kind == opds.FeedKindNavigation {
		mediaType = opds.MediaTypeNavigation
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

func (s *Server) handleOPDSRoot(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.Root(r.Context(), request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSLibraries(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.Libraries(r.Context(), request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSLibrary(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	libraryID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid library id", http.StatusBadRequest)
		return
	}
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.LibraryFeed(r.Context(), libraryID, request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSNew(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.NewFeed(r.Context(), request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSTitles(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.TitlesFeed(r.Context(), request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSAuthors(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.Authors(r.Context(), request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSAuthor(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	authorID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid author id", http.StatusBadRequest)
		return
	}
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.AuthorFeed(r.Context(), authorID, request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSSeries(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.Series(r.Context(), request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSSeriesFeed(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.SeriesFeed(r.Context(), r.PathValue("key"), request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSGenres(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.Genres(r.Context(), request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSGenre(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.GenreFeed(r.Context(), r.PathValue("id"), request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSSearch(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	values := r.URL.Query()
	searchQuery := opds.SearchQuery{
		Q:           strings.TrimSpace(values.Get("q")),
		Title:       strings.TrimSpace(values.Get("title")),
		Author:      strings.TrimSpace(values.Get("author")),
		Contributor: strings.TrimSpace(values.Get("contributor")),
		ISBN:        strings.TrimSpace(values.Get("isbn")),
	}
	if searchQuery.Q == "" {
		searchQuery.Q = strings.TrimSpace(values.Get("query"))
	}
	feed, err := s.deps.OPDS.Search(r.Context(), searchQuery, request)
	s.writeOPDSFeed(w, r, feed, err)
}

func (s *Server) handleOPDSPersonalRoot(w http.ResponseWriter, r *http.Request, user opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.PersonalRoot(r.Context(), user.ID, request)
	s.writeOPDSFeedPrivate(w, r, feed, err)
}

func (s *Server) handleOPDSReading(w http.ResponseWriter, r *http.Request, user opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.ReadingFeed(r.Context(), user.ID, request)
	s.writeOPDSFeedPrivate(w, r, feed, err)
}

func (s *Server) handleOPDSStatus(w http.ResponseWriter, r *http.Request, user opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.StatusFeed(r.Context(), user.ID, r.PathValue("status"), request)
	s.writeOPDSFeedPrivate(w, r, feed, err)
}

func (s *Server) handleOPDSShelves(w http.ResponseWriter, r *http.Request, user opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.ShelvesFeed(r.Context(), user.ID, request)
	s.writeOPDSFeedPrivate(w, r, feed, err)
}

func (s *Server) handleOPDSShelf(w http.ResponseWriter, r *http.Request, user opdsUser) {
	shelfID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid shelf id", http.StatusBadRequest)
		return
	}
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.ShelfFeed(r.Context(), user.ID, shelfID, request)
	s.writeOPDSFeedPrivate(w, r, feed, err)
}

func (s *Server) handleOPDSSmartLists(w http.ResponseWriter, r *http.Request, user opdsUser) {
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.SmartListsFeed(r.Context(), user.ID, request)
	s.writeOPDSFeedPrivate(w, r, feed, err)
}

func (s *Server) handleOPDSSmartList(w http.ResponseWriter, r *http.Request, user opdsUser) {
	listID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid smart list id", http.StatusBadRequest)
		return
	}
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	feed, err := s.deps.OPDS.SmartListFeed(r.Context(), user.ID, listID, request)
	s.writeOPDSFeedPrivate(w, r, feed, err)
}

func (s *Server) handleOPDSOpenSearch(w http.ResponseWriter, r *http.Request, _ opdsUser) {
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

func (s *Server) handleOPDSPublication(w http.ResponseWriter, r *http.Request, _ opdsUser) {
	publicationID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid publication id", http.StatusBadRequest)
		return
	}
	request, ok := s.parseOPDSRequest(w, r)
	if !ok {
		return
	}
	entry, err := s.deps.OPDS.PublicationEntry(r.Context(), publicationID, request)
	if err != nil {
		s.writeOPDSError(w, r, err, "build OPDS entry")
		return
	}
	data, err := opds.RenderEntry(entry)
	if err != nil {
		s.writeOPDSError(w, r, err, "render OPDS entry")
		return
	}
	s.setOPDSCacheHeaders(w, r, true)
	if s.writeOPDSConditional(w, r, data, true, entry.Updated) {
		return
	}
	w.Header().Set("Content-Type", opds.MediaTypeEntry+"; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func (s *Server) handleOPDSPublicationCover(w http.ResponseWriter, r *http.Request, _ opdsUser) {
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

func (s *Server) handleOPDSFile(w http.ResponseWriter, r *http.Request, _ opdsUser) {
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
