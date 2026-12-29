package catalog

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// SmartListRule — сохранённое динамическое правило умного списка: те же
// параметры, что у /search/publications, без пагинации. Хранится в
// smart_lists.rule и синхронизируется как JSON-документ.
type SmartListRule struct {
	Query            string            `json:"query,omitempty"`
	LibraryIDs       []string          `json:"libraryId,omitempty"`
	Formats          []string          `json:"format,omitempty"`
	Languages        []string          `json:"language,omitempty"`
	Authors          []string          `json:"author,omitempty"`
	Series           []string          `json:"series,omitempty"`
	Genres           []string          `json:"genre,omitempty"`
	Keywords         []string          `json:"keyword,omitempty"`
	ISBNs            []string          `json:"isbn,omitempty"`
	AuthorOperation  string            `json:"authorOperation,omitempty"`
	SeriesOperation  string            `json:"seriesOperation,omitempty"`
	GenreOperation   string            `json:"genreOperation,omitempty"`
	KeywordOperation string            `json:"keywordOperation,omitempty"`
	Availability     string            `json:"availability,omitempty"`
	Year             int               `json:"year,omitempty"`
	YearMin          int               `json:"yearMin,omitempty"`
	YearMax          int               `json:"yearMax,omitempty"`
	Rating           int               `json:"rating,omitempty"`
	RatingMin        int               `json:"ratingMin,omitempty"`
	HideDuplicates   bool              `json:"hideDuplicates,omitempty"`
	HideRead         bool              `json:"hideRead,omitempty"`
	ReadingStatus    []string          `json:"readingStatus,omitempty"`
	Kind             LibraryKind       `json:"kind,omitempty"`
	Comic            *ComicIssueFilter `json:"comic,omitempty"`
	Sort             string            `json:"sort,omitempty"`
	Order            string            `json:"order,omitempty"`
}

// cloneComicIssueFilter делает глубокую копию фильтра ComicInfo: нормализация
// запроса переписывает срезы на месте (`[:0]`), и без копии испортила бы правило.
func cloneComicIssueFilter(filter *ComicIssueFilter) *ComicIssueFilter {
	if filter == nil {
		return nil
	}
	copied := *filter
	copied.Mediums = slices.Clone(filter.Mediums)
	copied.Publishers = slices.Clone(filter.Publishers)
	copied.Imprints = slices.Clone(filter.Imprints)
	copied.AgeRatings = slices.Clone(filter.AgeRatings)
	copied.Formats = slices.Clone(filter.Formats)
	copied.StoryArcs = slices.Clone(filter.StoryArcs)
	copied.Characters = slices.Clone(filter.Characters)
	copied.Teams = slices.Clone(filter.Teams)
	copied.Locations = slices.Clone(filter.Locations)
	copied.Writers = slices.Clone(filter.Writers)
	copied.Artists = slices.Clone(filter.Artists)
	copied.Inkers = slices.Clone(filter.Inkers)
	copied.Colorists = slices.Clone(filter.Colorists)
	copied.Letterers = slices.Clone(filter.Letterers)
	copied.Editors = slices.Clone(filter.Editors)
	copied.Translators = slices.Clone(filter.Translators)
	copied.IssueKinds = slices.Clone(filter.IssueKinds)
	copied.ReadingDirections = slices.Clone(filter.ReadingDirections)
	return &copied
}

// ParseSmartListRule декодирует и валидирует правило (нормализация идёт
// через NormalizePublicationQuery — тот же парсер, что у каталога).
func ParseSmartListRule(raw json.RawMessage) (PublicationQuery, error) {
	var rule SmartListRule
	if err := json.Unmarshal(raw, &rule); err != nil {
		return PublicationQuery{}, ValidationError("rule must be a valid JSON object")
	}
	return rule.ToPublicationQuery()
}

// ToPublicationQuery превращает правило в параметры поиска и нормализует их.
// Пагинация обнуляется — её задаёт запрос страницы списка.
func (rule SmartListRule) ToPublicationQuery() (PublicationQuery, error) {
	libraryIDs := make([]uuid.UUID, 0, len(rule.LibraryIDs))
	for _, raw := range rule.LibraryIDs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		id, err := uuid.Parse(raw)
		if err != nil {
			return PublicationQuery{}, ValidationError("libraryId must be a valid UUID")
		}
		libraryIDs = append(libraryIDs, id)
	}
	query := PublicationQuery{
		LibraryIDs:       libraryIDs,
		Search:           rule.Query,
		Formats:          rule.Formats,
		Languages:        rule.Languages,
		Authors:          rule.Authors,
		Series:           rule.Series,
		Genres:           rule.Genres,
		Keywords:         rule.Keywords,
		ISBNs:            rule.ISBNs,
		AuthorOperation:  FilterOperation(rule.AuthorOperation),
		SeriesOperation:  FilterOperation(rule.SeriesOperation),
		GenreOperation:   FilterOperation(rule.GenreOperation),
		KeywordOperation: FilterOperation(rule.KeywordOperation),
		Availability:     rule.Availability,
		HideDuplicates:   rule.HideDuplicates,
		HideRead:         rule.HideRead,
		ReadingStatuses:  rule.ReadingStatus,
		Year:             rule.Year,
		YearMin:          rule.YearMin,
		YearMax:          rule.YearMax,
		Rating:           rule.Rating,
		RatingMin:        rule.RatingMin,
		Kind:             rule.Kind,
		Sort:             PublicationSort(rule.Sort),
		Order:            SortOrder(rule.Order),
	}
	if rule.Comic != nil && !rule.Comic.Empty() {
		query.Comic = *cloneComicIssueFilter(rule.Comic)
		// Правило с фильтрами ComicInfo по умолчанию смотрит только в комиксные
		// библиотеки, чтобы не смешивать с книжными выпусками.
		if query.Kind == "" {
			query.Kind = LibraryKindComics
		}
	} else if query.Kind == "" {
		// Правило без ComicInfo-фильтров и явного kind — книжный список.
		// Пустой Kind означал бы «все типы библиотек» и подхватывал бы комиксы
		// и будущие типы (например, документы).
		query.Kind = LibraryKindBooks
	}
	if err := NormalizePublicationQuery(&query); err != nil {
		return PublicationQuery{}, err
	}
	query.Page = 0
	query.PageSize = 0
	query.Cursor = ""
	query.Offset = 0
	query.ReaderID = uuid.Nil
	query.FilterIDs = nil
	query.ExcludeIDs = nil
	return query, nil
}

// SmartListRuleFromQuery собирает правило из параметров запроса (для
// сохранения поиска из UI и нормализации на сервере).
func SmartListRuleFromQuery(query PublicationQuery) SmartListRule {
	libraryIDs := make([]string, 0, len(query.LibraryIDs))
	for _, id := range query.LibraryIDs {
		libraryIDs = append(libraryIDs, id.String())
	}
	rule := SmartListRule{
		Query:            query.Search,
		LibraryIDs:       libraryIDs,
		Formats:          query.Formats,
		Languages:        query.Languages,
		Authors:          query.Authors,
		Series:           query.Series,
		Genres:           query.Genres,
		Keywords:         query.Keywords,
		ISBNs:            query.ISBNs,
		AuthorOperation:  string(query.AuthorOperation),
		SeriesOperation:  string(query.SeriesOperation),
		GenreOperation:   string(query.GenreOperation),
		KeywordOperation: string(query.KeywordOperation),
		Availability:     query.Availability,
		Year:             query.Year,
		YearMin:          query.YearMin,
		YearMax:          query.YearMax,
		Rating:           query.Rating,
		RatingMin:        query.RatingMin,
		HideDuplicates:   query.HideDuplicates,
		HideRead:         query.HideRead,
		ReadingStatus:    query.ReadingStatuses,
		Kind:             query.Kind,
		Sort:             string(query.Sort),
		Order:            string(query.Order),
	}
	if !query.Comic.Empty() {
		rule.Comic = cloneComicIssueFilter(&query.Comic)
		if rule.Kind == "" {
			rule.Kind = LibraryKindComics
		}
	}
	return rule
}
