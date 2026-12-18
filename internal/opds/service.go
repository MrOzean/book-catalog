package opds

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/genres"
	"bookcatalog/internal/i18n"
)

// DefaultPageSize и MaxPageSize ограничивают размер страницы OPDS-лент.
const (
	DefaultPageSize = 50
	MaxPageSize     = 100
)

// opdsStaticUpdated — стабильная метка для лент/записей без собственной даты
// изменения: тело публичной ленты не должно меняться от запроса к запросу,
// иначе ETag/кэширование бесполезны.
var opdsStaticUpdated = time.Unix(0, 0).UTC()

// latestUpdated возвращает самую позднюю дату среди записей (или стабильную
// эпоху, если записей с датой нет).
func latestUpdated(entries []Entry) time.Time {
	var latest time.Time
	for _, entry := range entries {
		if entry.Updated.After(latest) {
			latest = entry.Updated
		}
	}
	if latest.IsZero() {
		return opdsStaticUpdated
	}
	return latest.UTC()
}

// applyFeedResult стабилизирует updated ленты по её записям и переносит
// total из результата поиска, если он известен (Bleve-пути).
func applyFeedResult(feed *Feed, result catalog.PublicationPage) {
	feed.Updated = latestUpdated(feed.Entries)
	if result.Total != nil {
		total := *result.Total
		feed.TotalResults = &total
	}
}

func normalizeSearchQuery(query SearchQuery) SearchQuery {
	return SearchQuery{
		Q:           strings.TrimSpace(query.Q),
		Title:       strings.TrimSpace(query.Title),
		Author:      strings.TrimSpace(query.Author),
		Contributor: strings.TrimSpace(query.Contributor),
		ISBN:        strings.TrimSpace(query.ISBN),
	}
}

func (query SearchQuery) values() url.Values {
	values := url.Values{}
	if query.Q != "" {
		values.Set("q", query.Q)
	}
	if query.Title != "" {
		values.Set("title", query.Title)
	}
	if query.Author != "" {
		values.Set("author", query.Author)
	}
	if query.Contributor != "" {
		values.Set("contributor", query.Contributor)
	}
	if query.ISBN != "" {
		values.Set("isbn", query.ISBN)
	}
	return values
}

// LibraryStore — чтение библиотек для навигации OPDS.
type LibraryStore interface {
	List(ctx context.Context) ([]catalog.Library, error)
	Get(ctx context.Context, id uuid.UUID) (catalog.Library, error)
}

// PublicationStore — чтение активного каталога и фасетов для OPDS.
type PublicationStore interface {
	GetPublication(ctx context.Context, id uuid.UUID) (catalog.Publication, error)
	ListPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
	ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error)
	ListAuthorFacets(ctx context.Context, libraryID uuid.UUID, offset, limit int) ([]catalog.AuthorFacet, bool, error)
	GetAuthorFacet(ctx context.Context, id uuid.UUID) (catalog.AuthorFacet, error)
	ListSeriesFacets(ctx context.Context, libraryID uuid.UUID, offset, limit int) ([]catalog.SeriesFacet, bool, error)
	GetSeriesFacet(ctx context.Context, sortName string) (catalog.SeriesFacet, error)
	ListGenreFacets(ctx context.Context, libraryID uuid.UUID, offset, limit int) ([]catalog.GenreFacet, bool, error)
}

// Searcher — полнотекстовый поиск каталога.
type Searcher interface {
	Search(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
}

// GenreStore — справочник жанров для локализованных названий.
type GenreStore interface {
	GetDictionary(ctx context.Context) (genres.Dictionary, error)
}

// Options — настройки сервиса OPDS.
type Options struct {
	// BaseURL — внешний адрес сервера; пустой означает использование
	// BaseURL из запроса.
	BaseURL         string
	DefaultLanguage string
	Now             func() time.Time
}

// Service строит OPDS-ленты и записи поверх каталога.
type Service struct {
	libraries    LibraryStore
	publications PublicationStore
	search       Searcher
	genres       GenreStore
	reading      ReadingStore
	baseURL      string
	defaultLang  i18n.Lang
	now          func() time.Time
}

// SetReading подключает персональные ленты чтения (прогресс, статусы, полки,
// умные списки). Без него персональные маршруты не добавляются в корень.
func (s *Service) SetReading(readingStore ReadingStore) {
	s.reading = readingStore
}

// NewService создаёт сервис OPDS.
func NewService(
	libraries LibraryStore,
	publications PublicationStore,
	search Searcher,
	genreStore GenreStore,
	options Options,
) *Service {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	defaultLang, ok := i18n.Parse(options.DefaultLanguage)
	if !ok {
		defaultLang = i18n.Default
	}
	return &Service{
		libraries:    libraries,
		publications: publications,
		search:       search,
		genres:       genreStore,
		baseURL:      strings.TrimRight(strings.TrimSpace(options.BaseURL), "/"),
		defaultLang:  defaultLang,
		now:          now,
	}
}

func (s *Service) language(requested i18n.Lang) i18n.Lang {
	return i18n.Resolve(requested, s.defaultLang)
}

func (s *Service) base(request Request) string {
	if request.BaseURL != "" {
		return strings.TrimRight(request.BaseURL, "/")
	}
	return s.baseURL
}

func normalizePaging(page, pageSize int) (int, int, error) {
	if page == 0 {
		page = 1
	}
	if page < 1 {
		return 0, 0, catalog.ValidationError("page must be greater than or equal to 1")
	}
	if pageSize == 0 {
		pageSize = DefaultPageSize
	}
	if pageSize < 1 || pageSize > MaxPageSize {
		return 0, 0, catalog.ValidationError(fmt.Sprintf("pageSize must be between 1 and %d", MaxPageSize))
	}
	return page, pageSize, nil
}

func feedID(base, path string) string {
	return "urn:uuid:" + uuid.NewSHA1(uuid.NameSpaceURL, []byte(base+path)).String()
}

func (s *Service) newFeed(base, path, title string, kind FeedKind, request Request, updated time.Time) Feed {
	selfHref := base + path
	return Feed{
		ID:      feedID(base, path),
		Title:   title,
		Updated: updated.UTC(),
		Kind:    kind,
		Links: []Link{
			{Rel: RelSelf, Href: selfHref, Type: feedMediaType(kind)},
			{Rel: RelStart, Href: base + "/opds", Type: MediaTypeNavigation},
			{Rel: RelUp, Href: base + "/opds", Type: MediaTypeNavigation},
		},
	}
}

func feedMediaType(kind FeedKind) string {
	if kind == FeedKindNavigation {
		return MediaTypeNavigation
	}
	return MediaTypeAcquisition
}

// listPublications получает страницу публикаций через поисковый сервис —
// так же, как каталог UI: default browse (новинки, библиотека) уходит в
// SQLite keyset-путь search.Service, фильтрованные ленты (автор, серия,
// жанр) и поиск — в Bleve; карточки по ID гидрируются из SQLite внутри
// search.Service.
func (s *Service) listPublications(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	if s.search != nil {
		return s.search.Search(ctx, query)
	}
	return s.publications.ListPublications(ctx, query)
}

func pageHref(base, path string, page, pageSize int, extra url.Values) string {
	values := url.Values{}
	for key, items := range extra {
		for _, item := range items {
			values.Add(key, item)
		}
	}
	values.Set("page", strconv.Itoa(page))
	values.Set("pageSize", strconv.Itoa(pageSize))
	return base + path + "?" + values.Encode()
}

func facetQuery(format, sort string, fixed url.Values) url.Values {
	values := url.Values{}
	for key, items := range fixed {
		for _, item := range items {
			values.Add(key, item)
		}
	}
	if format != "" {
		values.Set("format", format)
	}
	if sort != "" {
		values.Set("sort", sort)
	}
	return values
}

func normalizeFacetOptions(request Request) (format, sort string, err error) {
	format = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(request.Format)), ".")
	switch format {
	case "", "fb2", "epub", "txt", "md":
	default:
		return "", "", catalog.ValidationError("format facet must be fb2, epub, txt or md")
	}
	sort = strings.ToLower(strings.TrimSpace(request.Sort))
	switch sort {
	case "", "new", "title":
	default:
		return "", "", catalog.ValidationError("sort facet must be new or title")
	}
	return format, sort, nil
}

func applyFacetQuery(query *catalog.PublicationQuery, format, sort, defaultSort string) {
	if format != "" {
		query.Formats = []string{format}
	}
	effectiveSort := sort
	if effectiveSort == "" {
		effectiveSort = defaultSort
	}
	switch effectiveSort {
	case "new":
		query.Sort = catalog.PublicationSortCreatedAt
		query.Order = catalog.SortOrderDescending
	case "title":
		query.Sort = catalog.PublicationSortTitle
		query.Order = catalog.SortOrderAscending
	}
}

// addFacets добавляет в acquisition-ленту ссылки facets формата и сортировки.
func (s *Service) addFacets(feed *Feed, base, path string, fixed url.Values, format, sort string, withSort bool, lang i18n.Lang) {
	formatGroup := i18n.Text(lang, i18n.MsgFormat)
	hrefFor := func(f, so string) string {
		values := facetQuery(f, so, fixed)
		if len(values) == 0 {
			return base + path
		}
		return base + path + "?" + values.Encode()
	}
	formats := []struct {
		value string
		title string
	}{
		{"", i18n.Text(lang, i18n.MsgAllFormats)},
		{"fb2", "FB2"},
		{"epub", "EPUB"},
		{"txt", "TXT"},
		{"md", "Markdown"},
	}
	for _, item := range formats {
		feed.Links = append(feed.Links, Link{
			Rel:         RelFacet,
			Href:        hrefFor(item.value, sort),
			Type:        MediaTypeAcquisition,
			Title:       item.title,
			FacetGroup:  formatGroup,
			ActiveFacet: format == item.value,
		})
	}
	if !withSort {
		return
	}
	sortGroup := i18n.Text(lang, i18n.MsgSort)
	sortOptions := []struct {
		value string
		title string
	}{
		{"new", i18n.Text(lang, i18n.MsgNewArrivals)},
		{"title", i18n.Text(lang, i18n.MsgByTitle)},
	}
	for _, item := range sortOptions {
		feed.Links = append(feed.Links, Link{
			Rel:         RelFacet,
			Href:        hrefFor(format, item.value),
			Type:        MediaTypeAcquisition,
			Title:       item.title,
			FacetGroup:  sortGroup,
			ActiveFacet: sort == item.value,
		})
	}
}

func (s *Service) addPaging(feed *Feed, base, path string, page, pageSize int, hasMore bool, extra url.Values) {
	feed.ItemsPerPage = pageSize
	kindType := feedMediaType(feed.Kind)
	if page > 1 {
		feed.Links = append(feed.Links,
			Link{Rel: RelFirst, Href: pageHref(base, path, 1, pageSize, extra), Type: kindType},
			Link{Rel: RelPrevious, Href: pageHref(base, path, page-1, pageSize, extra), Type: kindType},
		)
	}
	if hasMore {
		feed.Links = append(feed.Links, Link{Rel: RelNext, Href: pageHref(base, path, page+1, pageSize, extra), Type: kindType})
	}
}

// addNavigationPaging добавляет в навигационную ленту кликабельные записи
// «Назад»/«Далее» для клиентов из таблицы UA-исключений (Thorium): он не
// показывает PageNavigation для чисто навигационных лент (список авторов/
// серий/жанров), но обычные записи-ссылки отображает всегда. Остальные
// клиенты (FBReader и т.п.) листают ленту по стандартным next/previous/first
// и не получают псевдо-записей в истории переходов.
func (s *Service) addNavigationPaging(feed *Feed, base, path string, page, pageSize int, hasMore bool, lang i18n.Lang, extra url.Values) {
	if page > 1 {
		title := i18n.Text(lang, i18n.MsgPreviousPage, page-1)
		entry := s.navEntry(base, pageHref(base, path, page-1, pageSize, extra), title, "", RelSubsection, MediaTypeNavigation, opdsStaticUpdated)
		feed.Entries = append([]Entry{entry}, feed.Entries...)
	}
	if hasMore {
		title := i18n.Text(lang, i18n.MsgNextPage, page+1)
		entry := s.navEntry(base, pageHref(base, path, page+1, pageSize, extra), title, "", RelSubsection, MediaTypeNavigation, opdsStaticUpdated)
		feed.Entries = append(feed.Entries, entry)
	}
}

func (s *Service) searchLinks(base string, lang i18n.Lang) []Link {
	// OpenSearch description — стандартный путь для OPDS 1.2. Дополнительная
	// ссылка с Atom-типом и URI template в href нужна клиентам (Thorium),
	// которые ищут шаблон прямо в ленте и не разбирают OpenSearch XML.
	title := i18n.Text(lang, i18n.MsgSearch)
	return []Link{
		{
			Rel:   RelSearch,
			Href:  base + "/opds/opensearch.xml",
			Type:  MediaTypeOpenSearch,
			Title: title,
		},
		{
			Rel:   RelSearch,
			Href:  base + "/opds/search?q={searchTerms}",
			Type:  MediaTypeAcquisition,
			Title: title,
		},
	}
}

func (s *Service) navEntry(base, href, title, summary, rel, mediaType string, updated time.Time) Entry {
	return Entry{
		ID:         feedID(base, "entry:"+href),
		Title:      title,
		Updated:    updated.UTC(),
		Summary:    summary,
		Navigation: true,
		Links:      []Link{{Rel: rel, Href: href, Type: mediaType, Title: title}},
	}
}

// Root возвращает корневую навигационную ленту OPDS 1.2.
func (s *Service) Root(_ context.Context, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	now := opdsStaticUpdated
	feed := s.newFeed(base, "/opds", i18n.Text(lang, i18n.MsgCatalogTitle), FeedKindNavigation, request, now)
	feed.Links = append(feed.Links, s.searchLinks(base, lang)...)
	feed.Entries = []Entry{
		s.navEntry(base, base+"/opds/new", i18n.Text(lang, i18n.MsgNewArrivals),
			i18n.Text(lang, i18n.MsgRecentlyAdded),
			RelSortNew, MediaTypeAcquisition, now),
		s.navEntry(base, base+"/opds/titles", i18n.Text(lang, i18n.MsgTitles),
			i18n.Text(lang, i18n.MsgAllByTitle),
			RelSubsection, MediaTypeAcquisition, now),
		s.navEntry(base, base+"/opds/libraries", i18n.Text(lang, i18n.MsgLibraries),
			i18n.Text(lang, i18n.MsgLibrarySources),
			RelSubsection, MediaTypeNavigation, now),
		s.navEntry(base, base+"/opds/authors", i18n.Text(lang, i18n.MsgAuthors),
			i18n.Text(lang, i18n.MsgBooksByAuthor),
			RelSubsection, MediaTypeAcquisition, now),
		s.navEntry(base, base+"/opds/series", i18n.Text(lang, i18n.MsgSeries),
			i18n.Text(lang, i18n.MsgBooksBySeries),
			RelSubsection, MediaTypeAcquisition, now),
		s.navEntry(base, base+"/opds/genres", i18n.Text(lang, i18n.MsgGenres),
			i18n.Text(lang, i18n.MsgBooksByGenre),
			RelSubsection, MediaTypeAcquisition, now),
	}
	if s.reading != nil {
		feed.Entries = append(feed.Entries, s.navEntry(base, base+"/opds/me",
			i18n.Text(lang, i18n.MsgMyReading),
			i18n.Text(lang, i18n.MsgMyReadingSummary),
			RelSubsection, MediaTypeNavigation, now))
	}
	return feed, nil
}

// Libraries возвращает навигационную ленту библиотек.
func (s *Service) Libraries(ctx context.Context, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	libraries, err := s.libraries.List(ctx)
	if err != nil {
		return Feed{}, fmt.Errorf("list libraries for OPDS: %w", err)
	}
	feed := s.newFeed(base, "/opds/libraries", i18n.Text(lang, i18n.MsgLibraries), FeedKindNavigation, request, opdsStaticUpdated)
	feed.Entries = make([]Entry, 0, len(libraries))
	for _, library := range libraries {
		href := base + "/opds/libraries/" + library.ID.String()
		feed.Entries = append(feed.Entries, s.navEntry(base, href, library.Name,
			string(library.Kind), RelSubsection, MediaTypeAcquisition, library.UpdatedAt))
	}
	feed.Updated = latestUpdated(feed.Entries)
	return feed, nil
}

// LibraryFeed возвращает acquisition-ленту публикаций одной библиотеки.
func (s *Service) LibraryFeed(ctx context.Context, libraryID uuid.UUID, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	library, err := s.libraries.Get(ctx, libraryID)
	if err != nil {
		if errors.Is(err, catalog.ErrLibraryNotFound) {
			return Feed{}, ErrNotFound
		}
		return Feed{}, err
	}
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	format, sort, err := normalizeFacetOptions(request)
	if err != nil {
		return Feed{}, err
	}
	facetSort := effectiveSort(sort, "title")
	query := catalog.PublicationQuery{
		LibraryIDs:   []uuid.UUID{libraryID},
		Availability: "available",
		Page:         page,
		PageSize:     pageSize,
	}
	applyFacetQuery(&query, format, facetSort, "title")
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return Feed{}, err
	}
	result, err := s.listPublications(ctx, query)
	if err != nil {
		return Feed{}, err
	}
	path := "/opds/libraries/" + libraryID.String()
	feed := s.newFeed(base, path, library.Name, FeedKindAcquisition, request, opdsStaticUpdated)
	extra := facetQuery(format, facetSort, nil)
	s.addFacets(&feed, base, path, nil, format, facetSort, true, lang)
	feed.Entries, err = s.buildEntries(ctx, lang, base, result.Items)
	if err != nil {
		return Feed{}, err
	}
	applyFeedResult(&feed, result)
	s.addPaging(&feed, base, path, page, pageSize, result.HasMore, extra)
	return feed, nil
}

func effectiveSort(sort, defaultSort string) string {
	if sort != "" {
		return sort
	}
	return defaultSort
}

// NewFeed возвращает acquisition-ленту недавно добавленных публикаций.
func (s *Service) NewFeed(ctx context.Context, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	format, sort, err := normalizeFacetOptions(request)
	if err != nil {
		return Feed{}, err
	}
	facetSort := effectiveSort(sort, "new")
	query := catalog.PublicationQuery{
		Availability: "available",
		Page:         page,
		PageSize:     pageSize,
	}
	applyFacetQuery(&query, format, facetSort, "new")
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return Feed{}, err
	}
	result, err := s.listPublications(ctx, query)
	if err != nil {
		return Feed{}, err
	}
	feed := s.newFeed(base, "/opds/new", i18n.Text(lang, i18n.MsgNewArrivals), FeedKindAcquisition, request, opdsStaticUpdated)
	extra := facetQuery(format, facetSort, nil)
	s.addFacets(&feed, base, "/opds/new", nil, format, facetSort, true, lang)
	feed.Entries, err = s.buildEntries(ctx, lang, base, result.Items)
	if err != nil {
		return Feed{}, err
	}
	applyFeedResult(&feed, result)
	s.addPaging(&feed, base, "/opds/new", page, pageSize, result.HasMore, extra)
	return feed, nil
}

// TitlesFeed возвращает acquisition-ленту всех доступных книг по названию.
func (s *Service) TitlesFeed(ctx context.Context, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	format, sort, err := normalizeFacetOptions(request)
	if err != nil {
		return Feed{}, err
	}
	facetSort := effectiveSort(sort, "title")
	query := catalog.PublicationQuery{
		Availability: "available",
		Page:         page,
		PageSize:     pageSize,
	}
	applyFacetQuery(&query, format, facetSort, "title")
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return Feed{}, err
	}
	result, err := s.listPublications(ctx, query)
	if err != nil {
		return Feed{}, err
	}
	feed := s.newFeed(base, "/opds/titles", i18n.Text(lang, i18n.MsgTitles), FeedKindAcquisition, request, opdsStaticUpdated)
	extra := facetQuery(format, facetSort, nil)
	s.addFacets(&feed, base, "/opds/titles", nil, format, facetSort, true, lang)
	feed.Entries, err = s.buildEntries(ctx, lang, base, result.Items)
	if err != nil {
		return Feed{}, err
	}
	applyFeedResult(&feed, result)
	s.addPaging(&feed, base, "/opds/titles", page, pageSize, result.HasMore, extra)
	return feed, nil
}

// Authors возвращает навигационную ленту авторов.
func (s *Service) Authors(ctx context.Context, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	items, hasMore, err := s.publications.ListAuthorFacets(ctx, uuid.Nil, (page-1)*pageSize, pageSize)
	if err != nil {
		return Feed{}, err
	}
	feed := s.newFeed(base, "/opds/authors", i18n.Text(lang, i18n.MsgAuthors), FeedKindNavigation, request, opdsStaticUpdated)
	feed.Entries = make([]Entry, 0, len(items))
	for _, item := range items {
		href := base + "/opds/authors/" + item.ID.String()
		summary := i18n.Text(lang, i18n.MsgBooksCount, item.Count)
		feed.Entries = append(feed.Entries, s.navEntry(base, href, item.Name, summary,
			RelSubsection, MediaTypeAcquisition, opdsStaticUpdated))
	}
	s.addPaging(&feed, base, "/opds/authors", page, pageSize, hasMore, nil)
	if request.NavigationPagingEntries {
		s.addNavigationPaging(&feed, base, "/opds/authors", page, pageSize, hasMore, lang, nil)
	}
	return feed, nil
}

// AuthorFeed возвращает acquisition-ленту книг автора.
func (s *Service) AuthorFeed(ctx context.Context, authorID uuid.UUID, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	author, err := s.publications.GetAuthorFacet(ctx, authorID)
	if err != nil {
		if errors.Is(err, catalog.ErrAuthorNotFound) {
			return Feed{}, ErrNotFound
		}
		return Feed{}, err
	}
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	format, sort, err := normalizeFacetOptions(request)
	if err != nil {
		return Feed{}, err
	}
	facetSort := effectiveSort(sort, "title")
	query := catalog.PublicationQuery{
		Authors:      []string{author.SortName},
		Availability: "available",
		Page:         page,
		PageSize:     pageSize,
	}
	applyFacetQuery(&query, format, facetSort, "title")
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return Feed{}, err
	}
	result, err := s.listPublications(ctx, query)
	if err != nil {
		return Feed{}, err
	}
	path := "/opds/authors/" + author.ID.String()
	title := i18n.Text(lang, i18n.MsgAuthorTitle, author.Name)
	feed := s.newFeed(base, path, title, FeedKindAcquisition, request, opdsStaticUpdated)
	extra := facetQuery(format, facetSort, nil)
	s.addFacets(&feed, base, path, nil, format, facetSort, true, lang)
	feed.Entries, err = s.buildEntries(ctx, lang, base, result.Items)
	if err != nil {
		return Feed{}, err
	}
	applyFeedResult(&feed, result)
	s.addPaging(&feed, base, path, page, pageSize, result.HasMore, extra)
	return feed, nil
}

// EncodeSeriesKey кодирует нормализованное имя серии в URL-безопасный ключ.
func EncodeSeriesKey(sortName string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(sortName))
}

// DecodeSeriesKey декодирует ключ серии из URL.
func DecodeSeriesKey(key string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(key)
	if err != nil || len(raw) == 0 {
		return "", ErrNotFound
	}
	return string(raw), nil
}

// Series возвращает навигационную ленту серий.
func (s *Service) Series(ctx context.Context, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	items, hasMore, err := s.publications.ListSeriesFacets(ctx, uuid.Nil, (page-1)*pageSize, pageSize)
	if err != nil {
		return Feed{}, err
	}
	feed := s.newFeed(base, "/opds/series", i18n.Text(lang, i18n.MsgSeries), FeedKindNavigation, request, opdsStaticUpdated)
	feed.Entries = make([]Entry, 0, len(items))
	for _, item := range items {
		href := base + "/opds/series/" + EncodeSeriesKey(item.SortName)
		summary := i18n.Text(lang, i18n.MsgBooksCount, item.Count)
		feed.Entries = append(feed.Entries, s.navEntry(base, href, item.Name, summary,
			RelSubsection, MediaTypeAcquisition, opdsStaticUpdated))
	}
	s.addPaging(&feed, base, "/opds/series", page, pageSize, hasMore, nil)
	if request.NavigationPagingEntries {
		s.addNavigationPaging(&feed, base, "/opds/series", page, pageSize, hasMore, lang, nil)
	}
	return feed, nil
}

// SeriesFeed возвращает acquisition-ленту книг серии.
func (s *Service) SeriesFeed(ctx context.Context, seriesKey string, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	sortName, err := DecodeSeriesKey(seriesKey)
	if err != nil {
		return Feed{}, err
	}
	series, err := s.publications.GetSeriesFacet(ctx, sortName)
	if err != nil {
		if errors.Is(err, catalog.ErrSeriesNotFound) {
			return Feed{}, ErrNotFound
		}
		return Feed{}, err
	}
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	format, sort, err := normalizeFacetOptions(request)
	if err != nil {
		return Feed{}, err
	}
	facetSort := effectiveSort(sort, "title")
	query := catalog.PublicationQuery{
		Series:       []string{series.SortName},
		Availability: "available",
		Page:         page,
		PageSize:     pageSize,
	}
	applyFacetQuery(&query, format, facetSort, "title")
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return Feed{}, err
	}
	result, err := s.listPublications(ctx, query)
	if err != nil {
		return Feed{}, err
	}
	path := "/opds/series/" + seriesKey
	title := i18n.Text(lang, i18n.MsgSeriesTitle, series.Name)
	feed := s.newFeed(base, path, title, FeedKindAcquisition, request, opdsStaticUpdated)
	extra := facetQuery(format, facetSort, nil)
	s.addFacets(&feed, base, path, nil, format, facetSort, true, lang)
	feed.Entries, err = s.buildEntries(ctx, lang, base, result.Items)
	if err != nil {
		return Feed{}, err
	}
	applyFeedResult(&feed, result)
	s.addPaging(&feed, base, path, page, pageSize, result.HasMore, extra)
	return feed, nil
}

type genreNamesCache struct {
	byID        map[string]map[string]string
	languages   []string
	defaultLang i18n.Lang
}

func (s *Service) loadGenreNames(ctx context.Context) (genreNamesCache, error) {
	cache := genreNamesCache{
		byID:        make(map[string]map[string]string),
		defaultLang: s.defaultLang,
	}
	if s.genres == nil {
		return cache, nil
	}
	dictionary, err := s.genres.GetDictionary(ctx)
	if err != nil {
		return cache, err
	}
	cache.languages = dictionary.Languages
	for _, group := range dictionary.Groups {
		for _, genre := range group.Genres {
			cache.byID[genre.ID] = genre.Names
		}
	}
	return cache, nil
}

func (cache genreNamesCache) name(id string, lang i18n.Lang) string {
	names := cache.byID[id]
	if names == nil {
		return id
	}
	chain := make([]string, 0, 4+len(cache.languages))
	chain = append(chain, string(lang), string(cache.defaultLang), string(i18n.RU), string(i18n.EN))
	chain = append(chain, cache.languages...)
	if name := i18n.Name(names, chain...); name != "" {
		return name
	}
	return id
}

// Genres возвращает навигационную ленту жанров с локализованными названиями.
func (s *Service) Genres(ctx context.Context, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	items, hasMore, err := s.publications.ListGenreFacets(ctx, uuid.Nil, (page-1)*pageSize, pageSize)
	if err != nil {
		return Feed{}, err
	}
	names, err := s.loadGenreNames(ctx)
	if err != nil {
		return Feed{}, err
	}
	feed := s.newFeed(base, "/opds/genres", i18n.Text(lang, i18n.MsgGenres), FeedKindNavigation, request, opdsStaticUpdated)
	feed.Entries = make([]Entry, 0, len(items))
	for _, item := range items {
		href := base + "/opds/genres/" + url.PathEscape(item.ID)
		summary := ""
		if item.Count > 0 {
			summary = i18n.Text(lang, i18n.MsgBooksCount, item.Count)
		}
		feed.Entries = append(feed.Entries, s.navEntry(base, href, names.name(item.ID, lang), summary,
			RelSubsection, MediaTypeAcquisition, opdsStaticUpdated))
	}
	s.addPaging(&feed, base, "/opds/genres", page, pageSize, hasMore, nil)
	if request.NavigationPagingEntries {
		s.addNavigationPaging(&feed, base, "/opds/genres", page, pageSize, hasMore, lang, nil)
	}
	return feed, nil
}

// GenreFeed возвращает acquisition-ленту книг жанра.
func (s *Service) GenreFeed(ctx context.Context, genreID string, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	genreID = strings.TrimSpace(genreID)
	if genreID == "" {
		return Feed{}, ErrNotFound
	}
	names, err := s.loadGenreNames(ctx)
	if err != nil {
		return Feed{}, err
	}
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	format, sort, err := normalizeFacetOptions(request)
	if err != nil {
		return Feed{}, err
	}
	facetSort := effectiveSort(sort, "title")
	query := catalog.PublicationQuery{
		Genres:       []string{genreID},
		Availability: "available",
		Page:         page,
		PageSize:     pageSize,
	}
	applyFacetQuery(&query, format, facetSort, "title")
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return Feed{}, err
	}
	result, err := s.listPublications(ctx, query)
	if err != nil {
		return Feed{}, err
	}
	path := "/opds/genres/" + url.PathEscape(genreID)
	title := i18n.Text(lang, i18n.MsgGenreTitle, names.name(genreID, lang))
	feed := s.newFeed(base, path, title, FeedKindAcquisition, request, opdsStaticUpdated)
	extra := facetQuery(format, facetSort, nil)
	s.addFacets(&feed, base, path, nil, format, facetSort, true, lang)
	feed.Entries, err = s.buildEntries(ctx, lang, base, result.Items)
	if err != nil {
		return Feed{}, err
	}
	applyFeedResult(&feed, result)
	s.addPaging(&feed, base, path, page, pageSize, result.HasMore, extra)
	return feed, nil
}

// OpenSearch возвращает локализованное описание поиска OPDS.
func (s *Service) OpenSearch(request Request) OpenSearch {
	lang := s.language(request.Language)
	return OpenSearch{
		ShortName:   i18n.Text(lang, i18n.MsgCatalogTitle),
		Description: i18n.Text(lang, i18n.MsgSearchDescription),
		Template: s.base(request) + "/opds/search?q={searchTerms}" +
			"&title={atom:title}&author={atom:author}&contributor={atom:contributor}&isbn={isbn}",
	}
}

// Search выполняет расширенный поиск и возвращает acquisition-ленту.
func (s *Service) Search(ctx context.Context, searchQuery SearchQuery, request Request) (Feed, error) {
	lang := s.language(request.Language)
	base := s.base(request)
	page, pageSize, err := normalizePaging(request.Page, request.PageSize)
	if err != nil {
		return Feed{}, err
	}
	format, sort, err := normalizeFacetOptions(request)
	if err != nil {
		return Feed{}, err
	}
	searchQuery = normalizeSearchQuery(searchQuery)
	feed := s.newFeed(base, "/opds/search", i18n.Text(lang, i18n.MsgSearch), FeedKindAcquisition, request, opdsStaticUpdated)
	fixed := searchQuery.values()
	extra := facetQuery(format, sort, fixed)
	feed.Links[0] = Link{Rel: RelSelf, Href: pageHref(base, "/opds/search", page, pageSize, extra), Type: MediaTypeAcquisition}
	feed.ItemsPerPage = pageSize
	s.addFacets(&feed, base, "/opds/search", fixed, format, sort, false, lang)
	if searchQuery.Empty() {
		return feed, nil
	}
	query := catalog.PublicationQuery{
		Search:            searchQuery.Q,
		SearchTitle:       searchQuery.Title,
		SearchAuthor:      searchQuery.Author,
		SearchContributor: searchQuery.Contributor,
		Availability:      "available",
		Sort:              catalog.PublicationSortRelevance,
		Page:              page,
		PageSize:          pageSize,
	}
	if searchQuery.ISBN != "" {
		query.ISBNs = []string{searchQuery.ISBN}
	}
	applyFacetQuery(&query, format, sort, "")
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return Feed{}, err
	}
	// ISBN из произвольного ввода без цифр нормализуется в пустой фильтр —
	// это заведомо пустая выдача, а не поиск без ограничений.
	if searchQuery.ISBN != "" && len(query.ISBNs) == 0 {
		return feed, nil
	}
	result, err := s.listPublications(ctx, query)
	if err != nil {
		return Feed{}, err
	}
	feed.Entries, err = s.buildEntries(ctx, lang, base, result.Items)
	if err != nil {
		return Feed{}, err
	}
	applyFeedResult(&feed, result)
	s.addPaging(&feed, base, "/opds/search", page, pageSize, result.HasMore, extra)
	return feed, nil
}

// PublicationEntry возвращает полную запись публикации.
func (s *Service) PublicationEntry(ctx context.Context, publicationID uuid.UUID, request Request) (Entry, error) {
	publication, err := s.publications.GetPublication(ctx, publicationID)
	if err != nil {
		if errors.Is(err, catalog.ErrPublicationNotFound) {
			return Entry{}, ErrNotFound
		}
		return Entry{}, err
	}
	if !hasAvailableFile(publication) {
		return Entry{}, ErrNotFound
	}
	lang := s.language(request.Language)
	base := s.base(request)
	names, err := s.loadGenreNames(ctx)
	if err != nil {
		return Entry{}, err
	}
	return s.buildEntry(lang, base, publication, names), nil
}

// PublicationFileID возвращает UUID доступного файла публикации (для
// обложки/скачивания через OPDS).
func (s *Service) PublicationFileID(ctx context.Context, publicationID uuid.UUID) (uuid.UUID, error) {
	publication, err := s.publications.GetPublication(ctx, publicationID)
	if err != nil {
		if errors.Is(err, catalog.ErrPublicationNotFound) {
			return uuid.Nil, ErrNotFound
		}
		return uuid.Nil, err
	}
	if !hasAvailableFile(publication) {
		return uuid.Nil, ErrNotFound
	}
	return publication.File.ID, nil
}

func hasAvailableFile(publication catalog.Publication) bool {
	return publication.File != nil && publication.File.Availability == "available"
}

func (s *Service) buildEntries(ctx context.Context, lang i18n.Lang, base string, publications []catalog.Publication) ([]Entry, error) {
	names, err := s.loadGenreNames(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(publications))
	for _, publication := range publications {
		if !hasAvailableFile(publication) {
			continue
		}
		entries = append(entries, s.buildEntry(lang, base, publication, names))
	}
	return entries, nil
}

func (s *Service) buildEntry(lang i18n.Lang, base string, publication catalog.Publication, names genreNamesCache) Entry {
	entry := Entry{
		ID:         "urn:uuid:" + publication.ID.String(),
		Title:      publication.Title,
		Updated:    publication.UpdatedAt.UTC(),
		Language:   publication.Language,
		Year:       publication.Year,
		Summary:    publication.Annotation,
		SeriesName: publication.SeriesName,
		SeriesNum:  publication.SeriesNumber,
	}
	for _, author := range publication.Authors {
		if author.Role != "" && author.Role != "author" {
			continue
		}
		authorEntry := Author{Name: author.Name}
		if author.ID != uuid.Nil {
			authorEntry.URI = base + "/opds/authors/" + author.ID.String()
		}
		entry.Authors = append(entry.Authors, authorEntry)
	}
	for _, genreID := range publication.Genres {
		entry.Categories = append(entry.Categories, Category{
			Scheme: "urn:bookcatalog:genre",
			Term:   genreID,
			Label:  names.name(genreID, lang),
		})
	}
	if publication.ISBN != "" {
		entry.Categories = append(entry.Categories, Category{
			Scheme: "urn:isbn",
			Term:   publication.ISBN,
		})
	}
	if publication.SeriesName != "" {
		label := publication.SeriesName
		if publication.SeriesNumber != "" {
			label += " #" + publication.SeriesNumber
		}
		entry.Categories = append(entry.Categories, Category{
			Scheme: "urn:bookcatalog:series",
			Term:   publication.SeriesName,
			Label:  label,
		})
	}
	entry.Links = append(entry.Links, Link{
		Rel:   RelAlternate,
		Href:  base + "/opds/publications/" + publication.ID.String(),
		Type:  MediaTypeEntry,
		Title: i18n.Text(lang, i18n.MsgCompleteEntry),
	})
	// rel=collection на записях намеренно не отдаём: Thorium (r2-opds-js)
	// переносит такие записи из плоского publications в groups, из-за чего
	// пропадает его PageNavigation (first/previous/next/last).
	if publication.File != nil && publication.File.Availability == "available" {
		file := publication.File
		filename := PublicationFilename(publication.Title, file.RelativePath, file.InnerPath, file.Format)
		fileHref := base + "/opds/files/" + file.ID.String() + "/" + url.PathEscape(filename)
		coverHref := base + "/opds/publications/" + publication.ID.String() + "/cover"
		entry.Links = append(entry.Links,
			Link{Rel: RelImage, Href: coverHref},
			Link{Rel: RelImageThumbnail, Href: coverHref},
			// CoolReader разбирает обложку только из legacy-rel cover/thumbnail
			// с type=image/jpeg (см. OPDSUtil.LinkInfo); реальный Content-Type
			// ответа — по содержимому картинки (jpeg/png).
			Link{Rel: RelLegacyCover, Href: coverHref, Type: "image/jpeg"},
			Link{Rel: RelLegacyThumbnail, Href: coverHref, Type: "image/jpeg"},
			Link{
				Rel:   RelAcquisitionOpenAccess,
				Href:  fileHref,
				Type:  FormatMIME(file.Format),
				Title: strings.ToUpper(file.Format),
			},
		)
		if convertedFB2Available(file.Format) {
			convertedName := strings.TrimSuffix(filename, pathExt(filename)) + ".fb2"
			entry.Links = append(entry.Links, Link{
				Rel:   RelAcquisitionOpenAccess,
				Href:  base + "/opds/files/" + file.ID.String() + "/" + url.PathEscape(convertedName) + "?convert=fb2",
				Type:  FormatMIME("fb2"),
				Title: "FB2",
			})
		}
	}
	return entry
}

func convertedFB2Available(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "txt", "md":
		return true
	default:
		return false
	}
}

func pathExt(name string) string {
	index := strings.LastIndex(name, ".")
	if index <= 0 {
		return ""
	}
	return name[index:]
}
