package search

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis/lang/cjk"
	"github.com/blevesearch/bleve/v2/analysis/lang/de"
	"github.com/blevesearch/bleve/v2/analysis/lang/en"
	"github.com/blevesearch/bleve/v2/analysis/lang/es"
	"github.com/blevesearch/bleve/v2/analysis/lang/ru"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search/query"
	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

const (
	indexBatchSize   = 1000
	deleteSearchSize = 10000
)

type Engine struct {
	index bleve.Index

	syncMu sync.Mutex
	batch  *bleve.Batch
}

type searchDocument struct {
	ID           string    `json:"id"`
	LibraryID    string    `json:"libraryId"`
	Language     string    `json:"language"`
	Format       string    `json:"format"`
	Availability string    `json:"availability,omitempty"`
	SortTitle    string    `json:"sortTitle"`
	Year         int       `json:"year,omitempty"`
	Rating       int       `json:"rating,omitempty"`
	ISBN         string    `json:"isbn,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`

	AuthorsRaw      []string `json:"authors_raw,omitempty"`
	SeriesRaw       string   `json:"series_raw,omitempty"`
	GenresRaw       []string `json:"genres_raw,omitempty"`
	KeywordsRaw     []string `json:"keywords_raw,omitempty"`
	AuthorsDisplay  []string `json:"authors_display,omitempty"`
	SeriesDisplay   string   `json:"series_display,omitempty"`
	GenresDisplay   []string `json:"genres_display,omitempty"`
	KeywordsDisplay []string `json:"keywords_display,omitempty"`

	Title    string   `json:"title,omitempty"`
	Authors  []string `json:"authors,omitempty"`
	Series   string   `json:"series,omitempty"`
	Genres   []string `json:"genres,omitempty"`
	Keywords []string `json:"keywords,omitempty"`

	TitleRu     string   `json:"title_ru,omitempty"`
	TitleEn     string   `json:"title_en,omitempty"`
	TitleDe     string   `json:"title_de,omitempty"`
	TitleEs     string   `json:"title_es,omitempty"`
	TitleCJK    string   `json:"title_cjk,omitempty"`
	AuthorsRu   []string `json:"authors_ru,omitempty"`
	AuthorsEn   []string `json:"authors_en,omitempty"`
	AuthorsDe   []string `json:"authors_de,omitempty"`
	AuthorsEs   []string `json:"authors_es,omitempty"`
	AuthorsCJK  []string `json:"authors_cjk,omitempty"`
	SeriesRu    string   `json:"series_ru,omitempty"`
	SeriesEn    string   `json:"series_en,omitempty"`
	SeriesDe    string   `json:"series_de,omitempty"`
	SeriesEs    string   `json:"series_es,omitempty"`
	SeriesCJK   string   `json:"series_cjk,omitempty"`
	KeywordsRu  []string `json:"keywords_ru,omitempty"`
	KeywordsEn  []string `json:"keywords_en,omitempty"`
	KeywordsDe  []string `json:"keywords_de,omitempty"`
	KeywordsEs  []string `json:"keywords_es,omitempty"`
	KeywordsCJK []string `json:"keywords_cjk,omitempty"`
}

func Open(path string) (*Engine, error) {
	if path == "" {
		return nil, fmt.Errorf("search index path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create search index directory: %w", err)
	}

	indexMapping := buildIndexMapping()
	index, err := bleve.Open(path)
	if err != nil {
		index, err = bleve.New(path, indexMapping)
	}
	if err != nil {
		return nil, fmt.Errorf("open Bleve index %q: %w", path, err)
	}
	return &Engine{index: index}, nil
}

func buildIndexMapping() *mapping.IndexMappingImpl {
	indexMapping := bleve.NewIndexMapping()
	indexMapping.DefaultMapping.Dynamic = false

	documentMapping := bleve.NewDocumentMapping()
	documentMapping.AddFieldMappingsAt("id", keywordField(true))
	documentMapping.AddFieldMappingsAt("libraryId", keywordField(true))
	documentMapping.AddFieldMappingsAt("language", keywordField(true))
	documentMapping.AddFieldMappingsAt("format", keywordField(true))
	documentMapping.AddFieldMappingsAt("availability", keywordField(false))
	documentMapping.AddFieldMappingsAt("sortTitle", keywordField(true))
	documentMapping.AddFieldMappingsAt("year", bleve.NewNumericFieldMapping())
	documentMapping.AddFieldMappingsAt("rating", bleve.NewNumericFieldMapping())
	documentMapping.AddFieldMappingsAt("isbn", keywordField(false))
	documentMapping.AddFieldMappingsAt("authors_raw", keywordField(false))
	documentMapping.AddFieldMappingsAt("series_raw", keywordField(false))
	documentMapping.AddFieldMappingsAt("genres_raw", keywordField(false))
	documentMapping.AddFieldMappingsAt("keywords_raw", keywordField(false))
	// *_display — источник фасетов значений фильтров. DocValues обязательны:
	// без них фасет Bleve читает термы из инвертированного индекса (медленный
	// путь), и на миллионных каталогах пустой фасетный запрос занимает
	// секунды вместо ~1 мс. 
	documentMapping.AddFieldMappingsAt("authors_display", keywordField(true))
	documentMapping.AddFieldMappingsAt("series_display", keywordField(true))
	documentMapping.AddFieldMappingsAt("genres_display", keywordField(true))
	documentMapping.AddFieldMappingsAt("keywords_display", keywordField(true))
	documentMapping.AddFieldMappingsAt("createdAt", datetimeField(true))

	documentMapping.AddFieldMappingsAt("title", textField(""))
	documentMapping.AddFieldMappingsAt("authors", textField(""))
	documentMapping.AddFieldMappingsAt("series", textField(""))
	documentMapping.AddFieldMappingsAt("keywords", textField(""))
	documentMapping.AddFieldMappingsAt("title_ru", textField(ru.AnalyzerName))
	documentMapping.AddFieldMappingsAt("title_en", textField(en.AnalyzerName))
	documentMapping.AddFieldMappingsAt("title_de", textField(de.AnalyzerName))
	documentMapping.AddFieldMappingsAt("title_es", textField(es.AnalyzerName))
	documentMapping.AddFieldMappingsAt("title_cjk", textField(cjk.AnalyzerName))
	documentMapping.AddFieldMappingsAt("authors_ru", textField(ru.AnalyzerName))
	documentMapping.AddFieldMappingsAt("authors_en", textField(en.AnalyzerName))
	documentMapping.AddFieldMappingsAt("authors_de", textField(de.AnalyzerName))
	documentMapping.AddFieldMappingsAt("authors_es", textField(es.AnalyzerName))
	documentMapping.AddFieldMappingsAt("authors_cjk", textField(cjk.AnalyzerName))
	documentMapping.AddFieldMappingsAt("series_ru", textField(ru.AnalyzerName))
	documentMapping.AddFieldMappingsAt("series_en", textField(en.AnalyzerName))
	documentMapping.AddFieldMappingsAt("series_de", textField(de.AnalyzerName))
	documentMapping.AddFieldMappingsAt("series_es", textField(es.AnalyzerName))
	documentMapping.AddFieldMappingsAt("series_cjk", textField(cjk.AnalyzerName))
	documentMapping.AddFieldMappingsAt("genres", textField(""))
	documentMapping.AddFieldMappingsAt("keywords_ru", textField(ru.AnalyzerName))
	documentMapping.AddFieldMappingsAt("keywords_en", textField(en.AnalyzerName))
	documentMapping.AddFieldMappingsAt("keywords_de", textField(de.AnalyzerName))
	documentMapping.AddFieldMappingsAt("keywords_es", textField(es.AnalyzerName))
	documentMapping.AddFieldMappingsAt("keywords_cjk", textField(cjk.AnalyzerName))

	indexMapping.DefaultMapping = documentMapping
	return indexMapping
}

func keywordField(docValues bool) *mapping.FieldMapping {
	field := bleve.NewKeywordFieldMapping()
	field.Store = false
	field.IncludeTermVectors = false
	field.IncludeInAll = false
	field.DocValues = docValues
	return field
}

func textField(analyzer string) *mapping.FieldMapping {
	field := bleve.NewTextFieldMapping()
	if analyzer != "" {
		field.Analyzer = analyzer
	}
	field.Store = false
	field.IncludeTermVectors = false
	field.IncludeInAll = false
	field.DocValues = false
	return field
}

func datetimeField(sortable bool) *mapping.FieldMapping {
	field := bleve.NewDateTimeFieldMapping()
	field.Store = false
	field.IncludeTermVectors = false
	field.IncludeInAll = false
	field.DocValues = sortable
	return field
}

func (engine *Engine) Close() error {
	return engine.index.Close()
}

func (engine *Engine) BeginLibrarySync(ctx context.Context, libraryID uuid.UUID) error {
	engine.syncMu.Lock()
	defer engine.syncMu.Unlock()

	if err := engine.deleteLibraryDocuments(ctx, libraryID); err != nil {
		return err
	}
	engine.batch = engine.index.NewBatch()
	return nil
}

func (engine *Engine) IndexPublication(publication catalog.Publication) error {
	engine.syncMu.Lock()
	defer engine.syncMu.Unlock()

	if engine.batch == nil {
		return fmt.Errorf("library index sync is not started")
	}
	if err := engine.batch.Index(publication.ID.String(), documentFromPublication(publication)); err != nil {
		return err
	}
	if engine.batch.Size() >= indexBatchSize {
		if err := engine.index.Batch(engine.batch); err != nil {
			return err
		}
		engine.batch.Reset()
	}
	return nil
}

func (engine *Engine) EndLibrarySync() error {
	engine.syncMu.Lock()
	defer engine.syncMu.Unlock()

	if engine.batch == nil {
		return nil
	}
	if engine.batch.Size() != 0 {
		if err := engine.index.Batch(engine.batch); err != nil {
			return err
		}
	}
	engine.batch.Reset()
	engine.batch = nil
	return nil
}

func (engine *Engine) deleteLibraryDocuments(ctx context.Context, libraryID uuid.UUID) error {
	termQuery := bleve.NewTermQuery(libraryID.String())
	termQuery.SetField("libraryId")

	from := 0
	ids := make([]string, 0, deleteSearchSize)
	for {
		request := bleve.NewSearchRequestOptions(termQuery, deleteSearchSize, from, false)
		result, err := engine.index.SearchInContext(ctx, request)
		if err != nil {
			return fmt.Errorf("find documents of library %s: %w", libraryID, err)
		}
		for _, hit := range result.Hits {
			ids = append(ids, hit.ID)
		}
		if len(result.Hits) < deleteSearchSize {
			break
		}
		from += deleteSearchSize
	}

	batch := engine.index.NewBatch()
	for _, id := range ids {
		batch.Delete(id)
	}
	if batch.Size() == 0 {
		return nil
	}
	if err := engine.index.Batch(batch); err != nil {
		return fmt.Errorf("remove documents of library %s: %w", libraryID, err)
	}
	return nil
}

func documentFromPublication(publication catalog.Publication) searchDocument {
	document := searchDocument{
		ID:              publication.ID.String(),
		LibraryID:       publication.LibraryID.String(),
		Language:        normalizeLanguageCode(publication.Language),
		SortTitle:       publication.SortTitle,
		Year:            publication.Year,
		Rating:          publication.Rating,
		ISBN:            normalizeSearchISBN(publication.ISBN),
		CreatedAt:       publication.CreatedAt.UTC(),
		Genres:          publication.Genres,
		AuthorsRaw:      lowerStrings(authorNames(publication.Authors)),
		SeriesRaw:       strings.ToLower(publication.SeriesName),
		GenresRaw:       lowerStrings(publication.Genres),
		KeywordsRaw:     lowerStrings(publication.Keywords),
		AuthorsDisplay:  authorNames(publication.Authors),
		SeriesDisplay:   publication.SeriesName,
		GenresDisplay:   nonEmptyStrings(publication.Genres),
		KeywordsDisplay: nonEmptyStrings(publication.Keywords),
	}
	if publication.File != nil {
		document.Format = publication.File.Format
		document.Availability = publication.File.Availability
	}

	authors := make([]string, 0, len(publication.Authors))
	for _, author := range publication.Authors {
		authors = append(authors, author.Name)
	}

	switch analyzerKeyForLanguage(document.Language) {
	case ru.AnalyzerName:
		document.TitleRu = publication.Title
		document.AuthorsRu = authors
		document.SeriesRu = publication.SeriesName
		document.KeywordsRu = publication.Keywords
	case en.AnalyzerName:
		document.TitleEn = publication.Title
		document.AuthorsEn = authors
		document.SeriesEn = publication.SeriesName
		document.KeywordsEn = publication.Keywords
	case de.AnalyzerName:
		document.TitleDe = publication.Title
		document.AuthorsDe = authors
		document.SeriesDe = publication.SeriesName
		document.KeywordsDe = publication.Keywords
	case es.AnalyzerName:
		document.TitleEs = publication.Title
		document.AuthorsEs = authors
		document.SeriesEs = publication.SeriesName
		document.KeywordsEs = publication.Keywords
	case cjk.AnalyzerName:
		document.TitleCJK = publication.Title
		document.AuthorsCJK = authors
		document.SeriesCJK = publication.SeriesName
		document.KeywordsCJK = publication.Keywords
	default:
		// Украинский, белорусский, казахский и прочие языки без готового
		// analyzer в Bleve используют standard Unicode analyzer. Русский
		// stemmer для них сознательно не применяем.
		document.Title = publication.Title
		document.Authors = authors
		document.Series = publication.SeriesName
		document.Keywords = publication.Keywords
	}
	return document
}

func authorNames(authors []catalog.Contributor) []string {
	names := make([]string, 0, len(authors))
	for _, author := range authors {
		if strings.TrimSpace(author.Name) != "" {
			names = append(names, author.Name)
		}
	}
	return names
}

func nonEmptyStrings(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			result = append(result, value)
		}
	}
	return result
}

func lowerStrings(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

func normalizeSearchISBN(value string) string {
	value = strings.ToUpper(strings.TrimSpace(value))
	var builder strings.Builder
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
			builder.WriteRune(r)
		case r == 'X':
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

func normalizeLanguageCode(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "rus", "russian":
		return "ru"
	case "eng", "english":
		return "en"
	case "deu", "ger", "german":
		return "de"
	case "spa", "esp", "spanish":
		return "es"
	case "zho", "chi", "chinese":
		return "zh"
	case "kor", "korean":
		return "ko"
	case "jpn", "japanese":
		return "ja"
	case "ukr", "ukrainian":
		return "uk"
	case "bel", "belarusian":
		return "be"
	case "kaz", "kazakh":
		return "kk"
	default:
		return strings.ToLower(strings.TrimSpace(language))
	}
}

func analyzerKeyForLanguage(language string) string {
	switch language {
	case "ru":
		return ru.AnalyzerName
	case "en":
		return en.AnalyzerName
	case "de":
		return de.AnalyzerName
	case "es":
		return es.AnalyzerName
	case "zh", "ko", "ja":
		return cjk.AnalyzerName
	default:
		return "standard"
	}
}

var searchTextFields = []string{
	"title",
	"authors",
	"series",
	"keywords",
	"title_ru",
	"title_en",
	"title_de",
	"title_es",
	"title_cjk",
	"authors_ru",
	"authors_en",
	"authors_de",
	"authors_es",
	"authors_cjk",
	"series_ru",
	"series_en",
	"series_de",
	"series_es",
	"series_cjk",
	"genres",
	"keywords_ru",
	"keywords_en",
	"keywords_de",
	"keywords_es",
	"keywords_cjk",
}

func (engine *Engine) Search(
	ctx context.Context,
	publicationQuery catalog.PublicationQuery,
) ([]uuid.UUID, error) {
	root := buildSearchQuery(publicationQuery)
	request := bleve.NewSearchRequestOptions(root, publicationQuery.PageSize+1, publicationQuery.Offset, false)
	request.SortBy(sortOrder(publicationQuery))

	result, err := engine.index.SearchInContext(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("search Bleve index: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(result.Hits))
	for _, hit := range result.Hits {
		id, err := uuid.Parse(hit.ID)
		if err != nil {
			return nil, fmt.Errorf("parse search result ID %q: %w", hit.ID, err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

var filterValueFields = map[catalog.FilterValueField]string{
	catalog.FilterValueLanguages: "language",
	catalog.FilterValueAuthors:   "authors_display",
	catalog.FilterValueSeries:    "series_display",
	catalog.FilterValueGenres:    "genres_display",
	catalog.FilterValueKeywords:  "keywords_display",
	catalog.FilterValueFormats:   "format",
}

var filterMatchFields = map[catalog.FilterValueField]string{
	catalog.FilterValueLanguages: "language",
	catalog.FilterValueAuthors:   "authors_raw",
	catalog.FilterValueSeries:    "series_raw",
	catalog.FilterValueGenres:    "genres_raw",
	catalog.FilterValueKeywords:  "keywords_raw",
	catalog.FilterValueFormats:   "format",
}

func (engine *Engine) FilterValues(
	ctx context.Context,
	filterQuery catalog.FilterValueQuery,
) (catalog.FilterValuePage, error) {
	field, ok := filterValueFields[filterQuery.Field]
	if !ok {
		return catalog.FilterValuePage{}, catalog.ValidationError("unsupported filter value field")
	}
	matchField := filterMatchFields[filterQuery.Field]

	must := make([]query.Query, 0, 2)
	if filterQuery.LibraryID != uuid.Nil {
		must = append(must, termFilter("libraryId", filterQuery.LibraryID.String()))
	}
	if filterQuery.Search != "" {
		// Подстрока, а не префикс: по фамилии («пушкин») должны находиться
		// авторы с полным именем «Александр Сергеевич Пушкин».
		wildcard := bleve.NewWildcardQuery("*" + sanitizeWildcardValue(filterQuery.Search) + "*")
		wildcard.SetField(matchField)
		must = append(must, wildcard)
	} else {
		must = append(must, bleve.NewMatchAllQuery())
	}

	request := bleve.NewSearchRequestOptions(query.NewBooleanQuery(must, nil, nil), 0, 0, false)
	request.AddFacet(string(filterQuery.Field), bleve.NewFacetRequest(field, filterQuery.Limit))
	result, err := engine.index.SearchInContext(ctx, request)
	if err != nil {
		return catalog.FilterValuePage{}, fmt.Errorf("search filter values %q: %w", filterQuery.Field, err)
	}
	facet := result.Facets[string(filterQuery.Field)]
	if facet == nil || facet.Terms == nil {
		return catalog.FilterValuePage{Items: []string{}}, nil
	}

	values := make([]string, 0, len(facet.Terms.Terms()))
	for _, term := range facet.Terms.Terms() {
		if strings.TrimSpace(term.Term) == "" {
			continue
		}
		values = append(values, term.Term)
	}
	return catalog.FilterValuePage{Items: values}, nil
}

func sanitizeWildcardValue(value string) string {
	value = strings.ReplaceAll(value, "*", "")
	value = strings.ReplaceAll(value, "?", "")
	return value
}

func buildSearchQuery(publicationQuery catalog.PublicationQuery) query.Query {
	must := make([]query.Query, 0, 3)
	if publicationQuery.LibraryID != uuid.Nil {
		libraryQuery := bleve.NewTermQuery(publicationQuery.LibraryID.String())
		libraryQuery.SetField("libraryId")
		must = append(must, libraryQuery)
	}
	if publicationQuery.Format != "" {
		formatQuery := bleve.NewTermQuery(publicationQuery.Format)
		formatQuery.SetField("format")
		must = append(must, formatQuery)
	}
	if publicationQuery.Availability != "" {
		must = append(must, termFilter("availability", publicationQuery.Availability))
	}
	if publicationQuery.Language != "" {
		must = append(must, termFilter("language", strings.ToLower(publicationQuery.Language)))
	}
	if publicationQuery.Author != "" {
		must = append(must, containsFilter("authors_raw", publicationQuery.Author))
	}
	if publicationQuery.Series != "" {
		must = append(must, containsFilter("series_raw", publicationQuery.Series))
	}
	if publicationQuery.Genre != "" {
		must = append(must, containsFilter("genres_raw", publicationQuery.Genre))
	}
	if publicationQuery.Keyword != "" {
		must = append(must, containsFilter("keywords_raw", publicationQuery.Keyword))
	}
	if publicationQuery.ISBN != "" {
		must = append(must, termFilter("isbn", publicationQuery.ISBN))
	}
	if publicationQuery.Year != 0 {
		must = append(must, numericFilter("year", publicationQuery.Year, publicationQuery.Year))
	}
	if publicationQuery.Rating != 0 {
		must = append(must, numericFilter("rating", publicationQuery.Rating, publicationQuery.Rating))
	}
	if publicationQuery.RatingMin != 0 {
		must = append(must, numericFilter("rating", publicationQuery.RatingMin, 0))
	}

	var textQuery query.Query
	if strings.TrimSpace(publicationQuery.Search) == "" {
		textQuery = bleve.NewMatchAllQuery()
	} else {
		disjuncts := make([]query.Query, 0, len(searchTextFields))
		for _, field := range searchTextFields {
			matchQuery := bleve.NewMatchQuery(publicationQuery.Search)
			matchQuery.SetField(field)
			disjuncts = append(disjuncts, matchQuery)
		}
		textQuery = query.NewDisjunctionQuery(disjuncts)
	}
	must = append(must, textQuery)
	return query.NewBooleanQuery(must, nil, nil)
}

func termFilter(field string, value string) query.Query {
	term := bleve.NewTermQuery(value)
	term.SetField(field)
	return term
}

// containsFilter сопоставляет значение по подстроке. Фильтры author/series/
// genre/keyword принимают не только точное значение из подсказок, но и
// произвольный ввод пользователя: author=пушкин должен найти «Александр
// Сергеевич Пушкин», хотя фамилия не является началом полного имени.
// Полные значения из подсказок продолжают совпадать как подстроки самих себя.
func containsFilter(field string, value string) query.Query {
	wildcard := bleve.NewWildcardQuery("*" + sanitizeWildcardValue(value) + "*")
	wildcard.SetField(field)
	return wildcard
}

func numericFilter(field string, min int, max int) query.Query {
	minimum := float64(min)
	var maximum *float64
	truth := true
	maxInclusive := true
	if max != 0 {
		maximumValue := float64(max)
		maximum = &maximumValue
	} else {
		maxInclusive = false
	}
	filter := query.NewNumericRangeInclusiveQuery(&minimum, maximum, &truth, maximumInclusive(maximum, maxInclusive))
	filter.SetField(field)
	return filter
}

func maximumInclusive(maximum *float64, inclusive bool) *bool {
	if maximum == nil {
		return nil
	}
	return &inclusive
}

func sortOrder(publicationQuery catalog.PublicationQuery) []string {
	field := "id"
	switch publicationQuery.Sort {
	case catalog.PublicationSortTitle:
		field = "sortTitle"
	case catalog.PublicationSortCreatedAt:
		field = "createdAt"
	}
	if publicationQuery.Order == catalog.SortOrderDescending {
		field = "-" + field
	}
	return []string{field, "id"}
}
