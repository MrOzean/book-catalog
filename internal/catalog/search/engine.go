package search

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/custom"
	"github.com/blevesearch/bleve/v2/analysis/lang/cjk"
	"github.com/blevesearch/bleve/v2/analysis/lang/de"
	"github.com/blevesearch/bleve/v2/analysis/lang/en"
	"github.com/blevesearch/bleve/v2/analysis/lang/es"
	"github.com/blevesearch/bleve/v2/analysis/lang/ru"
	"github.com/blevesearch/bleve/v2/analysis/token/lowercase"
	bleveunicode "github.com/blevesearch/bleve/v2/analysis/tokenizer/unicode"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search"
	"github.com/blevesearch/bleve/v2/search/query"
	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/genres"
	"bookcatalog/internal/reading"
)

const (
	// indexBatchSize — размер батча сброса накопленных документов в Bleve:
	// индексация идёт порциями, чтобы не держать в памяти батч на всю
	// библиотеку. Каждый батч — новый сегмент индекса со своим коммитом и
	// fsync: на миллионном каталоге батч в 1000 документов давал сотни
	// сегментов и растягивал синхронизацию на минуты, поэтому батч крупный.
	indexBatchSize = 10000
	// deleteSearchSize — размер порции Bleve-запроса при сборе ID документов
	// библиотеки перед их удалением из индекса.
	deleteSearchSize = 10000
)

// dedupScanSize — размер внутренней порции Bleve-запроса при дедупликации до
// пагинации. Переменная (не константа), чтобы тесты могли проверять границы
// порций без индексации тысяч документов.
var dedupScanSize = 1000

// duplicateKeyField, availabilityField и readUsersField — сохраняемые
// служебные поля поискового документа. duplicateKey/availability читаются
// из результатов Bleve при дедупликации; readUsers — персональный фильтр
// hideRead (MustNot по user ID).
const (
	duplicateKeyField = "duplicateKey"
	availabilityField = "availability"
	availabilityValue = "available"
	readUsersField    = "readUsers"
	wantUsersField    = "wantUsers"
	readingUsersField = "readingUsers"
	// searchExactAnalyzerName — Unicode-токенайзер + lowercase без стеммера
	// и стоп-фильтра: хранит исходные словоформы для точного совпадения.
	searchExactAnalyzerName = "search_exact_lowercase"
	// titleKeyField — keyword-поле с нормализованным полным названием: буст за
	// точное совпадение названия без зависимости от длины и BM25-норм.
	titleKeyField = "title_key"
	// titleKeyBoost — вес точного совпадения полного названия: должен
	// перекрывать сумму BM25-скоров остальных полей.
	titleKeyBoost = 100.0
)

// ErrIndexSchemaMismatch возвращается при hideDuplicates=true на индексе,
// созданном старой схемой без duplicateKey. Лечится полным пересозданием
// индекса: POST /api/v1/search/reindex без libraryId.
var ErrIndexSchemaMismatch = errors.New(
	"search index has an older schema without duplicate keys; run POST /api/v1/search/reindex without libraryId to rebuild it",
)

// ErrIndexSchemaMismatchReadUsers возвращается при hideRead=true на индексе,
// созданном схемой без поля readUsers. Лечится полным пересозданием индекса
// (декорация readUsers выполняется при индексации из read_marks users.sqlite).
var ErrIndexSchemaMismatchReadUsers = errors.New(
	"search index has an older schema without read markers; run POST /api/v1/search/reindex without libraryId to rebuild it",
)

// ErrIndexSchemaMismatchReadingStatus возвращается при фильтре по статусу
// чтения на индексе, созданном схемой без полей wantUsers/readingUsers.
var ErrIndexSchemaMismatchReadingStatus = errors.New(
	"search index has an older schema without reading status markers; run POST /api/v1/search/reindex without libraryId to rebuild it",
)

// ErrIndexSchemaMismatchComic возвращается при фильтре по полям ComicInfo
// на индексе, созданном схемой без полей комиксов и манги.
var ErrIndexSchemaMismatchComic = errors.New(
	"search index has an older schema without comic metadata fields; run POST /api/v1/search/reindex without libraryId to rebuild it",
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "search") }

// truncateQuery обрезает поисковую строку для логирования, чтобы длинные
// запросы не раздували журнал. Вызывать только под Enabled(LevelDebug),
// чтобы не платить за конвертацию в rune в горячем пути.
func truncateQuery(value string) string {
	runes := []rune(value)
	if len(runes) > 100 {
		return string(runes[:100]) + "…"
	}
	return value
}

// Engine — потокобезопасная обёртка над Bleve-индексом каталога: индексация
// библиотек, поиск с пагинацией и фасетные запросы значений фильтров.
type Engine struct {
	path string

	// indexMu защищает index и schemaHasDuplicateKey. Чтение (поиск,
	// фильтры, синхронизация библиотеки) выполняется под RLock, поэтому
	// Recreate под Lock не закроет Bleve-экземпляр, пока идёт запрос.
	indexMu                sync.RWMutex
	index                  bleve.Index
	schemaHasDuplicateKey  bool
	schemaHasReadUsers     bool
	schemaHasReadingStatus bool
	schemaHasExactSearch   bool
	schemaHasComicInfo     bool

	// dictSnapshots — кэш снимков словарей термов display-полей для глобальных
	// подсказок значений фильтров: полный перебор словаря Bleve стоит около
	// секунды на большой библиотеке, поэтому снимок строится один раз и
	// инвалидируется при изменении индекса (синхронизация, Recreate).
	dictMu        sync.RWMutex
	dictSnapshots map[string]*fieldDictSnapshot

	syncMu sync.Mutex
	batch  *bleve.Batch
}

// fieldDictSnapshot — отсортированный снимок словаря термов одного поля:
// по популярности (числу документов), при равенстве — по алфавиту, как фасет.
type fieldDictSnapshot struct {
	terms []dictTerm
}

// dictTerm — терм словаря с lowercase-формой (предикаты фильтров работают
// без повторного приведения регистра) и числом документов.
type dictTerm struct {
	term  string
	lower string
	count uint64
}

// searchDocument — документ поискового индекса. Поля разделены на три группы:
// служебные (id, libraryId, duplicateKey…), «сырые» lowercase-поля для точных
// фильтров-подстрок (*_raw), поля отображения для фасетов (*_display,
// хранят канонические значения с регистром) и языковые текстовые поля
// (*_ru/*_en/…), по одному на поддерживаемый анализатор.
type searchDocument struct {
	ID           string `json:"id"`
	LibraryID    string `json:"libraryId"`
	Language     string `json:"language"`
	Format       string `json:"format"`
	Availability string `json:"availability,omitempty"`
	// DuplicateKey — служебный хеш «название + язык + состав авторов»
	// для группировки дубликатов при hideDuplicates.
	DuplicateKey string `json:"duplicateKey,omitempty"`
	// ReadUsers — пользователи, прочитавшие публикацию (проекция read_marks
	// users.sqlite). Персональный фильтр hideRead: MustNot-терм по user ID.
	// Индекс общий для пользователей, а источник истины персистентен
	// (users.sqlite), поэтому полное пересоздание индекса ничего не теряет.
	ReadUsers []string `json:"readUsers,omitempty"`
	// WantUsers/ReadingUsers — пользователи с эффективным статусом want/reading
	// (проекция users.sqlite). notStarted — отсутствие всех трёх меток.
	WantUsers    []string  `json:"wantUsers,omitempty"`
	ReadingUsers []string  `json:"readingUsers,omitempty"`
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

	// Нестеммированные lowercase-поля для точных совпадений и prefix-поиска:
	// заполняются для всех языков, в отличие от языковых групп ниже.
	TitleExact    string   `json:"title_exact,omitempty"`
	AuthorsExact  []string `json:"authors_exact,omitempty"`
	SeriesExact   string   `json:"series_exact,omitempty"`
	KeywordsExact []string `json:"keywords_exact,omitempty"`
	TitleKey      string   `json:"title_key,omitempty"`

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

	// Поля комиксов и манги (ComicInfo + comic_publication_metadata).
	// *_raw — lowercase для фильтров-подстрок; *_display — канонический
	// регистр с DocValues для фасетов; текстовые поля участвуют в поиске.
	Medium            string   `json:"medium,omitempty"`
	PageCount         int      `json:"pageCount,omitempty"`
	IssueKinds        []string `json:"issueKinds,omitempty"`
	ReadingDirections []string `json:"readingDirections,omitempty"`
	IsSpecial         string   `json:"isSpecial,omitempty"`

	PublishersRaw       []string `json:"comicPublishers_raw,omitempty"`
	ImprintsRaw         []string `json:"comicImprints_raw,omitempty"`
	AgeRatingsRaw       []string `json:"comicAgeRatings_raw,omitempty"`
	ComicFormatsRaw     []string `json:"comicFormats_raw,omitempty"`
	StoryArcsRaw        []string `json:"comicStoryArcs_raw,omitempty"`
	CharactersRaw       []string `json:"comicCharacters_raw,omitempty"`
	TeamsRaw            []string `json:"comicTeams_raw,omitempty"`
	LocationsRaw        []string `json:"comicLocations_raw,omitempty"`
	WritersRaw          []string `json:"comicWriters_raw,omitempty"`
	ArtistsRaw          []string `json:"comicArtists_raw,omitempty"`
	InkersRaw           []string `json:"comicInkers_raw,omitempty"`
	ColoristsRaw        []string `json:"comicColorists_raw,omitempty"`
	LetterersRaw        []string `json:"comicLetterers_raw,omitempty"`
	EditorsRaw          []string `json:"comicEditors_raw,omitempty"`
	TranslatorsRaw      []string `json:"comicTranslators_raw,omitempty"`
	PublishersDisplay   []string `json:"comicPublishers_display,omitempty"`
	ImprintsDisplay     []string `json:"comicImprints_display,omitempty"`
	AgeRatingsDisplay   []string `json:"comicAgeRatings_display,omitempty"`
	ComicFormatsDisplay []string `json:"comicFormats_display,omitempty"`
	StoryArcsDisplay    []string `json:"comicStoryArcs_display,omitempty"`
	CharactersDisplay   []string `json:"comicCharacters_display,omitempty"`
	TeamsDisplay        []string `json:"comicTeams_display,omitempty"`
	LocationsDisplay    []string `json:"comicLocations_display,omitempty"`
	WritersDisplay      []string `json:"comicWriters_display,omitempty"`
	ArtistsDisplay      []string `json:"comicArtists_display,omitempty"`
	InkersDisplay       []string `json:"comicInkers_display,omitempty"`
	ColoristsDisplay    []string `json:"comicColorists_display,omitempty"`
	LetterersDisplay    []string `json:"comicLetterers_display,omitempty"`
	EditorsDisplay      []string `json:"comicEditors_display,omitempty"`
	TranslatorsDisplay  []string `json:"comicTranslators_display,omitempty"`
	ComicText           string   `json:"comicText,omitempty"`
	StoryArcsText       []string `json:"comicStoryArcs,omitempty"`
	CharactersText      []string `json:"comicCharacters,omitempty"`
	TeamsText           []string `json:"comicTeams,omitempty"`
	LocationsText       []string `json:"comicLocations,omitempty"`
	WritersExact        []string `json:"comicWriters_exact,omitempty"`
	CharactersExact     []string `json:"comicCharacters_exact,omitempty"`
}

// Open открывает существующий Bleve-индекс по пути path или создаёт новый,
// если индекса ещё нет. Фактический mapping берётся из сохранённого в индексе
// (уже существующий индекс не получит поля новой схемы — см. Recreate).
func Open(path string) (*Engine, error) {
	if path == "" {
		return nil, fmt.Errorf("search index path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create search index directory: %w", err)
	}

	indexMapping, err := buildIndexMapping()
	if err != nil {
		return nil, fmt.Errorf("build search index mapping: %w", err)
	}
	index, err := bleve.Open(path)
	created := false
	if err != nil {
		index, err = bleve.New(path, indexMapping)
		created = err == nil
	}
	if err != nil {
		return nil, fmt.Errorf("open Bleve index %q: %w", path, err)
	}
	engine := &Engine{
		path:                   path,
		index:                  index,
		schemaHasDuplicateKey:  indexMappingHasField(index, duplicateKeyField),
		schemaHasReadUsers:     indexMappingHasField(index, readUsersField),
		schemaHasReadingStatus: indexMappingHasField(index, wantUsersField) && indexMappingHasField(index, readingUsersField),
		schemaHasExactSearch:   indexMappingHasField(index, "title_exact") && indexMappingHasField(index, titleKeyField),
		schemaHasComicInfo:     indexMappingHasField(index, "medium") && indexMappingHasField(index, "comicFormats_display"),
	}
	logger().Info("search index opened",
		"path", path,
		"created", created,
		"schema_has_duplicate_key", engine.schemaHasDuplicateKey,
		"schema_has_read_users", engine.schemaHasReadUsers,
		"schema_has_reading_status", engine.schemaHasReadingStatus,
		"schema_has_exact_search", engine.schemaHasExactSearch,
		"schema_has_comic_info", engine.schemaHasComicInfo,
	)
	return engine, nil
}

// NeedsReindex сообщает, что индекс создан старой схемой без точных полей
// полнотекстового поиска или полей ComicInfo и требует полного пересоздания
// (Reindex без libraryId).
func (engine *Engine) NeedsReindex() bool {
	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()
	return !engine.schemaHasExactSearch || !engine.schemaHasComicInfo
}

// indexMappingHasField проверяет наличие поля в сохранённой в индексе схеме.
// Bleve открывает индекс с mapping, зашитым при его создании, поэтому старый
// индекс не получит новые поля простым обновлением кода.
func indexMappingHasField(index bleve.Index, name string) bool {
	indexMapping, ok := index.Mapping().(*mapping.IndexMappingImpl)
	if !ok || indexMapping.DefaultMapping == nil {
		return false
	}
	_, ok = indexMapping.DefaultMapping.Properties[name]
	return ok
}

// buildIndexMapping описывает схему поискового индекса. Dynamic отключён:
// индексируются только явно перечисленные поля — лишние поля документа
// (например, жанры без языкового анализатора в нерусской публикации)
// просто игнорируются.
func buildIndexMapping() (*mapping.IndexMappingImpl, error) {
	indexMapping := bleve.NewIndexMapping()
	if err := indexMapping.AddCustomAnalyzer(searchExactAnalyzerName, map[string]interface{}{
		"type":          custom.Name,
		"tokenizer":     bleveunicode.Name,
		"token_filters": []string{lowercase.Name},
	}); err != nil {
		return nil, fmt.Errorf("define exact search analyzer: %w", err)
	}
	indexMapping.DefaultMapping.Dynamic = false

	documentMapping := bleve.NewDocumentMapping()
	documentMapping.AddFieldMappingsAt("id", keywordField(true))
	documentMapping.AddFieldMappingsAt("libraryId", keywordField(true))
	documentMapping.AddFieldMappingsAt("language", keywordField(true))
	documentMapping.AddFieldMappingsAt("format", keywordField(true))
	// availability и duplicateKey сохраняются в документе (Store): дедупликация
	// hideDuplicates читает их из hit.Fields, не обращаясь к SQLite.
	documentMapping.AddFieldMappingsAt("availability", storedKeywordField())
	documentMapping.AddFieldMappingsAt(duplicateKeyField, storedKeywordField())
	// readUsers — персональный фильтр hideRead: keyword-термы user ID,
	// читать значение из хитов не нужно (Store=false).
	documentMapping.AddFieldMappingsAt(readUsersField, keywordField(false))
	documentMapping.AddFieldMappingsAt(wantUsersField, keywordField(false))
	documentMapping.AddFieldMappingsAt(readingUsersField, keywordField(false))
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

	// Точные нестеммированные поля и нормализованный ключ названия для
	// ранжирования и различения словоформ («кальи» vs «кали/калу»).
	documentMapping.AddFieldMappingsAt("title_exact", textField(searchExactAnalyzerName))
	documentMapping.AddFieldMappingsAt("authors_exact", textField(searchExactAnalyzerName))
	documentMapping.AddFieldMappingsAt("series_exact", textField(searchExactAnalyzerName))
	documentMapping.AddFieldMappingsAt("keywords_exact", textField(searchExactAnalyzerName))
	documentMapping.AddFieldMappingsAt(titleKeyField, keywordField(false))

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

	addComicFieldMappings(documentMapping)

	indexMapping.DefaultMapping = documentMapping
	return indexMapping, nil
}

// addComicFieldMappings регистрирует поля комиксов и манги в схеме индекса.
func addComicFieldMappings(documentMapping *mapping.DocumentMapping) {
	documentMapping.AddFieldMappingsAt("medium", keywordField(true))
	documentMapping.AddFieldMappingsAt("pageCount", bleve.NewNumericFieldMapping())
	documentMapping.AddFieldMappingsAt("issueKinds", keywordField(true))
	documentMapping.AddFieldMappingsAt("readingDirections", keywordField(true))
	documentMapping.AddFieldMappingsAt("isSpecial", keywordField(false))

	for _, field := range []string{
		"comicPublishers", "comicImprints", "comicAgeRatings", "comicFormats",
		"comicStoryArcs", "comicCharacters", "comicTeams", "comicLocations",
		"comicWriters", "comicArtists", "comicInkers", "comicColorists",
		"comicLetterers", "comicEditors", "comicTranslators",
	} {
		documentMapping.AddFieldMappingsAt(field+"_raw", keywordField(false))
		documentMapping.AddFieldMappingsAt(field+"_display", keywordField(true))
	}
	documentMapping.AddFieldMappingsAt("comicText", textField(""))
	documentMapping.AddFieldMappingsAt("comicStoryArcs", textField(""))
	documentMapping.AddFieldMappingsAt("comicCharacters", textField(""))
	documentMapping.AddFieldMappingsAt("comicTeams", textField(""))
	documentMapping.AddFieldMappingsAt("comicLocations", textField(""))
	documentMapping.AddFieldMappingsAt("comicWriters_exact", textField(searchExactAnalyzerName))
	documentMapping.AddFieldMappingsAt("comicCharacters_exact", textField(searchExactAnalyzerName))
}

// keywordField создаёт keyword-поле: значение индексируется одним термом без
// анализа (для точных совпадений фильтров и сортировки). Store выключен —
// значение не хранится в документе; docValues включает столбец DocValues,
// нужный для сортировки и фасетов.
func keywordField(docValues bool) *mapping.FieldMapping {
	field := bleve.NewKeywordFieldMapping()
	field.Store = false
	field.IncludeTermVectors = false
	field.IncludeInAll = false
	field.DocValues = docValues
	return field
}

// storedKeywordField — keyword-поле, значение которого сохраняется в документе
// и доступно через hit.Fields. Индекс термов при этом остаётся прежним.
func storedKeywordField() *mapping.FieldMapping {
	field := keywordField(false)
	field.Store = true
	return field
}

// textField создаёт текстовое поле с заданным анализатором (пустая строка —
// стандартный Unicode-анализатор). Термы, векторы и DocValues не хранятся:
// поле участвует только в полнотекстовом поиске.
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

// datetimeField создаёт поле даты. DocValues включены, только когда поле
// участвует в сортировке (createdAt), — иначе столбец не нужен.
func datetimeField(sortable bool) *mapping.FieldMapping {
	field := bleve.NewDateTimeFieldMapping()
	field.Store = false
	field.IncludeTermVectors = false
	field.IncludeInAll = false
	field.DocValues = sortable
	return field
}

// Close закрывает Bleve-индекс.
func (engine *Engine) Close() error {
	engine.indexMu.Lock()
	defer engine.indexMu.Unlock()
	if err := engine.index.Close(); err != nil {
		logger().Error("failed to close search index", "path", engine.path, "error", err)
		return err
	}
	logger().Info("search index closed", "path", engine.path)
	return nil
}

// Recreate закрывает и удаляет текущий Bleve-индекс и создаёт его заново с
// актуальной схемой. Захватывает write-lock: поисковые запросы, стартовавшие
// до Recreate, завершатся на старом экземпляре до его закрытия.
func (engine *Engine) Recreate() error {
	start := time.Now()
	engine.syncMu.Lock()
	defer engine.syncMu.Unlock()
	engine.indexMu.Lock()
	defer engine.indexMu.Unlock()

	if engine.batch != nil {
		engine.batch.Reset()
		engine.batch = nil
	}
	if err := engine.index.Close(); err != nil {
		return fmt.Errorf("close Bleve index for rebuild: %w", err)
	}
	if err := os.RemoveAll(engine.path); err != nil {
		return fmt.Errorf("remove Bleve index %q: %w", engine.path, err)
	}
	indexMapping, err := buildIndexMapping()
	if err != nil {
		return fmt.Errorf("build search index mapping: %w", err)
	}
	index, err := bleve.New(engine.path, indexMapping)
	if err != nil {
		return fmt.Errorf("create Bleve index %q: %w", engine.path, err)
	}
	engine.index = index
	engine.schemaHasDuplicateKey = true
	engine.schemaHasReadUsers = true
	engine.schemaHasReadingStatus = true
	engine.schemaHasExactSearch = true
	engine.schemaHasComicInfo = true
	engine.invalidateDictSnapshots()
	logger().Info("search index recreated", "path", engine.path, "duration", time.Since(start))
	return nil
}

// BeginLibrarySync начинает пересинхронизацию библиотеки: удаляет из индекса
// все документы библиотеки и открывает накопительный батч, в который
// IndexPublication добавляет документы до EndLibrarySync.
func (engine *Engine) BeginLibrarySync(ctx context.Context, libraryID uuid.UUID) error {
	engine.syncMu.Lock()
	defer engine.syncMu.Unlock()

	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()

	if err := engine.deleteLibraryDocuments(ctx, libraryID); err != nil {
		return err
	}
	engine.invalidateDictSnapshots()
	engine.batch = engine.index.NewBatch()
	return nil
}

// IndexPublication добавляет публикацию в текущий батч синхронизации. Батч
// сбрасывается в Bleve каждые indexBatchSize документов.
func (engine *Engine) IndexPublication(publication catalog.Publication) error {
	return engine.IndexPublicationWithReaders(publication, nil)
}

// IndexPublicationWithReaders добавляет публикацию в батч синхронизации
// с декорацией readUsers (пользователи, прочитавшие публикацию, — проекция
// read_marks users.sqlite для фильтра hideRead).
func (engine *Engine) IndexPublicationWithReaders(
	publication catalog.Publication,
	readUsers []uuid.UUID,
) error {
	return engine.IndexPublicationWithStatusUsers(publication, reading.StatusUsers{Done: readUsers})
}

// IndexPublicationWithStatusUsers добавляет публикацию с декорацией
// пользователей по всем эффективным статусам чтения.
func (engine *Engine) IndexPublicationWithStatusUsers(
	publication catalog.Publication,
	statusUsers reading.StatusUsers,
) error {
	engine.syncMu.Lock()
	defer engine.syncMu.Unlock()

	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()

	if engine.batch == nil {
		return fmt.Errorf("library index sync is not started")
	}
	if err := engine.batch.Index(publication.ID.String(), documentFromPublicationWithStatus(publication, statusUsers)); err != nil {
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

// UpdatePublication перезаписывает один поисковый документ вне синхронизации
// библиотеки: точечное обновление readUsers при изменении проекции
// «прочитано» (статус done, пересечение порога fraction). Документ
// пересобирается целиком из тех же источников, что и при sync, поэтому
// гонка с батч-синхронизацией сходится к одному состоянию.
func (engine *Engine) UpdatePublication(publication catalog.Publication, readUsers []uuid.UUID) error {
	return engine.UpdatePublicationWithStatusUsers(publication, reading.StatusUsers{Done: readUsers})
}

// UpdatePublicationWithStatusUsers перезаписывает документ с полной
// декорацией статусов чтения (wantUsers/readingUsers/readUsers).
func (engine *Engine) UpdatePublicationWithStatusUsers(publication catalog.Publication, statusUsers reading.StatusUsers) error {
	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()

	return engine.index.Index(publication.ID.String(), documentFromPublicationWithStatus(publication, statusUsers))
}

// UpdatePublicationsWithStatusUsers записывает пачку документов с полной
// декорацией статусов чтения одним Bleve batch.
func (engine *Engine) UpdatePublicationsWithStatusUsers(publications []catalog.Publication, statusUsers map[uuid.UUID]reading.StatusUsers) error {
	if len(publications) == 0 {
		return nil
	}
	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()

	batch := engine.index.NewBatch()
	defer batch.Reset()
	for _, publication := range publications {
		if err := batch.Index(publication.ID.String(), documentFromPublicationWithStatus(publication, statusUsers[publication.ID])); err != nil {
			return err
		}
	}
	return engine.index.Batch(batch)
}

// EndLibrarySync сбрасывает остаток батча в индекс и закрывает синхронизацию
// библиотеки. Без начатой синхронизации — no-op.
func (engine *Engine) EndLibrarySync() error {
	engine.syncMu.Lock()
	defer engine.syncMu.Unlock()

	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()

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
	// Снимок мог быть построен посреди синхронизации — сбрасываем ещё раз,
	// чтобы следующий запрос увидел финальное состояние индекса.
	engine.invalidateDictSnapshots()
	return nil
}

// invalidateDictSnapshots сбрасывает кэш снимков словарей термов.
func (engine *Engine) invalidateDictSnapshots() {
	engine.dictMu.Lock()
	defer engine.dictMu.Unlock()
	engine.dictSnapshots = make(map[string]*fieldDictSnapshot)
}

// deleteLibraryDocuments удаляет из индекса все документы библиотеки.
// ID собираются порциями по deleteSearchSize (OFFSET-пагинация по term-запросу
// libraryId), затем удаляются одним батчем.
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
	if log := logger(); log.Enabled(ctx, slog.LevelDebug) {
		log.DebugContext(ctx, "library documents deleted from search index",
			"library_id", libraryID, "count", len(ids))
	}
	return nil
}

// documentFromPublication преобразует публикацию каталога в поисковый
// документ: нормализует язык и ISBN, вычисляет duplicateKey, раскладывает
// текстовые поля по языковым анализаторам. Один входному языку соответствует
// ровно одна группа языковых полей — поэтому поиск может искать по всем
// языковым полям сразу (OR), не зная языка документа заранее.
// readUsers — пользователи, прочитавшие публикацию (декорация из read_marks
// users.sqlite для фильтра hideRead; nil — документ без читателей).
func documentFromPublication(publication catalog.Publication, readUsers []uuid.UUID) searchDocument {
	return documentFromPublicationWithStatus(publication, reading.StatusUsers{Done: readUsers})
}

func documentFromPublicationWithStatus(publication catalog.Publication, statusUsers reading.StatusUsers) searchDocument {
	document := searchDocument{
		ID:              publication.ID.String(),
		LibraryID:       publication.LibraryID.String(),
		Language:        normalizeLanguageCode(publication.Language),
		DuplicateKey:    duplicateKeyForPublication(publication),
		ReadUsers:       uuidStrings(statusUsers.Done),
		WantUsers:       uuidStrings(statusUsers.Want),
		ReadingUsers:    uuidStrings(statusUsers.Reading),
		SortTitle:       publication.SortTitle,
		Year:            publication.Year,
		Rating:          publication.Rating,
		ISBN:            normalizeSearchISBN(publication.ISBN),
		CreatedAt:       publication.CreatedAt.UTC(),
		Genres:          publication.Genres,
		AuthorsRaw:      lowerStrings(authorNames(publication.Authors)),
		SeriesRaw:       strings.ToLower(publication.SeriesName),
		GenresRaw:       normalizedGenres(publication.Genres),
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
	populateComicDocumentFields(&document, publication.Comic)

	authors := make([]string, 0, len(publication.Authors))
	for _, author := range publication.Authors {
		authors = append(authors, author.Name)
	}
	document.TitleExact = publication.Title
	document.AuthorsExact = authorNames(publication.Authors)
	document.SeriesExact = publication.SeriesName
	document.KeywordsExact = publication.Keywords
	document.TitleKey = normalizeTitleKey(publication.Title)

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

// comicInfoIndexSnapshot — поля ComicInfo.xml, индексируемые в Bleve.
// Дублирует JSON-теги comics.ComicInfo без зависимости поискового пакета
// от сканера архивов.
type comicInfoIndexSnapshot struct {
	Publisher           string `json:"publisher"`
	Imprint             string `json:"imprint"`
	Writer              string `json:"writer"`
	Penciller           string `json:"penciller"`
	Inker               string `json:"inker"`
	Colorist            string `json:"colorist"`
	Letterer            string `json:"letterer"`
	CoverArtist         string `json:"coverArtist"`
	Editor              string `json:"editor"`
	Translator          string `json:"translator"`
	AgeRating           string `json:"ageRating"`
	Format              string `json:"format"`
	StoryArc            string `json:"storyArc"`
	Characters          string `json:"characters"`
	Teams               string `json:"teams"`
	Locations           string `json:"locations"`
	MainCharacterOrTeam string `json:"mainCharacterOrTeam"`
	Summary             string `json:"summary"`
	Notes               string `json:"notes"`
	SeriesGroup         string `json:"seriesGroup"`
	Manga               string `json:"manga"`
}

// populateComicDocumentFields заполняет поля ComicInfo и метаданных выпуска.
// Снимок ComicInfoJSON уже загружен из SQLite вместе с публикацией, поэтому
// дополнительные обращения к диску при индексации не нужны.
func populateComicDocumentFields(document *searchDocument, meta *catalog.ComicMetadata) {
	if meta == nil {
		return
	}
	var info comicInfoIndexSnapshot
	if meta.ComicInfoJSON != "" && meta.ComicInfoJSON != "{}" {
		_ = json.Unmarshal([]byte(meta.ComicInfoJSON), &info)
	}

	medium := meta.Medium
	if medium == "" {
		medium = catalog.ResolveComicMedium("", info.Manga, meta.ReadingDirection)
	}
	document.Medium = string(medium)
	document.PageCount = meta.PageCount
	if meta.IssueKind != "" {
		document.IssueKinds = []string{string(meta.IssueKind)}
	}
	if meta.ReadingDirection != "" {
		document.ReadingDirections = []string{string(meta.ReadingDirection)}
	}
	if meta.IsSpecial {
		document.IsSpecial = "true"
	}

	publisher := firstNonEmptyTrimmed(meta.Publisher, info.Publisher)
	imprint := firstNonEmptyTrimmed(meta.Imprint, info.Imprint)
	ageRating := firstNonEmptyTrimmed(meta.AgeRating, info.AgeRating)
	comicFormat := firstNonEmptyTrimmed(meta.Format, info.Format)
	storyArc := firstNonEmptyTrimmed(meta.StoryArc, info.StoryArc)
	writers := catalog.SplitComicList(info.Writer)
	artists := appendUniqueFold(catalog.SplitComicList(info.Penciller), catalog.SplitComicList(info.CoverArtist)...)
	storyArcs := singleComicList(storyArc)

	setComicListFields(document, "comicPublishers", singleComicList(publisher))
	setComicListFields(document, "comicImprints", singleComicList(imprint))
	setComicListFields(document, "comicAgeRatings", singleComicList(ageRating))
	setComicListFields(document, "comicFormats", singleComicList(comicFormat))
	setComicListFields(document, "comicStoryArcs", storyArcs)
	setComicListFields(document, "comicCharacters", catalog.SplitComicList(info.Characters))
	setComicListFields(document, "comicTeams", catalog.SplitComicList(info.Teams))
	setComicListFields(document, "comicLocations", catalog.SplitComicList(info.Locations))
	setComicListFields(document, "comicWriters", writers)
	setComicListFields(document, "comicArtists", artists)
	setComicListFields(document, "comicInkers", catalog.SplitComicList(info.Inker))
	setComicListFields(document, "comicColorists", catalog.SplitComicList(info.Colorist))
	setComicListFields(document, "comicLetterers", catalog.SplitComicList(info.Letterer))
	setComicListFields(document, "comicEditors", catalog.SplitComicList(info.Editor))
	setComicListFields(document, "comicTranslators", catalog.SplitComicList(info.Translator))

	document.StoryArcsText = storyArcs
	document.CharactersText = catalog.SplitComicList(info.Characters)
	document.TeamsText = catalog.SplitComicList(info.Teams)
	document.LocationsText = catalog.SplitComicList(info.Locations)
	document.WritersExact = writers
	document.CharactersExact = catalog.SplitComicList(info.Characters)
	document.ComicText = strings.Join(nonEmptyStrings([]string{
		info.Summary, info.Notes, info.SeriesGroup, publisher, imprint, comicFormat,
		storyArc, strings.Join(artists, " "),
	}), " ")
}

func singleComicList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return []string{strings.TrimSpace(value)}
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func appendUniqueFold(base []string, extra ...string) []string {
	result := append([]string(nil), base...)
	seen := make(map[string]struct{}, len(result)+len(extra))
	for _, value := range result {
		seen[strings.ToLower(value)] = struct{}{}
	}
	for _, value := range extra {
		key := strings.ToLower(value)
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			result = append(result, value)
		}
	}
	return result
}

// setComicListFields заполняет lowercase *_raw и каноническое *_display поле
// по имени префикса (например, comicPublishers).
func setComicListFields(document *searchDocument, prefix string, values []string) {
	if len(values) == 0 {
		return
	}
	raw := lowerStrings(values)
	display := nonEmptyStrings(values)
	switch prefix {
	case "comicPublishers":
		document.PublishersRaw, document.PublishersDisplay = raw, display
	case "comicImprints":
		document.ImprintsRaw, document.ImprintsDisplay = raw, display
	case "comicAgeRatings":
		document.AgeRatingsRaw, document.AgeRatingsDisplay = raw, display
	case "comicFormats":
		document.ComicFormatsRaw, document.ComicFormatsDisplay = raw, display
	case "comicStoryArcs":
		document.StoryArcsRaw, document.StoryArcsDisplay = raw, display
	case "comicCharacters":
		document.CharactersRaw, document.CharactersDisplay = raw, display
	case "comicTeams":
		document.TeamsRaw, document.TeamsDisplay = raw, display
	case "comicLocations":
		document.LocationsRaw, document.LocationsDisplay = raw, display
	case "comicWriters":
		document.WritersRaw, document.WritersDisplay = raw, display
	case "comicArtists":
		document.ArtistsRaw, document.ArtistsDisplay = raw, display
	case "comicInkers":
		document.InkersRaw, document.InkersDisplay = raw, display
	case "comicColorists":
		document.ColoristsRaw, document.ColoristsDisplay = raw, display
	case "comicLetterers":
		document.LetterersRaw, document.LetterersDisplay = raw, display
	case "comicEditors":
		document.EditorsRaw, document.EditorsDisplay = raw, display
	case "comicTranslators":
		document.TranslatorsRaw, document.TranslatorsDisplay = raw, display
	}
}

// duplicateKeyForPublication вычисляет стабильный ключ группы дубликатов:
// нормализованное название + нормализованный язык + полный состав авторов без
// учёта порядка. Библиотека, серия, год, ISBN, рейтинг, жанры, формат и
// доступность файла намеренно не учитываются. Компоненты кодируются с длинами
// (чтобы исключить неоднозначность конкатенации) и хешируются SHA-256, чтобы
// в индексе не хранить длинную составную строку.
func duplicateKeyForPublication(publication catalog.Publication) string {
	title := normalizeDuplicateKeyComponent(publication.Title)
	language := normalizeLanguageCode(publication.Language)

	authorKeys := make([]string, 0, len(publication.Authors))
	for _, author := range publication.Authors {
		name := normalizeDuplicateKeyComponent(author.Name)
		if name != "" {
			authorKeys = append(authorKeys, name)
		}
	}
	slices.Sort(authorKeys)

	var encoded strings.Builder
	writeDuplicateKeyComponent(&encoded, title)
	writeDuplicateKeyComponent(&encoded, language)
	for _, authorKey := range authorKeys {
		writeDuplicateKeyComponent(&encoded, authorKey)
	}
	sum := sha256.Sum256([]byte(encoded.String()))
	return hex.EncodeToString(sum[:])
}

// normalizeDuplicateKeyComponent приводит компонент ключа к каноническому виду:
// Unicode NFKC, нижний регистр, схлопывание пробелов.
func normalizeDuplicateKeyComponent(value string) string {
	value = norm.NFKC.String(value)
	value = strings.ToLower(value)
	return strings.Join(strings.Fields(value), " ")
}

// writeDuplicateKeyComponent записывает компонент с префиксом длины, чтобы
// разные наборы компонентов никогда не давали одинаковую конкатенацию.
func writeDuplicateKeyComponent(builder *strings.Builder, value string) {
	builder.WriteString(strconv.Itoa(len(value)))
	builder.WriteByte(':')
	builder.WriteString(value)
}

// uuidStrings переводит список UUID в строки для keyword-поля readUsers.
func uuidStrings(ids []uuid.UUID) []string {
	if len(ids) == 0 {
		return nil
	}
	values := make([]string, 0, len(ids))
	for _, id := range ids {
		values = append(values, id.String())
	}
	return values
}

// authorNames возвращает непустые имена авторов в исходном регистре
// (для *_display-полей и подсказок фильтров).
func authorNames(authors []catalog.Contributor) []string {
	names := make([]string, 0, len(authors))
	for _, author := range authors {
		if strings.TrimSpace(author.Name) != "" {
			names = append(names, author.Name)
		}
	}
	return names
}

// nonEmptyStrings отбрасывает значения, состоящие только из пробелов
// (для *_display-полей фасетов: пустые значения не должны попадать в подсказки).
func nonEmptyStrings(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			result = append(result, value)
		}
	}
	return result
}

// lowerStrings приводит значения к нижнему регистру и обрезает пробелы
// (для *_raw-полей точных фильтров-подстрок).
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

// normalizedGenres нормализует значения жанров тем же ключом, что хранится
// в publication_genre_inputs/raw_genres и приходит в фильтре запроса.
func normalizedGenres(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = genres.Normalize(value)
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

// normalizeSearchISBN приводит ISBN к каноническому виду: верхний регистр
// (для 'X' в ISBN-10) и только цифры с 'X'. Дефисы, пробелы и прочий
// мусор из записей каталога выбрасываются, чтобы isbn=... совпадал
// независимо от оформления.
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

// normalizeLanguageCode сводит трёхбуквенные коды (ISO 639-2/639-2T/B) и
// полные названия языков к двухбуквенным ISO 639-1. Неизвестные значения
// возвращаются в нижнем регистре как есть — они попадут под стандартный
// анализатор.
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

// analyzerKeyForLanguage выбирает языковой анализатор Bleve по нормализованному
// коду языка. Языки с иероглифной письменностью (zh/ko/ja) обслуживает
// общий cjk-анализатор.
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

// searchFieldSpec — поле полнотекстового поиска и его вес в ранжировании.
type searchFieldSpec struct {
	field string
	boost float64
}

// searchExactFields — нестеммированные lowercase-поля (точная словоформа):
// различают «кальи» и «кали/калу», а также служат для prefix-поиска.
var searchExactFields = []searchFieldSpec{
	{"title_exact", 20},
	{"authors_exact", 5},
	{"series_exact", 2},
	{"keywords_exact", 1},
	{"comicWriters_exact", 3},
	{"comicCharacters_exact", 3},
}

// searchTextFields — стеммированные и общие текстовые поля. Текст публикации
// живёт только в языковой группе её языка, поэтому запрос ищет по всем полям
// сразу: термы несовпадающих языков просто не найдутся. Веса задают
// приоритет: название важнее автора, серии и ключевых слов.
var searchTextFields = []searchFieldSpec{
	{"title", 5},
	{"authors", 1.2},
	{"series", 0.8},
	{"keywords", 0.5},
	{"title_ru", 5},
	{"title_en", 5},
	{"title_de", 5},
	{"title_es", 5},
	{"title_cjk", 5},
	{"authors_ru", 1.2},
	{"authors_en", 1.2},
	{"authors_de", 1.2},
	{"authors_es", 1.2},
	{"authors_cjk", 1.2},
	{"series_ru", 0.8},
	{"series_en", 0.8},
	{"series_de", 0.8},
	{"series_es", 0.8},
	{"series_cjk", 0.8},
	{"genres", 0.2},
	{"keywords_ru", 0.5},
	{"keywords_en", 0.5},
	{"keywords_de", 0.5},
	{"keywords_es", 0.5},
	{"keywords_cjk", 0.5},
	{"comicText", 1},
	{"comicStoryArcs", 1.5},
	{"comicCharacters", 1.5},
	{"comicTeams", 0.8},
	{"comicLocations", 0.8},
}

// Полевые наборы для расширенного поиска (OpenSearch): название и имена
// авторов/контрибьюторов ищутся теми же токенами и prefix-правилом, но
// только по соответствующим полям индекса.
var titleSearchExactFields = []searchFieldSpec{
	{"title_exact", 20},
}

var titleSearchTextFields = []searchFieldSpec{
	{"title", 5},
	{"title_ru", 5},
	{"title_en", 5},
	{"title_de", 5},
	{"title_es", 5},
	{"title_cjk", 5},
}

var authorSearchExactFields = []searchFieldSpec{
	{"authors_exact", 5},
}

var authorSearchTextFields = []searchFieldSpec{
	{"authors", 1.2},
	{"authors_ru", 1.2},
	{"authors_en", 1.2},
	{"authors_de", 1.2},
	{"authors_es", 1.2},
	{"authors_cjk", 1.2},
}

// Search выполняет полнотекстовый поиск по индексу без дедупликации.
// Возвращает ID страницы результатов и keyset-курсор следующей страницы
// (пустой, если страница последняя).
func (engine *Engine) Search(
	ctx context.Context,
	publicationQuery catalog.PublicationQuery,
) ([]uuid.UUID, string, error) {
	ids, nextCursor, _, err := engine.SearchWithTotal(ctx, publicationQuery)
	return ids, nextCursor, err
}

// SearchWithTotal — как Search, дополнительно возвращает общее число
// совпадений Bleve (дешёвое значение из результата поиска).
func (engine *Engine) SearchWithTotal(
	ctx context.Context,
	publicationQuery catalog.PublicationQuery,
) ([]uuid.UUID, string, int, error) {
	root := buildSearchQuery(publicationQuery)
	cursor, err := decodeSearchCursor(publicationQuery)
	if err != nil {
		return nil, "", 0, err
	}

	// Курсорная пагинация идёт через SearchAfter с нулевым OFFSET;
	// номерные страницы (back-compat) — через OFFSET без SearchAfter.
	offset := publicationQuery.Offset
	if cursor != nil {
		offset = 0
	}
	request := bleve.NewSearchRequestOptions(root, publicationQuery.PageSize+1, offset, false)
	request.SortBy(sortOrder(publicationQuery))
	// Скоринг отключаем везде, кроме сортировки по релевантности: searchers
	// перестают читать norms на каждый документ, а конъюнкция/дизъюнкция
	// переходят на оптимизированный путь без скоринга. Замерено на 500 тыс.
	// документов: пустая выдача 2.7 мс -> 0.3 мс, плотные фильтры ~4%.
	if publicationQuery.Sort != catalog.PublicationSortRelevance {
		request.Score = bleve.ScoreNone
	}
	if cursor != nil {
		request.SearchAfter = cursor.After
	}

	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()

	if publicationQuery.HideRead && !engine.schemaHasReadUsers {
		logger().WarnContext(ctx, "search index has an older schema without read markers; run POST /api/v1/search/reindex without libraryId to rebuild it")
		return nil, "", 0, ErrIndexSchemaMismatchReadUsers
	}
	if len(publicationQuery.ReadingStatuses) > 0 && !engine.schemaHasReadingStatus {
		logger().WarnContext(ctx, "search index has an older schema without reading status markers; run POST /api/v1/search/reindex without libraryId to rebuild it")
		return nil, "", 0, ErrIndexSchemaMismatchReadingStatus
	}
	if !publicationQuery.Comic.Empty() && !engine.schemaHasComicInfo {
		logger().WarnContext(ctx, "search index has an older schema without comic metadata fields; run POST /api/v1/search/reindex without libraryId to rebuild it")
		return nil, "", 0, ErrIndexSchemaMismatchComic
	}

	start := time.Now()
	result, err := engine.index.SearchInContext(ctx, request)
	if err != nil {
		logger().ErrorContext(ctx, "Bleve search failed", "error", err)
		return nil, "", 0, fmt.Errorf("search Bleve index: %w", err)
	}
	if log := logger(); log.Enabled(ctx, slog.LevelDebug) {
		log.DebugContext(ctx, "search executed",
			"query", truncateQuery(publicationQuery.Search),
			"page_size", publicationQuery.PageSize,
			"hits", len(result.Hits),
			"duration", time.Since(start),
		)
	}

	hasMore := len(result.Hits) > publicationQuery.PageSize
	nextCursor := ""
	if hasMore {
		nextCursor = encodeSearchCursor(publicationQuery,
			searchAfterValues(publicationQuery.Sort, result.Hits[publicationQuery.PageSize-1]))
	}
	ids := make([]uuid.UUID, 0, min(len(result.Hits), publicationQuery.PageSize))
	for _, hit := range result.Hits {
		if len(ids) >= publicationQuery.PageSize {
			break
		}
		id, err := uuid.Parse(hit.ID)
		if err != nil {
			return nil, "", 0, fmt.Errorf("parse search result ID %q: %w", hit.ID, err)
		}
		ids = append(ids, id)
	}
	return ids, nextCursor, int(result.Total), nil
}

// searchAfterValues возвращает значения сортировки хита для позиции
// продолжения (SearchAfter). Для сортировки по релевантности Bleve кладёт в
// Sort служебный литерал "_score" вместо значения (SortScore.Value), а
// SearchAfter ожидает скор строкой float — поэтому подставляем его вручную.
func searchAfterValues(sort catalog.PublicationSort, hit *search.DocumentMatch) []string {
	if sort != catalog.PublicationSortRelevance || len(hit.Sort) == 0 {
		return hit.Sort
	}
	values := slices.Clone(hit.Sort)
	values[0] = strconv.FormatFloat(hit.Score, 'g', -1, 64)
	return values
}

// duplicateGroup — группа копий с одинаковым duplicateKey. Порядок группы в
// выдаче определяется первым совпадением; representative заменяется на первую
// доступную копию, но группа при этом не перемещается.
type duplicateGroup struct {
	firstID     uuid.UUID // первая найденная копия (fallback-представитель)
	availableID uuid.UUID // первая доступная копия; uuid.Nil, если пока не найдена
	// resumeAfter — SearchAfter-позиция непосредственно перед первой копией
	// группы; из неё строится курсор продолжения на границе страницы.
	resumeAfter []string
}

// SearchDeduplicated выполняет поиск с группировкой дубликатов до пагинации.
// Возвращает ID представителей уникальных групп для запрошенной страницы,
// признак наличия следующей страницы и курсор продолжения (keyset-позицию
// последнего просмотренного хита).
//
// Алгоритм: исходный Bleve-запрос (все текстовые условия и фильтры применяются
// до группировки) выполняется порциями с текущей сортировкой и SearchAfter.
// По duplicateKey формируются уникальные группы в порядке первого совпадения.
// Представитель — первая копия с availability=available в текущем порядке;
// если доступных копий нет — первая найденная копия. Сканирование продолжается,
// пока не собраны offset+pageSize+1 групп и все группы страницы не получили
// представителя: если сначала найден missing, нужно досмотреть остальные
// копии группы, чтобы найти доступную или достоверно установить её отсутствие.
// В худшем случае (нет доступных копий) просматриваются все совпадения;
// весь результат в память не загружается — только уникальные группы.
//
// Продолжение по курсору начинается с позиции непосредственно перед первой
// копией первой группы за границей страницы (resumeAfter), поэтому группы,
// целиком попавшие в «перелёт» последней порции сканирования, не теряются.
// Теоретический крайний случай: копии одной группы, разнесённые дальше
// размера порции сканирования за границу страницы, приведут к повторной
// группе на следующей странице. На практике копии сортировочно смежны
// (одинаковый нормализованный заголовок), поэтому порция в 1000 хитов
// перекрывает группу с огромным запасом.
func (engine *Engine) SearchDeduplicated(
	ctx context.Context,
	publicationQuery catalog.PublicationQuery,
) ([]uuid.UUID, bool, string, error) {
	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()

	if !engine.schemaHasDuplicateKey {
		logger().WarnContext(ctx, "search index has an older schema without duplicate keys; run POST /api/v1/search/reindex without libraryId to rebuild it")
		return nil, false, "", ErrIndexSchemaMismatch
	}
	if publicationQuery.HideRead && !engine.schemaHasReadUsers {
		logger().WarnContext(ctx, "search index has an older schema without read markers; run POST /api/v1/search/reindex without libraryId to rebuild it")
		return nil, false, "", ErrIndexSchemaMismatchReadUsers
	}
	if len(publicationQuery.ReadingStatuses) > 0 && !engine.schemaHasReadingStatus {
		logger().WarnContext(ctx, "search index has an older schema without reading status markers; run POST /api/v1/search/reindex without libraryId to rebuild it")
		return nil, false, "", ErrIndexSchemaMismatchReadingStatus
	}
	if !publicationQuery.Comic.Empty() && !engine.schemaHasComicInfo {
		logger().WarnContext(ctx, "search index has an older schema without comic metadata fields; run POST /api/v1/search/reindex without libraryId to rebuild it")
		return nil, false, "", ErrIndexSchemaMismatchComic
	}

	cursor, err := decodeSearchCursor(publicationQuery)
	if err != nil {
		return nil, false, "", err
	}

	root := buildSearchQuery(publicationQuery)
	sorting := sortOrder(publicationQuery)
	pageSize := publicationQuery.PageSize
	// need — количество уникальных групп, достаточное для страницы и
	// достоверного hasMore (ещё одна группа за пределами страницы).
	offset := publicationQuery.Offset
	if cursor != nil {
		offset = 0
	}
	need := offset + pageSize + 1

	groups := make([]duplicateGroup, 0, need)
	groupIndex := make(map[string]int, need)

	var searchAfter []string
	if cursor != nil {
		searchAfter = cursor.After
	}
	exhausted := false
	searchStart := time.Now()
	scanned := 0
	for !exhausted {
		request := bleve.NewSearchRequestOptions(root, dedupScanSize, 0, false)
		request.SortBy(sorting)
		request.Fields = []string{duplicateKeyField, availabilityField}
		request.SearchAfter = searchAfter
		// Скоринг — только для сортировки по релевантности, см. Engine.Search.
		if publicationQuery.Sort != catalog.PublicationSortRelevance {
			request.Score = bleve.ScoreNone
		}

		result, err := engine.index.SearchInContext(ctx, request)
		if err != nil {
			logger().ErrorContext(ctx, "Bleve deduplicated search failed", "error", err)
			return nil, false, "", fmt.Errorf("search Bleve index: %w", err)
		}
		if len(result.Hits) < dedupScanSize {
			exhausted = true
		}
		if len(result.Hits) == 0 {
			break
		}
		scanned += len(result.Hits)

		for _, hit := range result.Hits {
			// Позиция до текущего хита: с неё продолжится сканирование,
			// если текущий хит окажется первой копией новой группы.
			hitPosition := searchAfterValues(publicationQuery.Sort, hit)
			availability, _ := hit.Fields[availabilityField].(string)
			if index, ok := groupIndex[storedFieldString(hit, duplicateKeyField)]; ok {
				group := &groups[index]
				if group.availableID == uuid.Nil && availability == availabilityValue {
					id, err := uuid.Parse(hit.ID)
					if err != nil {
						return nil, false, "", fmt.Errorf("parse search result ID %q: %w", hit.ID, err)
					}
					group.availableID = id
				}
				searchAfter = hitPosition
				continue
			}

			id, err := uuid.Parse(hit.ID)
			if err != nil {
				return nil, false, "", fmt.Errorf("parse search result ID %q: %w", hit.ID, err)
			}
			group := duplicateGroup{firstID: id, resumeAfter: searchAfter}
			if availability == availabilityValue {
				group.availableID = id
			}
			groupIndex[storedFieldString(hit, duplicateKeyField)] = len(groups)
			groups = append(groups, group)
			searchAfter = hitPosition
		}

		if len(groups) >= need && pageResolved(groups, offset+pageSize, exhausted) {
			break
		}
	}

	hasMore := len(groups) > offset+pageSize
	start := min(offset, len(groups))
	end := min(start+pageSize, len(groups))
	ids := make([]uuid.UUID, 0, end-start)
	for _, group := range groups[start:end] {
		if group.availableID != uuid.Nil {
			ids = append(ids, group.availableID)
		} else {
			ids = append(ids, group.firstID)
		}
	}
	nextCursor := ""
	if hasMore {
		// Курсор — позиция НЕПОСРЕДСТВЕННО ПЕРЕД первой копией первой
		// группы за границей страницы: продолжение заново увидит её с
		// первой копии. Курсор после последнего просканированного хита
		// терял бы группы, целиком попавшие в «перелёт» последней порции.
		nextCursor = encodeSearchCursor(publicationQuery, groups[offset+pageSize].resumeAfter)
	}
	if log := logger(); log.Enabled(ctx, slog.LevelDebug) {
		log.DebugContext(ctx, "deduplicated search executed",
			"query", truncateQuery(publicationQuery.Search),
			"page_size", pageSize,
			"groups", len(groups),
			"scanned", scanned,
			"duration", time.Since(searchStart),
		)
	}
	return ids, hasMore, nextCursor, nil
}

// pageResolved проверяет, что все группы до position (граница запрошенной
// страницы) получили представителя: либо найдена доступная копия, либо
// совпадения закончились и fallback-представитель окончателен.
func pageResolved(groups []duplicateGroup, position int, exhausted bool) bool {
	if exhausted {
		return true
	}
	position = min(position, len(groups))
	for index := 0; index < position; index++ {
		if groups[index].availableID == uuid.Nil {
			return false
		}
	}
	return true
}

// storedFieldString безопасно читает строковое поле из hit.Fields:
// несохранённое или нетипизированное значение даёт пустую строку.
func storedFieldString(hit *search.DocumentMatch, field string) string {
	value, _ := hit.Fields[field].(string)
	return value
}

// filterValueFields сопоставляет логическое поле фильтра полю индекса,
// по которому строится фасет значений подсказок.
var filterValueFields = map[catalog.FilterValueField]string{
	catalog.FilterValueLanguages: "language",
	catalog.FilterValueAuthors:   "authors_display",
	catalog.FilterValueSeries:    "series_display",
	catalog.FilterValueGenres:    "genres_display",
	catalog.FilterValueKeywords:  "keywords_display",
	catalog.FilterValueFormats:   "format",

	catalog.FilterValueComicMediums:           "medium",
	catalog.FilterValueComicPublishers:        "comicPublishers_display",
	catalog.FilterValueComicImprints:          "comicImprints_display",
	catalog.FilterValueComicAgeRatings:        "comicAgeRatings_display",
	catalog.FilterValueComicFormats:           "comicFormats_display",
	catalog.FilterValueComicStoryArcs:         "comicStoryArcs_display",
	catalog.FilterValueComicCharacters:        "comicCharacters_display",
	catalog.FilterValueComicTeams:             "comicTeams_display",
	catalog.FilterValueComicLocations:         "comicLocations_display",
	catalog.FilterValueComicWriters:           "comicWriters_display",
	catalog.FilterValueComicArtists:           "comicArtists_display",
	catalog.FilterValueComicInkers:            "comicInkers_display",
	catalog.FilterValueComicColorists:         "comicColorists_display",
	catalog.FilterValueComicLetterers:         "comicLetterers_display",
	catalog.FilterValueComicEditors:           "comicEditors_display",
	catalog.FilterValueComicTranslators:       "comicTranslators_display",
	catalog.FilterValueComicIssueKinds:        "issueKinds",
	catalog.FilterValueComicReadingDirections: "readingDirections",
}

// filterMatchFields сопоставляет логическое поле фильтра «сырому»
// lowercase-полю индекса, по которому ищется подстрока ввода пользователя.
var filterMatchFields = map[catalog.FilterValueField]string{
	catalog.FilterValueLanguages: "language",
	catalog.FilterValueAuthors:   "authors_raw",
	catalog.FilterValueSeries:    "series_raw",
	catalog.FilterValueGenres:    "genres_raw",
	catalog.FilterValueKeywords:  "keywords_raw",
	catalog.FilterValueFormats:   "format",

	catalog.FilterValueComicMediums:           "medium",
	catalog.FilterValueComicPublishers:        "comicPublishers_raw",
	catalog.FilterValueComicImprints:          "comicImprints_raw",
	catalog.FilterValueComicAgeRatings:        "comicAgeRatings_raw",
	catalog.FilterValueComicFormats:           "comicFormats_raw",
	catalog.FilterValueComicStoryArcs:         "comicStoryArcs_raw",
	catalog.FilterValueComicCharacters:        "comicCharacters_raw",
	catalog.FilterValueComicTeams:             "comicTeams_raw",
	catalog.FilterValueComicLocations:         "comicLocations_raw",
	catalog.FilterValueComicWriters:           "comicWriters_raw",
	catalog.FilterValueComicArtists:           "comicArtists_raw",
	catalog.FilterValueComicInkers:            "comicInkers_raw",
	catalog.FilterValueComicColorists:         "comicColorists_raw",
	catalog.FilterValueComicLetterers:         "comicLetterers_raw",
	catalog.FilterValueComicEditors:           "comicEditors_raw",
	catalog.FilterValueComicTranslators:       "comicTranslators_raw",
	catalog.FilterValueComicIssueKinds:        "issueKinds",
	catalog.FilterValueComicReadingDirections: "readingDirections",
}

// FilterValues возвращает страницу значений фильтра (подсказки для UI).
// Глобальный список (без библиотеки) собирается перебором словаря термов —
// это десятки миллисекунд даже на холодном индексе. Список с фильтром по
// библиотеке требует фасета по документам Bleve и потому заметно дороже;
// результат кэшируется на уровне Service.
func (engine *Engine) FilterValues(
	ctx context.Context,
	filterQuery catalog.FilterValueQuery,
) (catalog.FilterValuePage, error) {
	field, ok := filterValueFields[filterQuery.Field]
	if !ok {
		return catalog.FilterValuePage{}, catalog.ValidationError("unsupported filter value field")
	}
	engine.indexMu.RLock()
	hasComicInfo := engine.schemaHasComicInfo
	engine.indexMu.RUnlock()
	if isComicFilterValueField(filterQuery.Field) && !hasComicInfo {
		return catalog.FilterValuePage{}, ErrIndexSchemaMismatchComic
	}
	if filterQuery.LibraryID == uuid.Nil && len(filterQuery.LibraryIDs) == 0 {
		return engine.filterValuesFromDictionary(filterQuery, field)
	}
	return engine.filterValuesFromFacet(ctx, filterQuery, field)
}

func isComicFilterValueField(field catalog.FilterValueField) bool {
	return strings.HasPrefix(string(field), "comic")
}

// filterValueMatches повторяет семантику match-режимов над lowercase-значением:
// prefix — ввод совпадает с началом любого слова значения («Абнетт» в
// «Дэн Абнетт»), contains — ввод встречается в любом месте.
func filterValueMatches(lowerValue string, filterQuery catalog.FilterValueQuery) bool {
	if filterQuery.Search == "" {
		return true
	}
	if filterQuery.Match == catalog.FilterValueMatchPrefix {
		return strings.HasPrefix(lowerValue, filterQuery.Search) ||
			strings.Contains(lowerValue, " "+filterQuery.Search)
	}
	return strings.Contains(lowerValue, filterQuery.Search)
}

// filterValuesFromDictionary собирает значения фильтра из кэшированного
// снимка словаря термов поля отображения, без поиска по документам и фасета.
// Счётчики словаря глобальные, поэтому путь применим только без фильтра по
// библиотеке. Снимок уже отсортирован по популярности — берём первые limit
// подходящих термов.
func (engine *Engine) filterValuesFromDictionary(
	filterQuery catalog.FilterValueQuery,
	field string,
) (catalog.FilterValuePage, error) {
	snapshot, err := engine.dictSnapshot(filterQuery.Field, field)
	if err != nil {
		return catalog.FilterValuePage{}, err
	}

	values := make([]string, 0, filterQuery.Limit)
	for _, term := range snapshot.terms {
		if !filterValueMatches(term.lower, filterQuery) {
			continue
		}
		values = append(values, term.term)
		if len(values) >= filterQuery.Limit {
			break
		}
	}
	return catalog.FilterValuePage{Items: values}, nil
}

// dictSnapshot возвращает снимок словаря термов поля, строя его при первом
// обращении после изменения индекса. Построение — полный перебор словаря
// Bleve (~секунда на большой библиотеке), поэтому результат кэшируется.
func (engine *Engine) dictSnapshot(filterField catalog.FilterValueField, field string) (*fieldDictSnapshot, error) {
	engine.dictMu.RLock()
	snapshot := engine.dictSnapshots[field]
	engine.dictMu.RUnlock()
	if snapshot != nil {
		return snapshot, nil
	}

	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()

	// Повторная проверка: снимок мог построить параллельный запрос.
	engine.dictMu.RLock()
	snapshot = engine.dictSnapshots[field]
	engine.dictMu.RUnlock()
	if snapshot != nil {
		return snapshot, nil
	}

	start := time.Now()
	dict, err := engine.index.FieldDict(field)
	if err != nil {
		logger().Error("Bleve field dictionary open failed", "field", field, "error", err)
		return nil, fmt.Errorf("search filter values %q: %w", filterField, err)
	}
	defer dict.Close()

	terms := make([]dictTerm, 0, 1024)
	for {
		entry, err := dict.Next()
		if err != nil {
			return nil, fmt.Errorf("search filter values %q: %w", filterField, err)
		}
		if entry == nil {
			break
		}
		term := strings.TrimSpace(entry.Term)
		if term == "" {
			continue
		}
		terms = append(terms, dictTerm{term: term, lower: strings.ToLower(term), count: entry.Count})
	}
	slices.SortFunc(terms, func(a, b dictTerm) int {
		if a.count != b.count {
			if a.count > b.count {
				return -1
			}
			return 1
		}
		return strings.Compare(a.term, b.term)
	})
	snapshot = &fieldDictSnapshot{terms: terms}

	engine.dictMu.Lock()
	if engine.dictSnapshots == nil {
		engine.dictSnapshots = make(map[string]*fieldDictSnapshot)
	}
	engine.dictSnapshots[field] = snapshot
	engine.dictMu.Unlock()

	logger().Debug("filter values dictionary snapshot built",
		"field", field, "terms", len(terms), "duration", time.Since(start))
	return snapshot, nil
}

// filterValuesFromFacet собирает значения фильтра фасетом Bleve по документам
// выбранной библиотеки. Фасет агрегирует все значения совпавших документов,
// поэтому у книги с несколькими авторами в выдачу протекают соавторы, не
// подходящие под запрос, — они отсекаются тем же предикатом, что и в
// словарном пути.
func (engine *Engine) filterValuesFromFacet(
	ctx context.Context,
	filterQuery catalog.FilterValueQuery,
	field string,
) (catalog.FilterValuePage, error) {
	matchField := filterMatchFields[filterQuery.Field]

	must := make([]query.Query, 0, 2)
	switch {
	case len(filterQuery.LibraryIDs) > 0:
		libraryQueries := make([]query.Query, 0, len(filterQuery.LibraryIDs))
		for _, libraryID := range filterQuery.LibraryIDs {
			libraryQueries = append(libraryQueries, termFilter("libraryId", libraryID.String()))
		}
		must = append(must, query.NewDisjunctionQuery(libraryQueries))
	case filterQuery.LibraryID != uuid.Nil:
		must = append(must, termFilter("libraryId", filterQuery.LibraryID.String()))
	default:
		must = append(must, bleve.NewMatchAllQuery())
	}
	if filterQuery.Search != "" {
		value := sanitizeWildcardValue(filterQuery.Search)
		if filterQuery.Match == catalog.FilterValueMatchPrefix {
			// Keyword-поле — один терм, поэтому дизъюнкция wildcard'ов: строка
			// начинается с ввода либо ввод идёт после пробела.
			first := bleve.NewWildcardQuery(value + "*")
			first.SetField(matchField)
			inner := bleve.NewWildcardQuery("* " + value + "*")
			inner.SetField(matchField)
			must = append(must, query.NewDisjunctionQuery([]query.Query{first, inner}))
		} else {
			wildcard := bleve.NewWildcardQuery("*" + value + "*")
			wildcard.SetField(matchField)
			must = append(must, wildcard)
		}
	} else {
		must = append(must, bleve.NewMatchAllQuery())
	}

	// Отсечение соавторов пост-фильтром уменьшает выдачу, поэтому при
	// поисковой строке фасет запрашивается с запасом.
	facetSize := filterQuery.Limit
	if filterQuery.Search != "" {
		facetSize *= 4
	}
	request := bleve.NewSearchRequestOptions(query.NewBooleanQuery(must, nil, nil), 0, 0, false)
	request.AddFacet(string(filterQuery.Field), bleve.NewFacetRequest(field, facetSize))

	engine.indexMu.RLock()
	defer engine.indexMu.RUnlock()

	result, err := engine.index.SearchInContext(ctx, request)
	if err != nil {
		logger().ErrorContext(ctx, "Bleve filter values query failed",
			"field", string(filterQuery.Field), "error", err)
		return catalog.FilterValuePage{}, fmt.Errorf("search filter values %q: %w", filterQuery.Field, err)
	}
	if log := logger(); log.Enabled(ctx, slog.LevelDebug) {
		log.DebugContext(ctx, "filter values queried",
			"field", string(filterQuery.Field),
			"library_id", filterQuery.LibraryID,
			"limit", filterQuery.Limit,
		)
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
		if !filterValueMatches(strings.ToLower(term.Term), filterQuery) {
			continue
		}
		values = append(values, term.Term)
	}
	return catalog.FilterValuePage{Items: values}, nil
}

// sanitizeWildcardValue вырезает символы wildcard-запроса из пользовательского
// ввода, чтобы ввод не мог расширить запрос за пределы подстроки поиска.
func sanitizeWildcardValue(value string) string {
	value = strings.ReplaceAll(value, "*", "")
	value = strings.ReplaceAll(value, "?", "")
	return value
}

// buildSearchQuery собирает Bleve-запрос из условий публикации: термы и диапазоны
// точных фильтров (libraryId, format, availability, language, isbn, year,
// rating) плюс disjunction полнотекстового поиска по всем языковым полям.
// Полнотекстовая часть для каждого поля — дизъюнкция полного match всей
// строки и prefix-match последнего слова, чтобы поиск работал по мере ввода
// («wizar» находит «wizard», «волшеб» — «волшебник»).
func buildSearchQuery(publicationQuery catalog.PublicationQuery) query.Query {
	must := make([]query.Query, 0, 3)
	if len(publicationQuery.LibraryIDs) != 0 {
		libraryQueries := make([]query.Query, 0, len(publicationQuery.LibraryIDs))
		for _, libraryID := range publicationQuery.LibraryIDs {
			libraryQuery := bleve.NewTermQuery(libraryID.String())
			libraryQuery.SetField("libraryId")
			libraryQueries = append(libraryQueries, libraryQuery)
		}
		must = append(must, orFilters(libraryQueries))
	}
	if len(publicationQuery.Formats) != 0 {
		formatQueries := make([]query.Query, 0, len(publicationQuery.Formats))
		for _, format := range publicationQuery.Formats {
			formatQueries = append(formatQueries, termFilter("format", format))
		}
		must = append(must, orFilters(formatQueries))
	}
	if publicationQuery.Availability != "" {
		must = append(must, termFilter("availability", publicationQuery.Availability))
	}
	if len(publicationQuery.Languages) != 0 {
		languageQueries := make([]query.Query, 0, len(publicationQuery.Languages))
		for _, language := range publicationQuery.Languages {
			languageQueries = append(languageQueries, termFilter("language", strings.ToLower(language)))
		}
		must = append(must, orFilters(languageQueries))
	}
	// Фильтры-списки: значения группы объединяются её операцией (OR по
	// умолчанию, AND — публикация обязана совпадать со всеми значениями).
	if len(publicationQuery.Authors) != 0 {
		must = append(must, combineFilters(publicationQuery.AuthorOperation, containsFilters("authors_raw", publicationQuery.Authors)))
	}
	if len(publicationQuery.Series) != 0 {
		must = append(must, combineFilters(publicationQuery.SeriesOperation, containsFilters("series_raw", publicationQuery.Series)))
	}
	if len(publicationQuery.Genres) != 0 {
		must = append(must, combineFilters(publicationQuery.GenreOperation, containsFilters("genres_raw", publicationQuery.Genres)))
	}
	if len(publicationQuery.Keywords) != 0 {
		must = append(must, combineFilters(publicationQuery.KeywordOperation, containsFilters("keywords_raw", publicationQuery.Keywords)))
	}
	if len(publicationQuery.ISBNs) != 0 {
		isbnQueries := make([]query.Query, 0, len(publicationQuery.ISBNs))
		for _, isbn := range publicationQuery.ISBNs {
			isbnQueries = append(isbnQueries, termFilter("isbn", isbn))
		}
		must = append(must, orFilters(isbnQueries))
	}
	if publicationQuery.Year != 0 {
		must = append(must, numericFilter("year", publicationQuery.Year, publicationQuery.Year))
	}
	if publicationQuery.YearMin != 0 || publicationQuery.YearMax != 0 {
		// Диапазон подразумевает известный год: в SQLite незаданный год —
		// NULL и выпадает из сравнений, поэтому в Bleve нижняя граница
		// поднимается до 1, отсекая проиндексированные нули. numericFilter
		// с max=0 трактует верхнюю границу как открытую.
		yearMin := publicationQuery.YearMin
		if yearMin == 0 {
			yearMin = 1
		}
		must = append(must, numericFilter("year", yearMin, publicationQuery.YearMax))
	}
	if publicationQuery.Rating != 0 {
		must = append(must, numericFilter("rating", publicationQuery.Rating, publicationQuery.Rating))
	}
	if publicationQuery.RatingMin != 0 {
		must = append(must, numericFilter("rating", publicationQuery.RatingMin, 0))
	}
	if !publicationQuery.Comic.Empty() {
		must = append(must, buildComicFilterQueries(publicationQuery.Comic)...)
	}

	var should []query.Query
	hasTextCondition := false
	if search := strings.TrimSpace(publicationQuery.Search); search != "" {
		textQuery, titleBoost := buildTextSearchQuery(search)
		must = append(must, textQuery)
		if titleBoost != nil {
			should = append(should, titleBoost)
		}
		hasTextCondition = true
	}
	if title := strings.TrimSpace(publicationQuery.SearchTitle); title != "" {
		textQuery, titleBoost := buildTextSearchQueryFields(title, titleSearchExactFields, titleSearchTextFields, true)
		must = append(must, textQuery)
		if titleBoost != nil {
			should = append(should, titleBoost)
		}
		hasTextCondition = true
	}
	if author := strings.TrimSpace(publicationQuery.SearchAuthor); author != "" {
		textQuery, _ := buildTextSearchQueryFields(author, authorSearchExactFields, authorSearchTextFields, false)
		must = append(must, textQuery)
		hasTextCondition = true
	}
	if contributor := strings.TrimSpace(publicationQuery.SearchContributor); contributor != "" {
		textQuery, _ := buildTextSearchQueryFields(contributor, authorSearchExactFields, authorSearchTextFields, false)
		must = append(must, textQuery)
		hasTextCondition = true
	}
	if !hasTextCondition {
		must = append(must, bleve.NewMatchAllQuery())
	}

	// Персональный фильтр hideRead: MustNot-терм по user ID в поле readUsers
	// (декорация из read_marks users.sqlite). Точная пагинация и search-after
	// курсор сохраняются — в отличие от пост-фильтрации страницы.
	var mustNot []query.Query
	if publicationQuery.HideRead {
		mustNot = append(mustNot, termFilter(readUsersField, publicationQuery.ReaderID.String()))
	}
	if len(publicationQuery.ReadingStatuses) > 0 {
		reader := publicationQuery.ReaderID.String()
		requested := make(map[string]bool, len(publicationQuery.ReadingStatuses))
		for _, status := range publicationQuery.ReadingStatuses {
			requested[status] = true
		}
		statusFields := []struct {
			status string
			field  string
		}{
			{catalog.ReadingStatusDone, readUsersField},
			{catalog.ReadingStatusWant, wantUsersField},
			{catalog.ReadingStatusReading, readingUsersField},
		}
		if requested[catalog.ReadingStatusNotStarted] {
			// notStarted — отсутствие любой из трёх меток; исключаем только
			// невыбранные явные статусы (выбранные остаются в выдаче).
			for _, entry := range statusFields {
				if !requested[entry.status] {
					mustNot = append(mustNot, termFilter(entry.field, reader))
				}
			}
		} else {
			disjuncts := make([]query.Query, 0, len(statusFields))
			for _, entry := range statusFields {
				if requested[entry.status] {
					disjuncts = append(disjuncts, termFilter(entry.field, reader))
				}
			}
			if len(disjuncts) > 0 {
				must = append(must, query.NewDisjunctionQuery(disjuncts))
			}
		}
	}
	return query.NewBooleanQuery(must, should, mustNot)
}

// buildComicFilterQueries переводит фильтры ComicInfo в Bleve-условия:
// среди разных полей — AND, внутри списка значений — OR по подстроке.
func buildComicFilterQueries(filter catalog.ComicIssueFilter) []query.Query {
	queries := make([]query.Query, 0, 12)
	if len(filter.Mediums) > 0 {
		mediumQueries := make([]query.Query, 0, len(filter.Mediums))
		for _, medium := range filter.Mediums {
			mediumQueries = append(mediumQueries, termFilter("medium", string(medium)))
		}
		queries = append(queries, orFilters(mediumQueries))
	}
	listFilters := []struct {
		field  string
		values []string
	}{
		{"comicPublishers_raw", filter.Publishers},
		{"comicImprints_raw", filter.Imprints},
		{"comicAgeRatings_raw", filter.AgeRatings},
		{"comicFormats_raw", filter.Formats},
		{"comicStoryArcs_raw", filter.StoryArcs},
		{"comicCharacters_raw", filter.Characters},
		{"comicTeams_raw", filter.Teams},
		{"comicLocations_raw", filter.Locations},
		{"comicWriters_raw", filter.Writers},
		{"comicArtists_raw", filter.Artists},
		{"comicInkers_raw", filter.Inkers},
		{"comicColorists_raw", filter.Colorists},
		{"comicLetterers_raw", filter.Letterers},
		{"comicEditors_raw", filter.Editors},
		{"comicTranslators_raw", filter.Translators},
	}
	for _, item := range listFilters {
		if len(item.values) > 0 {
			queries = append(queries, orFilters(containsFilters(item.field, item.values)))
		}
	}
	if len(filter.IssueKinds) > 0 {
		kindQueries := make([]query.Query, 0, len(filter.IssueKinds))
		for _, kind := range filter.IssueKinds {
			kindQueries = append(kindQueries, termFilter("issueKinds", string(kind)))
		}
		queries = append(queries, orFilters(kindQueries))
	}
	if len(filter.ReadingDirections) > 0 {
		directionQueries := make([]query.Query, 0, len(filter.ReadingDirections))
		for _, direction := range filter.ReadingDirections {
			directionQueries = append(directionQueries, termFilter("readingDirections", string(direction)))
		}
		queries = append(queries, orFilters(directionQueries))
	}
	if filter.SpecialOnly {
		// Часть выпусков (ComicInfo IssueKind или старый парсер) имеет
		// special/one_shot без выставленного флага is_special.
		queries = append(queries, orFilters([]query.Query{
			termFilter("isSpecial", "true"),
			termFilter("issueKinds", string(catalog.ComicIssueSpecial)),
			termFilter("issueKinds", string(catalog.ComicIssueOneShot)),
		}))
	}
	return queries
}

// searchPrefixMinLength — минимальная длина последнего слова запроса, при
// которой включается prefix-match: однобуквенный префикс матчит слишком
// много термов словаря и превращает запрос в обход индекса.
const searchPrefixMinLength = 2

// searchStopWords — объединённый список стоп-слов поддерживаемых языковых
// анализаторов. Такие слова не индексируются в стеммированных полях и не
// должны становиться обязательными условиями AND-запроса («война и мир»).
var searchStopWords = buildSearchStopWords()

func buildSearchStopWords() analysis.TokenMap {
	words := analysis.NewTokenMap()
	for _, data := range [][]byte{
		ru.RussianStopWords,
		en.EnglishStopWords,
		de.GermanStopWords,
		es.SpanishStopWords,
	} {
		if err := words.LoadBytes(data); err != nil {
			panic(fmt.Sprintf("load search stop words: %v", err))
		}
	}
	return words
}

// buildTextSearchQuery строит полнотекстовую часть запроса: все значимые
// слова обязательны (AND), но каждое может совпасть в любом поле (название,
// автор, серия, ключевые слова). Последнее слово ищется ещё и по префиксу
// нестеммированных полей — для поиска по мере ввода. Второй результат —
// необязательный should-буст за точное совпадение полного названия.
func buildTextSearchQuery(search string) (query.Query, query.Query) {
	return buildTextSearchQueryFields(search, searchExactFields, searchTextFields, true)
}

// buildTextSearchQueryFields — общий конструктор полнотекстового условия по
// заданному набору полей; titleKeyBoost включает should-буст точного полного
// названия (имеет смысл только для поиска по названию).
func buildTextSearchQueryFields(
	search string,
	exactFields, textFields []searchFieldSpec,
	withTitleKey bool,
) (query.Query, query.Query) {
	tokens := searchQueryTokens(search)
	if len(tokens) == 0 {
		return bleve.NewMatchNoneQuery(), nil
	}
	conjuncts := make([]query.Query, 0, len(tokens))
	for index, token := range tokens {
		conjuncts = append(conjuncts, buildSearchTokenQueryFields(token, index == len(tokens)-1, exactFields, textFields))
	}
	var textQuery query.Query
	if len(conjuncts) == 1 {
		textQuery = conjuncts[0]
	} else {
		textQuery = query.NewConjunctionQuery(conjuncts)
	}

	var titleBoost query.Query
	if withTitleKey {
		if key := normalizeTitleKey(search); key != "" {
			term := bleve.NewTermQuery(key)
			term.SetField(titleKeyField)
			term.SetBoost(titleKeyBoost)
			titleBoost = term
		}
	}
	return textQuery, titleBoost
}

// buildSearchTokenQueryFields строит дизъюнкцию по заданным полям для одного
// слова. Точные поля ищут исходную словоформу (с prefix для последнего слова),
// стеммированные — морфологически близкие формы с меньшим весом.
func buildSearchTokenQueryFields(
	token string,
	last bool,
	exactFields, textFields []searchFieldSpec,
) query.Query {
	prefix := last && len([]rune(token)) >= searchPrefixMinLength
	disjuncts := make([]query.Query, 0, len(exactFields)+len(textFields))
	for _, spec := range exactFields {
		var fieldQuery query.Query
		if prefix {
			prefixQuery := bleve.NewPrefixQuery(token)
			prefixQuery.SetField(spec.field)
			prefixQuery.SetBoost(spec.boost)
			fieldQuery = prefixQuery
		} else {
			termQuery := bleve.NewTermQuery(token)
			termQuery.SetField(spec.field)
			termQuery.SetBoost(spec.boost)
			fieldQuery = termQuery
		}
		disjuncts = append(disjuncts, fieldQuery)
	}
	for _, spec := range textFields {
		matchQuery := bleve.NewMatchQuery(token)
		matchQuery.SetField(spec.field)
		matchQuery.SetBoost(spec.boost)
		disjuncts = append(disjuncts, matchQuery)
	}
	return query.NewDisjunctionQuery(disjuncts)
}

// searchQueryTokens разбивает поисковую строку на нормализованные токены:
// NFKC, lowercase, только буквы и цифры (как Unicode-токенайзер), без
// стоп-слов. Порядок сохраняется, последний токен используется для prefix.
func searchQueryTokens(search string) []string {
	normalized := norm.NFKC.String(search)
	tokens := make([]string, 0, 4)
	var current strings.Builder
	flush := func() {
		if current.Len() == 0 {
			return
		}
		token := strings.ToLower(current.String())
		current.Reset()
		if searchStopWords[token] {
			return
		}
		tokens = append(tokens, token)
	}
	for _, r := range normalized {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			current.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return tokens
}

// normalizeTitleKey приводит название к ключу точного совпадения: NFKC,
// lowercase, всё небуквенное/нецифровое становится одним пробелом.
func normalizeTitleKey(value string) string {
	normalized := norm.NFKC.String(value)
	var builder strings.Builder
	pendingSpace := false
	for _, r := range normalized {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if pendingSpace && builder.Len() > 0 {
				builder.WriteByte(' ')
			}
			builder.WriteRune(unicode.ToLower(r))
			pendingSpace = false
			continue
		}
		pendingSpace = true
	}
	return builder.String()
}

// termFilter создаёт точный term-запрос по полю (keyword-поля индекса).
func termFilter(field string, value string) query.Query {
	term := bleve.NewTermQuery(value)
	term.SetField(field)
	return term
}

// prefixFilter создаёт запрос по префиксу значения keyword-поля.
func prefixFilter(field string, prefix string) query.Query {
	p := bleve.NewPrefixQuery(prefix)
	p.SetField(field)
	return p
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

// containsFilters строит containsFilter для каждого значения фильтра-списка.
func containsFilters(field string, values []string) []query.Query {
	filters := make([]query.Query, 0, len(values))
	for _, value := range values {
		filters = append(filters, containsFilter(field, value))
	}
	return filters
}

// orFilters объединяет условия группы через OR. Единственное условие
// возвращается как есть — лишняя обёртка дизъюнкции только удорожает запрос.
func orFilters(filters []query.Query) query.Query {
	if len(filters) == 1 {
		return filters[0]
	}
	return query.NewDisjunctionQuery(filters)
}

// combineFilters объединяет условия группы операцией фильтра: AND — все
// условия обязаны совпасть, иначе (OR по умолчанию) — достаточно одного.
func combineFilters(operation catalog.FilterOperation, filters []query.Query) query.Query {
	if operation == catalog.FilterOperationAnd && len(filters) > 1 {
		return query.NewBooleanQuery(filters, nil, nil)
	}
	return orFilters(filters)
}

// numericFilter создаёт диапазонный запрос. max == 0 означает «только нижняя
// граница» (для RatingMin): верхняя граница не передаётся, и максимум
// считается эксклюзивным, чтобы диапазон оставался открытым.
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

// maximumInclusive возвращает признак инклюзивности максимума; для открытого
// сверху диапазона (maximum == nil) признак не передаётся Bleve.
func maximumInclusive(maximum *float64, inclusive bool) *bool {
	if maximum == nil {
		return nil
	}
	return &inclusive
}

// sortOrder возвращает поля сортировки Bleve: основное поле по запрошенному
// признаку (с минусом для desc) и «id» как тай-брейк, чтобы порядок был
// детерминированным при равных значениях сортировки. Тай-брейк идёт в том же
// направлении, что и основное поле, — как в SQLite-листинге
// (ORDER BY ... , id DESC для desc) и в снимке browseSnapshot (desc = обход
// массива с конца); только так выдача всех трёх путей совпадает на записях
// с равными ключами сортировки, а курсоры остаются взаимозаменяемыми.
// Сортировка по релевантности — исключение: скор всегда по убыванию,
// направление order задаёт лишь тай-брейк.
func sortOrder(publicationQuery catalog.PublicationQuery) []string {
	field := "id"
	tiebreak := "id"
	if publicationQuery.Order == catalog.SortOrderDescending {
		tiebreak = "-id"
	}
	switch publicationQuery.Sort {
	case catalog.PublicationSortTitle:
		field = "sortTitle"
	case catalog.PublicationSortCreatedAt:
		field = "createdAt"
	case catalog.PublicationSortRelevance:
		return []string{"-_score", tiebreak}
	}
	if publicationQuery.Order == catalog.SortOrderDescending {
		field = "-" + field
	}
	return []string{field, tiebreak}
}

// searchCursor — keyset-позиция поисковой выдачи. After хранит значения
// сортировки последнего отданного хита ([sortValue, id]) и передаётся
// Bleve как SearchAfter: следующая страница читается без глубокого OFFSET.
type searchCursor struct {
	Version          int                      `json:"v"`
	Sort             catalog.PublicationSort  `json:"sort"`
	Order            catalog.SortOrder        `json:"order"`
	Search           string                   `json:"search,omitempty"`
	LibraryIDs       []string                 `json:"libraryIds,omitempty"`
	Formats          []string                 `json:"formats,omitempty"`
	Availability     string                   `json:"availability,omitempty"`
	Languages        []string                 `json:"languages,omitempty"`
	Authors          []string                 `json:"authors,omitempty"`
	Series           []string                 `json:"series,omitempty"`
	Genres           []string                 `json:"genres,omitempty"`
	Keywords         []string                 `json:"keywords,omitempty"`
	ISBNs            []string                 `json:"isbns,omitempty"`
	AuthorOperation  catalog.FilterOperation  `json:"authorOp,omitempty"`
	SeriesOperation  catalog.FilterOperation  `json:"seriesOp,omitempty"`
	GenreOperation   catalog.FilterOperation  `json:"genreOp,omitempty"`
	KeywordOperation catalog.FilterOperation  `json:"keywordOp,omitempty"`
	Year             int                      `json:"year,omitempty"`
	YearMin          int                      `json:"yearMin,omitempty"`
	YearMax          int                      `json:"yearMax,omitempty"`
	Rating           int                      `json:"rating,omitempty"`
	RatingMin        int                      `json:"ratingMin,omitempty"`
	HideDuplicates   bool                     `json:"hideDup,omitempty"`
	Comic            catalog.ComicIssueFilter `json:"comic,omitempty"`
	After            []string                 `json:"after"`
}

// searchCursorVersion — версия протокола поискового курсора. Версия 2:
// фильтры-списки и операции групп.
const searchCursorVersion = 2

// decodeSearchCursor декодирует base64url(JSON) курсор пагинации и проверяет
// его версию, непустоту позиции и соответствие текущему набору условий.
func decodeSearchCursor(query catalog.PublicationQuery) (*searchCursor, error) {
	if query.Cursor == "" {
		return nil, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(query.Cursor)
	if err != nil {
		return nil, catalog.ValidationError("cursor is invalid")
	}
	var cursor searchCursor
	if err := json.Unmarshal(decoded, &cursor); err != nil || cursor.Version != searchCursorVersion || len(cursor.After) == 0 {
		return nil, catalog.ValidationError("cursor is invalid")
	}
	if err := cursor.matches(query); err != nil {
		return nil, err
	}
	return &cursor, nil
}

// matches отклоняет курсор, полученный под другим набором условий: продолжать
// выдачу можно только с теми же фильтрами и сортировкой.
func (cursor *searchCursor) matches(query catalog.PublicationQuery) error {
	if cursor.Sort != query.Sort || cursor.Order != query.Order ||
		cursor.Search != query.Search ||
		!slices.Equal(cursor.LibraryIDs, libraryIDStrings(query.LibraryIDs)) ||
		!slices.Equal(cursor.Formats, query.Formats) ||
		cursor.Availability != query.Availability ||
		!slices.Equal(cursor.Languages, query.Languages) ||
		!slices.Equal(cursor.Authors, query.Authors) ||
		!slices.Equal(cursor.Series, query.Series) ||
		!slices.Equal(cursor.Genres, query.Genres) ||
		!slices.Equal(cursor.Keywords, query.Keywords) ||
		!slices.Equal(cursor.ISBNs, query.ISBNs) ||
		cursor.AuthorOperation != query.AuthorOperation ||
		cursor.SeriesOperation != query.SeriesOperation ||
		cursor.GenreOperation != query.GenreOperation ||
		cursor.KeywordOperation != query.KeywordOperation ||
		cursor.Year != query.Year || cursor.YearMin != query.YearMin || cursor.YearMax != query.YearMax ||
		cursor.Rating != query.Rating || cursor.RatingMin != query.RatingMin ||
		cursor.HideDuplicates != query.HideDuplicates ||
		!cursor.Comic.Equal(query.Comic) {
		return catalog.ValidationError("cursor does not match the current query")
	}
	return nil
}

// libraryIDStrings переводит список библиотек фильтра в строковый вид
// для сравнения и сериализации курсора.
func libraryIDStrings(libraryIDs []uuid.UUID) []string {
	if len(libraryIDs) == 0 {
		return nil
	}
	values := make([]string, 0, len(libraryIDs))
	for _, libraryID := range libraryIDs {
		values = append(values, libraryID.String())
	}
	return values
}

// encodeSearchCursor кодирует позицию продолжения (значения сортировки
// последнего отданного хита) вместе с набором условий запроса. При сбое
// маршалинга возвращает пустую строку — клиент просто не получит следующую
// страницу по курсору.
func encodeSearchCursor(query catalog.PublicationQuery, after []string) string {
	if len(after) == 0 {
		return ""
	}
	cursor := searchCursor{
		Version:          searchCursorVersion,
		Sort:             query.Sort,
		Order:            query.Order,
		Search:           query.Search,
		LibraryIDs:       libraryIDStrings(query.LibraryIDs),
		Formats:          query.Formats,
		Availability:     query.Availability,
		Languages:        query.Languages,
		Authors:          query.Authors,
		Series:           query.Series,
		Genres:           query.Genres,
		Keywords:         query.Keywords,
		ISBNs:            query.ISBNs,
		AuthorOperation:  query.AuthorOperation,
		SeriesOperation:  query.SeriesOperation,
		GenreOperation:   query.GenreOperation,
		KeywordOperation: query.KeywordOperation,
		Year:             query.Year,
		YearMin:          query.YearMin,
		YearMax:          query.YearMax,
		Rating:           query.Rating,
		RatingMin:        query.RatingMin,
		HideDuplicates:   query.HideDuplicates,
		Comic:            query.Comic,
		After:            after,
	}
	encoded, err := json.Marshal(cursor)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(encoded)
}
