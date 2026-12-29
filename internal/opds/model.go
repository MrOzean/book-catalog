// Package opds строит доменные ленты OPDS (навигация и acquisition) поверх
// каталога и рендерит их в Atom/OPDS 1.2 и JSON/OPDS 2.0. Доменная модель не
// привязана к формату сериализации.
package opds

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/i18n"
)

// ErrNotFound — запрошенная сущность отсутствует в активном каталоге.
var ErrNotFound = errors.New("opds resource not found")

// FeedKind — вид OPDS-ленты: навигационная или acquisition.
type FeedKind string

// Допустимые виды лент.
const (
	FeedKindNavigation  FeedKind = "navigation"
	FeedKindAcquisition FeedKind = "acquisition"
)

// Ссылки OPDS/Atom.
const (
	RelSelf           = "self"
	RelStart          = "start"
	RelUp             = "up"
	RelNext           = "next"
	RelPrevious       = "previous"
	RelFirst          = "first"
	RelSubsection     = "subsection"
	RelSearch         = "search"
	RelAlternate      = "alternate"
	RelImage          = "http://opds-spec.org/image"
	RelImageThumbnail = "http://opds-spec.org/image/thumbnail"
	// Устаревшие rel обложек, которые понимает CoolReader (только с типом
	// image/jpeg) наряду со стандартными image/image/thumbnail.
	RelLegacyCover     = "http://opds-spec.org/cover"
	RelLegacyThumbnail = "http://opds-spec.org/thumbnail"
	RelAcquisition     = "http://opds-spec.org/acquisition"
	// RelAcquisitionOpenAccess — доступный файл без оплаты и регистрации.
	RelAcquisitionOpenAccess = "http://opds-spec.org/acquisition/open-access"
	RelSortNew               = "http://opds-spec.org/sort/new"
	RelFacet                 = "http://opds-spec.org/facet"
)

// Медиа-типы OPDS 1.2 и OPDS 2.0.
const (
	MediaTypeNavigation  = "application/atom+xml;profile=opds-catalog;kind=navigation"
	MediaTypeAcquisition = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	MediaTypeEntry       = "application/atom+xml;type=entry;profile=opds-catalog"
	MediaTypeOpenSearch  = "application/opensearchdescription+xml"

	MediaTypeOPDS2Feed        = "application/opds+json"
	MediaTypeOPDS2Publication = "application/opds-publication+json"
)

// Link — ссылка Atom/OPDS. FacetGroup/ActiveFacet используются только для
// rel="http://opds-spec.org/facet" (фасеты acquisition-лент). В OPDS 2.0
// Templated помечает URI template поиска, а Size передаёт размер файла.
type Link struct {
	Rel         string
	Href        string
	Type        string
	Title       string
	FacetGroup  string
	ActiveFacet bool
	Templated   bool
	Size        int64
}

// Author — автор записи.
type Author struct {
	Name string
	URI  string
}

// Category — категория (жанр) записи.
type Category struct {
	Scheme string
	Term   string
	Label  string
}

// Entry — запись ленты: навигационная ссылка либо публикация с acquisition
// ссылками.
type Entry struct {
	ID         string
	Title      string
	Updated    time.Time
	Authors    []Author
	Language   string
	Year       int
	Summary    string
	Categories []Category
	SeriesName string
	SeriesNum  string
	Links      []Link
	// Navigation отличает запись навигационной ленты от публикации.
	Navigation bool
}

// Feed — OPDS-лента.
type Feed struct {
	ID      string
	Title   string
	Updated time.Time
	Kind    FeedKind
	Links   []Link
	Entries []Entry
	// TotalResults — общее число записей, когда его можно получить дёшево
	// (Bleve-пути); nil означает «неизвестно» и опускается в XML.
	TotalResults *int
	// ItemsPerPage — размер страницы ленты для OpenSearch.
	ItemsPerPage int
	// CurrentPage — номер текущей страницы для OPDS 2.0 metadata.currentPage.
	CurrentPage int
}

// OpenSearch — локализованное описание OpenSearch для OPDS-поиска.
type OpenSearch struct {
	ShortName   string
	Description string
	Template    string
}

// SearchQuery — параметры расширенного OPDS-поиска (OpenSearch).
type SearchQuery struct {
	Q           string
	Title       string
	Author      string
	Contributor string
	ISBN        string
}

// Empty сообщает, что не задан ни один поисковый параметр.
func (q SearchQuery) Empty() bool {
	return q.Q == "" && q.Title == "" && q.Author == "" && q.Contributor == "" && q.ISBN == ""
}

// Request — параметры запроса ленты: внешний base URL, язык и пагинация.
type Request struct {
	BaseURL  string
	Language i18n.Lang
	Page     int
	PageSize int
	// Format/Sort — выбранные facets acquisition-ленты: format=fb2|epub|txt|md|pdf,
	// sort=new|title (пустые — значения по умолчанию конкретной ленты).
	Format string
	Sort   string
	// NavigationPagingEntries добавляет в navigation-ленты авторов/серий/
	// жанров псевдо-записи «Назад»/«Далее» для клиентов, которые не умеют
	// листать такие ленты по feed-level next/previous (сейчас Thorium).
	// Заполняется httpserver по User-Agent из таблицы исключений.
	NavigationPagingEntries bool
	// V2 переключает построение ссылок на префикс /opds/v2 и медиа-типы
	// OPDS 2.0.
	V2 bool
	// Kind ограничивает ленту типом библиотеки ("comics" для комиксных веток).
	Kind catalog.LibraryKind
	// Medium разделяет комиксные ленты на западные комиксы ("comic") и мангу
	// ("manga"); пустое значение — все издания.
	Medium catalog.ComicMedium
}

// mediumValues возвращает query-параметры пагинации с сохранением medium.
func (request Request) mediumValues() url.Values {
	if request.Medium == "" {
		return nil
	}
	values := make(url.Values, 1)
	values.Set("medium", string(request.Medium))
	return values
}

// withMedium добавляет medium=… к пути ленты, если фильтр задан.
func (request Request) withMedium(path string) string {
	if request.Medium == "" {
		return path
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + "medium=" + url.QueryEscape(string(request.Medium))
}

// publicationKind возвращает тип библиотек для лент публикаций: комиксный для
// ветки /comics, иначе books (пустой Kind не должен означать «все типы»).
func (request Request) publicationKind() catalog.LibraryKind {
	if request.Kind != "" {
		return request.Kind
	}
	return catalog.LibraryKindBooks
}

func (request Request) comicsTitle(lang i18n.Lang) string {
	switch request.Medium {
	case catalog.ComicMediumComic:
		return i18n.Text(lang, i18n.MsgComics)
	case catalog.ComicMediumManga:
		return i18n.Text(lang, i18n.MsgManga)
	default:
		return i18n.Text(lang, i18n.MsgComicsSummary)
	}
}

// prefix возвращает корневой путь каталога для текущей версии OPDS.
func (request Request) prefix() string {
	if request.V2 {
		return "/opds/v2"
	}
	return "/opds"
}

// feedMediaType возвращает медиа-тип ссылки на ленту с учётом версии OPDS.
func (request Request) feedMediaType(kind FeedKind) string {
	if request.V2 {
		return MediaTypeOPDS2Feed
	}
	return feedMediaType(kind)
}

// publicationMediaType возвращает медиа-тип ссылки на полную запись публикации.
func (request Request) publicationMediaType() string {
	if request.V2 {
		return MediaTypeOPDS2Publication
	}
	return MediaTypeEntry
}
