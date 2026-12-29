package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/genres"
)

// GenreResolver сопоставляет сырое значение жанра с каноническим ID.
type GenreResolver interface {
	Resolve(value string) (string, bool)
}

// Лимиты пагинации и поиска публикаций.
const (
	DefaultPublicationLimit = 50
	MaxPublicationLimit     = 200
	MaxPublicationSearch    = 500
	// MaxPublicationFilterValues — лимит значений одного фильтра-списка
	// (форматы, авторы, жанры и т.д.): защищает SQL/Bleve-запрос от
	// раздувания сотнями OR-условий.
	MaxPublicationFilterValues = 20
)

// FilterOperation — режим объединения нескольких значений одного фильтра:
// or — публикация совпадает хотя бы с одним значением (по умолчанию),
// and — со всеми сразу.
type FilterOperation string

// Допустимые режимы объединения значений фильтра.
const (
	FilterOperationOr  FilterOperation = "or"
	FilterOperationAnd FilterOperation = "and"
)

// PublicationSort — поле сортировки списка публикаций.
type PublicationSort string

// Допустимые поля сортировки публикаций.
const (
	PublicationSortID        PublicationSort = "id"
	PublicationSortTitle     PublicationSort = "title"
	PublicationSortCreatedAt PublicationSort = "createdAt"
	// PublicationSortRelevance — ранжирование по скору полнотекстового
	// совпадения (только поисковый endpoint; без поискового текста
	// деградирует в сортировку по id).
	PublicationSortRelevance PublicationSort = "relevance"
)

// SortOrder — направление сортировки.
type SortOrder string

// Допустимые направления сортировки.
const (
	SortOrderAscending  SortOrder = "asc"
	SortOrderDescending SortOrder = "desc"
)

// GenerationStatus — статус поколения импорта библиотеки.
type GenerationStatus string

// Статусы жизненного цикла поколения импорта.
const (
	GenerationStatusStaging   GenerationStatus = "staging"
	GenerationStatusPublished GenerationStatus = "published"
	GenerationStatusFailed    GenerationStatus = "failed"
	GenerationStatusArchived  GenerationStatus = "archived"
)

// ImportGeneration — поколение импорта: один проход импорта библиотеки
// с уникальным номером ревизии. История поколений переживает перезапуск
// процесса.
type ImportGeneration struct {
	ID          uuid.UUID        `json:"id"`
	LibraryID   uuid.UUID        `json:"libraryId"`
	Revision    int64            `json:"revision"`
	Status      GenerationStatus `json:"status"`
	Fingerprint string           `json:"fingerprint,omitempty"`
	// SkippedCount — пропущенные записи источника (DEL=1, фильтр форматов).
	SkippedCount int        `json:"skippedCount,omitempty"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
	Error        string     `json:"error,omitempty"`
}

// StatCount — агрегат «значение → количество» для статистики библиотеки.
type StatCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

// LibraryStats — агрегированная статистика библиотеки. Собирается тяжёлыми
// запросами по требованию, не кэшируется.
type LibraryStats struct {
	LibraryID      uuid.UUID         `json:"libraryId"`
	Publications   int64             `json:"publications"`
	AvailableFiles int64             `json:"availableFiles"`
	MissingFiles   int64             `json:"missingFiles"`
	Authors        int64             `json:"authors"`
	Series         int64             `json:"series"`
	Issues         int64             `json:"issues"`
	Formats        []StatCount       `json:"formats"`
	Languages      []StatCount       `json:"languages"`
	Genres         []StatCount       `json:"genres"`
	LastImport     *ImportGeneration `json:"lastImport,omitempty"`
}

// MediaFile — физический файл публикации: локатор (путь относительно
// корня библиотеки, архив и внутренний путь) плюс метаданные файла.
type MediaFile struct {
	ID            uuid.UUID `json:"id"`
	PublicationID uuid.UUID `json:"publicationId"`
	SourceItemKey string    `json:"sourceItemKey"`
	RelativePath  string    `json:"relativePath"`
	ArchivePath   string    `json:"archivePath,omitempty"`
	InnerPath     string    `json:"innerPath,omitempty"`
	Insno         int64     `json:"insno,omitempty"`
	ContainerKind string    `json:"containerKind,omitempty"`
	Format        string    `json:"format"`
	Size          int64     `json:"size"`
	Mtime         time.Time `json:"mtime"`
	// Hash — контентный хэш файла ("xxh64:<hex>"); заполняется фоновой
	// задачей library.hash_files, а не импортом (полное чтение файла
	// удвоило бы I/O сканирования). Второй слой идентичности для личных
	// данных чтения (перепривязка после переименования файла).
	Hash         string    `json:"hash,omitempty"`
	Availability string    `json:"availability"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// CoverSource — контекст извлечения обложки одного media-файла.
// Внешние обложки FLibrary/Heimdall: sidecar-ZIP <coversPath>/<архив>.zip
// с записью <FILE> (внутренний путь книги без расширения). В JSON не
// сериализуется.
type CoverSource struct {
	RootPath      string
	CoversPath    string
	SourceItemKey string
	Format        string
	Availability  string
	LibID         string
	ArchivePath   string
	InnerPath     string
	Mtime         time.Time
}

// Contributor — автор или иной участник публикации. CanonicalName —
// оригинальное написание, SortName — нормализованное для сортировки
// и фильтрации.
type Contributor struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	SortName string    `json:"sortName,omitempty"`
	Role     string    `json:"role"`
}

// Значения эффективного статуса чтения для фильтра каталога и умных списков.
const (
	ReadingStatusNotStarted = "notstarted"
	ReadingStatusWant       = "want"
	ReadingStatusReading    = "reading"
	ReadingStatusDone       = "done"
)

// Publication — книга или выпуск комикса. SourceItemKey — стабильный ключ
// записи в источнике, по нему выполняется upsert при импорте.
type Publication struct {
	ID            uuid.UUID  `json:"id"`
	LibraryID     uuid.UUID  `json:"libraryId"`
	GenerationID  *uuid.UUID `json:"generationId,omitempty"`
	SourceItemKey string     `json:"sourceItemKey"`
	Title         string     `json:"title"`
	SortTitle     string     `json:"sortTitle"`
	// Annotation — аннотация из метаданных файла (FB2 title-info/annotation,
	// EPUB dc:description), урезанная до разумного объёма при импорте.
	// У записей INPX-источников аннотации нет.
	Annotation string `json:"annotation,omitempty"`
	// AnnotationChecked — метаданные файла уже разбирались на предмет
	// аннотации (импорт folder-источника или фоновая задача
	// library.annotations): отличает «аннотации нет» от «ещё не
	// извлекалась». В JSON не сериализуется.
	AnnotationChecked bool          `json:"-"`
	Authors           []Contributor `json:"authors,omitempty"`
	Language          string        `json:"language,omitempty"`
	Genres            []string      `json:"genres,omitempty"`
	Keywords          []string      `json:"keywords,omitempty"`
	Year              int           `json:"year,omitempty"`
	Rating            int           `json:"rating,omitempty"`
	ISBN              string        `json:"isbn,omitempty"`
	SeriesName        string        `json:"seriesName,omitempty"`
	SeriesNumber      string        `json:"seriesNumber,omitempty"`
	File              *MediaFile    `json:"file,omitempty"`
	// ComicSeries и Comic заполняются комиксным сканером (M5). В JSON
	// списка публикаций серия не дублируется, метаданные выпуска отдаются
	// в карточке.
	ComicSeries *ComicSeries   `json:"-"`
	Comic       *ComicMetadata `json:"comic,omitempty"`
	CreatedAt   time.Time      `json:"createdAt"`
	UpdatedAt   time.Time      `json:"updatedAt"`

	// LibID — внешний идентификатор записи INPX (поле LIBID). Используется
	// для адресации внешних обложек <coversPath>/<LIBID>.<ext>; в JSON не
	// сериализуется.
	LibID string `json:"-"`
}

// PublicationQuery — параметры списка/поиска публикаций. Вызывающий код
// обязан пропустить значение через NormalizePublicationQuery перед
// передачей в хранилище.
type PublicationQuery struct {
	// LibraryIDs — фильтр по библиотекам (OR): пустой список — все библиотеки.
	LibraryIDs []uuid.UUID
	// Kind — фильтр по типу библиотеки ("books" или "comics"; пусто — все).
	Kind   LibraryKind
	Search string
	// SearchTitle/SearchAuthor/SearchContributor — условия расширенного
	// поиска по конкретному полю (OpenSearch/OPDS): полнотекстовая
	// токенизация как у Search, но только по полям названия или авторов.
	// В текущей схеме индекса автор и контрибьютор не разделены по ролям,
	// поэтому оба условия ищут по полям имён участников.
	SearchTitle       string
	SearchAuthor      string
	SearchContributor string
	// Фильтры-списки: несколько значений одного фильтра объединяются
	// операцией группы (по умолчанию OR). Между разными фильтрами всегда AND.
	Formats   []string
	Languages []string
	Authors   []string
	Series    []string
	Genres    []string
	Keywords  []string
	ISBNs     []string
	// Операции объединения значений внутри групп author/series/genre/keyword.
	// У форматов, языков и ISBN значение у публикации одно, поэтому AND
	// внутри них бессмысленен — они всегда OR.
	AuthorOperation  FilterOperation
	SeriesOperation  FilterOperation
	GenreOperation   FilterOperation
	KeywordOperation FilterOperation
	// Availability фильтрует по доступности файла: "available" или "missing"
	// (записи INPX-источников, ссылающиеся на отсутствующий архив).
	Availability string
	// HideDuplicates включает дедупликацию результатов поиска по ключу
	// «название + язык + полный состав авторов». Только поисковый endpoint.
	HideDuplicates bool
	// HideRead скрывает прочитанные пользователем ReaderID публикации
	// (статус done или fraction ≥ порога; проекция read_marks). Только
	// поисковый endpoint; ReaderID заполняется HTTP-слоем из сессии.
	HideRead bool
	// ReadingStatuses — фильтр по эффективному статусу чтения текущего
	// пользователя (notStarted/want/reading/done), OR внутри списка.
	// Пустой список — без фильтра.
	ReadingStatuses []string
	ReaderID        uuid.UUID
	// FilterIDs — персональное ограничение выдачи (IN) для SQLite-путей
	// поиска: pushdown выбранных статусов чтения. Заполняется search-сервисом,
	// из query-параметров не разбирается.
	FilterIDs []uuid.UUID
	// ExcludeIDs — персональное исключение публикаций из выдачи: read-set
	// пользователя для SQLite-путей поиска (pushdown NOT IN). Заполняется
	// search-сервисом, из query-параметров не разбирается.
	ExcludeIDs []uuid.UUID
	// Year — точный год издания; несовместим с диапазоном YearMin/YearMax.
	Year    int
	YearMin int
	YearMax int
	Rating  int
	// RatingMin — нижняя граница оценки («N и выше»).
	RatingMin int
	// Comic — фильтры по метаданным ComicInfo и comic_publication_metadata
	// для выпусков комиксов и манги.
	Comic    ComicIssueFilter
	Sort     PublicationSort
	Order    SortOrder
	Page     int
	PageSize int
	Cursor   string
	Offset   int
}

// NormalizePublicationQuery нормализует и валидирует параметры запроса
// публикаций: приводит фильтры к нижнему регистру, заполняет значения
// по умолчанию и рассчитывает Offset для постраничного режима. Вызывается
// на каждый запрос UI, поэтому логирование здесь отсутствует.
func NormalizePublicationQuery(query *PublicationQuery) error {
	query.Search = strings.TrimSpace(query.Search)
	if len(query.Search) > MaxPublicationSearch {
		return ValidationError(fmt.Sprintf("query must be at most %d characters", MaxPublicationSearch))
	}
	query.SearchTitle = strings.TrimSpace(query.SearchTitle)
	if len(query.SearchTitle) > MaxPublicationSearch {
		return ValidationError(fmt.Sprintf("title query must be at most %d characters", MaxPublicationSearch))
	}
	query.SearchAuthor = strings.TrimSpace(query.SearchAuthor)
	if len(query.SearchAuthor) > MaxPublicationSearch {
		return ValidationError(fmt.Sprintf("author query must be at most %d characters", MaxPublicationSearch))
	}
	query.SearchContributor = strings.TrimSpace(query.SearchContributor)
	if len(query.SearchContributor) > MaxPublicationSearch {
		return ValidationError(fmt.Sprintf("contributor query must be at most %d characters", MaxPublicationSearch))
	}

	query.Kind = LibraryKind(strings.ToLower(strings.TrimSpace(string(query.Kind))))
	if query.Kind != "" && !query.Kind.valid() {
		return ValidationError("kind must be \"books\" or \"comics\"")
	}
	var err error
	if query.LibraryIDs, err = normalizeLibraryIDs(query.LibraryIDs); err != nil {
		return err
	}
	lowerValue := func(value string) string { return strings.ToLower(strings.TrimSpace(value)) }
	if query.Formats, err = normalizeFilterValues("format", query.Formats, func(value string) string {
		return strings.TrimPrefix(lowerValue(value), ".")
	}); err != nil {
		return err
	}
	if query.Languages, err = normalizeFilterValues("language", query.Languages, lowerValue); err != nil {
		return err
	}
	if query.Authors, err = normalizeFilterValues("author", query.Authors, lowerValue); err != nil {
		return err
	}
	if query.Series, err = normalizeFilterValues("series", query.Series, lowerValue); err != nil {
		return err
	}
	if query.Genres, err = normalizeFilterValues("genre", query.Genres, genres.Normalize); err != nil {
		return err
	}
	if query.Keywords, err = normalizeFilterValues("keyword", query.Keywords, lowerValue); err != nil {
		return err
	}
	if query.ISBNs, err = normalizeFilterValues("isbn", query.ISBNs, normalizePublicationISBN); err != nil {
		return err
	}
	if query.AuthorOperation, err = normalizeFilterOperation("authorOperation", query.AuthorOperation); err != nil {
		return err
	}
	if query.SeriesOperation, err = normalizeFilterOperation("seriesOperation", query.SeriesOperation); err != nil {
		return err
	}
	if query.GenreOperation, err = normalizeFilterOperation("genreOperation", query.GenreOperation); err != nil {
		return err
	}
	if query.KeywordOperation, err = normalizeFilterOperation("keywordOperation", query.KeywordOperation); err != nil {
		return err
	}

	query.Availability = strings.ToLower(strings.TrimSpace(query.Availability))
	switch query.Availability {
	case "", "available", "missing":
	default:
		return ValidationError("availability must be \"available\" or \"missing\"")
	}
	if query.ReadingStatuses, err = normalizeReadingStatuses(query.ReadingStatuses); err != nil {
		return err
	}
	if query.Year < 0 {
		return ValidationError("year must be greater than or equal to 0")
	}
	if query.YearMin < 0 || query.YearMax < 0 {
		return ValidationError("year range must be greater than or equal to 0")
	}
	if query.Year != 0 && (query.YearMin != 0 || query.YearMax != 0) {
		return ValidationError("year cannot be combined with yearMin/yearMax")
	}
	if query.YearMin != 0 && query.YearMax != 0 && query.YearMin > query.YearMax {
		return ValidationError("yearMin must be less than or equal to yearMax")
	}
	if query.Rating < 0 || query.Rating > 10 {
		return ValidationError("rating must be between 0 and 10")
	}
	if query.RatingMin < 0 || query.RatingMin > 10 {
		return ValidationError("ratingMin must be between 0 and 10")
	}
	// Рейтинг в каталоге — 1..10, поэтому 0 означает «фильтр не задан»
	// и не участвует ни в валидации диапазона, ни в SQL-условиях.
	if query.Rating != 0 && query.RatingMin != 0 && query.Rating < query.RatingMin {
		return ValidationError("rating must be greater than or equal to ratingMin")
	}
	if err := normalizeComicIssueFilter(&query.Comic); err != nil {
		return err
	}

	// Sort/Order тоже чистим от пробелов: значения приходят из query-string,
	// где случайный %20 не должен превращать валидный запрос в 400-ю.
	// Lowercase не применяем: createdAt — camelCase.
	query.Sort = PublicationSort(strings.TrimSpace(string(query.Sort)))
	if query.Sort == "" {
		// Текстовый поиск без явной сортировки ранжируется по релевантности:
		// иначе точное совпадение тонет в выдаче, отсортированной по id.
		query.Sort = PublicationSortID
		if query.Search != "" || query.SearchTitle != "" ||
			query.SearchAuthor != "" || query.SearchContributor != "" {
			query.Sort = PublicationSortRelevance
		}
	}
	switch query.Sort {
	case PublicationSortID, PublicationSortTitle, PublicationSortCreatedAt, PublicationSortRelevance:
	default:
		return ValidationError("sort must be \"id\", \"title\", \"createdAt\" or \"relevance\"")
	}

	query.Order = SortOrder(strings.TrimSpace(string(query.Order)))
	if query.Order == "" {
		query.Order = SortOrderAscending
	}
	switch query.Order {
	case SortOrderAscending, SortOrderDescending:
	default:
		return ValidationError("order must be \"asc\" or \"desc\"")
	}

	// Пробелы в base64url не встречаются, поэтому трим курсора безопасен.
	query.Cursor = strings.TrimSpace(query.Cursor)
	if query.Cursor != "" {
		// Cursor mode используется для бесконечного скролла. Offset и номер страницы
		// в нём не применяются: следующая позиция полностью определяется cursor.
		query.Page = 0
		query.Offset = 0
	} else {
		if query.Page == 0 {
			query.Page = 1
		}
		if query.Page < 1 {
			return ValidationError("page must be greater than or equal to 1")
		}
		query.Offset = (query.Page - 1) * query.PageSize
	}

	if query.PageSize == 0 {
		query.PageSize = DefaultPublicationLimit
	}
	if query.PageSize < 1 || query.PageSize > MaxPublicationLimit {
		return ValidationError(fmt.Sprintf("pageSize must be between 1 and %d", MaxPublicationLimit))
	}
	return nil
}

// normalizeReadingStatuses приводит фильтр эффективного статуса чтения
// к нижнему регистру и проверяет допустимые значения.
func normalizeReadingStatuses(statuses []string) ([]string, error) {
	if len(statuses) == 0 {
		return nil, nil
	}
	seen := make(map[string]struct{}, len(statuses))
	normalized := make([]string, 0, len(statuses))
	for _, rawStatus := range statuses {
		status := strings.ToLower(strings.TrimSpace(rawStatus))
		if status == "" {
			continue
		}
		switch status {
		case ReadingStatusNotStarted, ReadingStatusWant, ReadingStatusReading, ReadingStatusDone:
		default:
			return nil, ValidationError("readingStatus must be \"notStarted\", \"want\", \"reading\" or \"done\"")
		}
		if _, exists := seen[status]; exists {
			continue
		}
		seen[status] = struct{}{}
		normalized = append(normalized, status)
	}
	return normalized, nil
}

// normalizeComicIssueFilter нормализует и валидирует фильтры ComicInfo.
func normalizeComicIssueFilter(filter *ComicIssueFilter) error {
	lowerValue := func(value string) string { return strings.ToLower(strings.TrimSpace(value)) }
	mediums := make([]string, 0, len(filter.Mediums))
	for _, medium := range filter.Mediums {
		mediums = append(mediums, string(medium))
	}
	normalizedMediums, err := normalizeFilterValues("medium", mediums, lowerValue)
	if err != nil {
		return err
	}
	filter.Mediums = filter.Mediums[:0]
	for _, medium := range normalizedMediums {
		switch ComicMedium(medium) {
		case ComicMediumComic, ComicMediumManga:
			filter.Mediums = append(filter.Mediums, ComicMedium(medium))
		default:
			return ValidationError("medium must be \"comic\" or \"manga\"")
		}
	}

	textFilters := []struct {
		name   string
		target *[]string
	}{
		{"publisher", &filter.Publishers},
		{"imprint", &filter.Imprints},
		{"ageRating", &filter.AgeRatings},
		{"comicFormat", &filter.Formats},
		{"storyArc", &filter.StoryArcs},
		{"character", &filter.Characters},
		{"team", &filter.Teams},
		{"location", &filter.Locations},
		{"writer", &filter.Writers},
		{"artist", &filter.Artists},
		{"inker", &filter.Inkers},
		{"colorist", &filter.Colorists},
		{"letterer", &filter.Letterers},
		{"editor", &filter.Editors},
		{"translator", &filter.Translators},
	}
	for _, item := range textFilters {
		values, err := normalizeFilterValues(item.name, *item.target, lowerValue)
		if err != nil {
			return err
		}
		*item.target = values
	}

	kinds := make([]string, 0, len(filter.IssueKinds))
	for _, kind := range filter.IssueKinds {
		kinds = append(kinds, string(kind))
	}
	normalizedKinds, err := normalizeFilterValues("issueKind", kinds, lowerValue)
	if err != nil {
		return err
	}
	filter.IssueKinds = filter.IssueKinds[:0]
	for _, kind := range normalizedKinds {
		if !ComicIssueKind(kind).Valid() {
			return ValidationError("invalid issueKind")
		}
		filter.IssueKinds = append(filter.IssueKinds, ComicIssueKind(kind))
	}

	directions := make([]string, 0, len(filter.ReadingDirections))
	for _, direction := range filter.ReadingDirections {
		directions = append(directions, string(direction))
	}
	normalizedDirections, err := normalizeFilterValues("readingDirection", directions, lowerValue)
	if err != nil {
		return err
	}
	filter.ReadingDirections = filter.ReadingDirections[:0]
	for _, direction := range normalizedDirections {
		if !ComicReadingDirection(direction).Valid() {
			return ValidationError("readingDirection must be \"ltr\" or \"rtl\"")
		}
		filter.ReadingDirections = append(filter.ReadingDirections, ComicReadingDirection(direction))
	}
	return nil
}

// normalizeFilterValues чистит значения фильтра-списка: применяет normalize
// к каждому элементу, отбрасывает пустые значения и дубликаты (порядок
// первых вхождений сохраняется) и проверяет лимит MaxPublicationFilterValues.
func normalizeFilterValues(name string, values []string, normalize func(string) string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	normalized := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = normalize(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		normalized = append(normalized, value)
	}
	if len(normalized) > MaxPublicationFilterValues {
		return nil, ValidationError(fmt.Sprintf("%s accepts at most %d values", name, MaxPublicationFilterValues))
	}
	return normalized, nil
}

// normalizeLibraryIDs чистит список библиотек фильтра: отбрасывает пустые
// UUID и дубликаты, проверяет лимит MaxPublicationFilterValues.
func normalizeLibraryIDs(libraryIDs []uuid.UUID) ([]uuid.UUID, error) {
	if len(libraryIDs) == 0 {
		return nil, nil
	}
	normalized := make([]uuid.UUID, 0, len(libraryIDs))
	seen := make(map[uuid.UUID]struct{}, len(libraryIDs))
	for _, libraryID := range libraryIDs {
		if libraryID == uuid.Nil {
			continue
		}
		if _, ok := seen[libraryID]; ok {
			continue
		}
		seen[libraryID] = struct{}{}
		normalized = append(normalized, libraryID)
	}
	if len(normalized) > MaxPublicationFilterValues {
		return nil, ValidationError(fmt.Sprintf("libraryId accepts at most %d values", MaxPublicationFilterValues))
	}
	return normalized, nil
}

// normalizeFilterOperation валидирует режим объединения значений фильтра:
// пустое значение — OR по умолчанию.
func normalizeFilterOperation(name string, operation FilterOperation) (FilterOperation, error) {
	operation = FilterOperation(strings.ToLower(strings.TrimSpace(string(operation))))
	switch operation {
	case "", FilterOperationOr:
		return FilterOperationOr, nil
	case FilterOperationAnd:
		return FilterOperationAnd, nil
	default:
		return "", ValidationError(fmt.Sprintf("%s must be \"or\" or \"and\"", name))
	}
}

// normalizePublicationISBN приводит ISBN к каноническому виду: оставляет
// только цифры и 'X' (контрольная цифра ISBN-10), удаляет дефисы и пробелы.
func normalizePublicationISBN(value string) string {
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

// FilterValueField — поле, по которому подсказываются значения фильтров.
type FilterValueField string

// Допустимые поля подсказок фильтров.
const (
	FilterValueLanguages FilterValueField = "languages"
	FilterValueAuthors   FilterValueField = "authors"
	FilterValueSeries    FilterValueField = "series"
	FilterValueGenres    FilterValueField = "genres"
	FilterValueKeywords  FilterValueField = "keywords"
	FilterValueFormats   FilterValueField = "formats"

	// Фасеты выпусков комиксов и манги (заполняются только у комиксных документов).
	FilterValueComicMediums           FilterValueField = "comicMediums"
	FilterValueComicPublishers        FilterValueField = "comicPublishers"
	FilterValueComicImprints          FilterValueField = "comicImprints"
	FilterValueComicAgeRatings        FilterValueField = "comicAgeRatings"
	FilterValueComicFormats           FilterValueField = "comicFormats"
	FilterValueComicStoryArcs         FilterValueField = "comicStoryArcs"
	FilterValueComicCharacters        FilterValueField = "comicCharacters"
	FilterValueComicTeams             FilterValueField = "comicTeams"
	FilterValueComicLocations         FilterValueField = "comicLocations"
	FilterValueComicWriters           FilterValueField = "comicWriters"
	FilterValueComicArtists           FilterValueField = "comicArtists"
	FilterValueComicInkers            FilterValueField = "comicInkers"
	FilterValueComicColorists         FilterValueField = "comicColorists"
	FilterValueComicLetterers         FilterValueField = "comicLetterers"
	FilterValueComicEditors           FilterValueField = "comicEditors"
	FilterValueComicTranslators       FilterValueField = "comicTranslators"
	FilterValueComicIssueKinds        FilterValueField = "comicIssueKinds"
	FilterValueComicReadingDirections FilterValueField = "comicReadingDirections"
)

// Лимиты подсказок значений фильтров. Верхняя граница запасом выше объёма
// автоподсказок: UI фоном выкачивает полные списки маленьких фасеток
// (языки, жанры) для выпадающих списков и отсечения несуществующих значений.
const (
	DefaultFilterValueLimit = 20
	MaxFilterValueLimit     = 2000
)

// FilterValueMatch — режим сопоставления поисковой подстроки со значениями
// фильтра: contains ищет подстроку в любом месте (автоподсказки), prefix —
// значения, у которых с неё начинается любое слово (алфавитная навигация:
// «Абнетт» находится под буквой «А» в «Дэн Абнетт»).
type FilterValueMatch string

// Допустимые режимы сопоставления подсказок фильтров.
const (
	FilterValueMatchContains FilterValueMatch = "contains"
	FilterValueMatchPrefix   FilterValueMatch = "prefix"
)

// FilterValueQuery — параметры подсказки значений фильтра (autocomplete).
type FilterValueQuery struct {
	Field     FilterValueField
	Search    string
	Match     FilterValueMatch
	LibraryID uuid.UUID
	// Kind — опциональный фильтр по типу библиотеки ("books" или "comics").
	Kind LibraryKind
	// LibraryIDs заполняется сервисом из Kind (не задаётся в HTTP напрямую).
	LibraryIDs []uuid.UUID
	Limit      int
}

// NormalizeFilterValueQuery нормализует и валидирует запрос подсказки
// значений фильтра.
func NormalizeFilterValueQuery(query *FilterValueQuery) error {
	switch query.Field {
	case FilterValueLanguages, FilterValueAuthors, FilterValueSeries, FilterValueGenres, FilterValueKeywords, FilterValueFormats,
		FilterValueComicMediums, FilterValueComicPublishers, FilterValueComicImprints, FilterValueComicAgeRatings,
		FilterValueComicFormats, FilterValueComicStoryArcs, FilterValueComicCharacters, FilterValueComicTeams,
		FilterValueComicLocations, FilterValueComicWriters, FilterValueComicArtists, FilterValueComicInkers,
		FilterValueComicColorists, FilterValueComicLetterers, FilterValueComicEditors, FilterValueComicTranslators,
		FilterValueComicIssueKinds, FilterValueComicReadingDirections:
	default:
		return ValidationError("unsupported filter value field")
	}
	query.Search = strings.ToLower(strings.TrimSpace(query.Search))
	if len(query.Search) > MaxPublicationSearch {
		return ValidationError(fmt.Sprintf("query must be at most %d characters", MaxPublicationSearch))
	}
	query.Kind = LibraryKind(strings.ToLower(strings.TrimSpace(string(query.Kind))))
	if query.Kind != "" && !query.Kind.valid() {
		return ValidationError("kind must be \"books\" or \"comics\"")
	}
	if query.Match == "" {
		query.Match = FilterValueMatchContains
	}
	if query.Match != FilterValueMatchContains && query.Match != FilterValueMatchPrefix {
		return ValidationError("match must be contains or prefix")
	}
	if query.Limit == 0 {
		query.Limit = DefaultFilterValueLimit
	}
	if query.Limit < 1 || query.Limit > MaxFilterValueLimit {
		return ValidationError(fmt.Sprintf("limit must be between 1 and %d", MaxFilterValueLimit))
	}
	return nil
}

// FilterValuePage — страница подсказанных значений фильтра.
type FilterValuePage struct {
	Items []string `json:"items"`
}

// AvailableBrowseQuery — параметры keyset-листинга дефолтного browse-режима
// (неудалённые публикации с доступным файлом активного поколения) по
// материализованной колонке available_format и частичным индексам
// сортировки. Format — опциональный фильтр по формату доступного файла,
// LibraryID — опциональный скоуп одной библиотеки (uuid.Nil — все).
// Позиция курсора — значение колонки сортировки и id последней отданной
// записи; HasCursor=false включает номерной режим (Offset).
type AvailableBrowseQuery struct {
	Sort      PublicationSort
	Order     SortOrder
	Format    string
	LibraryID uuid.UUID
	PageSize  int
	Offset    int
	// FilterIDs — персональное ограничение выдачи (pushdown IN фильтра
	// readingStatus): список подходит по выбранным статусам чтения.
	FilterIDs []uuid.UUID
	// ExcludeIDs — персональное исключение публикаций (read-set фильтра
	// hideRead): pushdown NOT IN чанками.
	ExcludeIDs []uuid.UUID
	HasCursor  bool
	AfterKey   string
	AfterID    uuid.UUID
}

// AvailableBrowsePage — страница идентификаторов дефолтного browse-режима:
// до PageSize идентификаторов в порядке сортировки, признак следующей
// страницы и позиция последней отданной записи для курсора.
type AvailableBrowsePage struct {
	IDs     []uuid.UUID
	HasMore bool
	LastKey string
	LastID  uuid.UUID
}

// PublicationPage — страница публикаций: элементы плюс данные пагинации
// (номер страницы или nextCursor для бесконечного скролла).
type PublicationPage struct {
	Items      []Publication `json:"items"`
	Page       int           `json:"page,omitempty"`
	PageSize   int           `json:"pageSize"`
	HasMore    bool          `json:"hasMore"`
	NextCursor string        `json:"nextCursor,omitempty"`
	// Total — общее число совпадений, если его удалось получить без
	// отдельного тяжёлого COUNT(*) (Bleve-пути); nil на SQLite-browse.
	Total *int `json:"total,omitempty"`
}

// AuthorFacet — автор активного каталога с числом доступных публикаций.
type AuthorFacet struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	SortName string    `json:"sortName"`
	Count    int64     `json:"count"`
}

// SeriesFacet — серия активного каталога с числом доступных публикаций.
type SeriesFacet struct {
	Name     string `json:"name"`
	SortName string `json:"sortName"`
	Count    int64  `json:"count"`
}

// GenreFacet — канонический жанр активного каталога с числом доступных
// публикаций.
type GenreFacet struct {
	ID    string `json:"id"`
	Count int64  `json:"count"`
}

// ErrAuthorNotFound / ErrSeriesNotFound — автор или серия отсутствуют в
// активном каталоге (навигация OPDS).
var (
	ErrAuthorNotFound = errors.New("author not found")
	ErrSeriesNotFound = errors.New("series not found")
)

// ScanIssueCode — код класса проблемы, зафиксированной при сканировании
// или импорте.
type ScanIssueCode string

// Допустимые коды проблем сканирования.
const (
	ScanIssueCodeFileInfo       ScanIssueCode = "file_info_error"
	ScanIssueCodeFileRead       ScanIssueCode = "file_read_error"
	ScanIssueCodeMetadataParse  ScanIssueCode = "metadata_parse_error"
	ScanIssueCodeINPXParse      ScanIssueCode = "inpx_parse_error"
	ScanIssueCodeArchiveMissing ScanIssueCode = "archive_missing"
	ScanIssueCodeDuplicate      ScanIssueCode = "duplicate_record"

	// Коды комиксного сканера (M6).
	ScanIssueCodeRootLevelFile         ScanIssueCode = "root_level_file"
	ScanIssueCodeParallelSeriesDir     ScanIssueCode = "parallel_series_directory"
	ScanIssueCodeMultipleSeriesInDir   ScanIssueCode = "multiple_series_in_directory"
	ScanIssueCodeMetadataDirConflict   ScanIssueCode = "metadata_directory_conflict"
	ScanIssueCodeMetadataValueConflict ScanIssueCode = "metadata_value_conflict"
	ScanIssueCodeUnparsedFilename      ScanIssueCode = "unparsed_filename"
	ScanIssueCodeDuplicateIssueNumber  ScanIssueCode = "duplicate_issue_number"
	ScanIssueCodeMissingIssueNumber    ScanIssueCode = "missing_issue_number"
	ScanIssueCodeArchiveReadError      ScanIssueCode = "archive_read_error"
	ScanIssueCodeComicInfoParseError   ScanIssueCode = "comicinfo_parse_error"
	ScanIssueCodeNoPages               ScanIssueCode = "no_pages"
)

// ScanIssue — запись о проблеме сканирования/импорта источника: файл или
// запись, с которыми возникли трудности, с человекочитаемым сообщением.
type ScanIssue struct {
	ID           uuid.UUID  `json:"id"`
	LibraryID    uuid.UUID  `json:"libraryId"`
	GenerationID *uuid.UUID `json:"generationId,omitempty"`
	Path         string     `json:"path"`
	Code         string     `json:"code"`
	Message      string     `json:"message,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
}

// ImportGenerationQuery — параметры списка поколений импорта библиотеки.
type ImportGenerationQuery struct {
	LibraryID uuid.UUID
	Page      int
	PageSize  int
	Offset    int
}

// NormalizeImportGenerationQuery нормализует и валидирует параметры списка
// поколений импорта: заполняет значения по умолчанию и рассчитывает Offset.
func NormalizeImportGenerationQuery(query *ImportGenerationQuery) error {
	if query.Page == 0 {
		query.Page = 1
	}
	if query.Page < 1 {
		return ValidationError("page must be greater than or equal to 1")
	}
	if query.PageSize == 0 {
		query.PageSize = DefaultPublicationLimit
	}
	if query.PageSize < 1 || query.PageSize > MaxPublicationLimit {
		return ValidationError(fmt.Sprintf("pageSize must be between 1 and %d", MaxPublicationLimit))
	}
	query.Offset = (query.Page - 1) * query.PageSize
	return nil
}

// ImportGenerationPage — страница поколений импорта.
type ImportGenerationPage struct {
	Items    []ImportGeneration `json:"items"`
	Page     int                `json:"page"`
	PageSize int                `json:"pageSize"`
	HasMore  bool               `json:"hasMore"`
	// Total — общее число поколений, подходящих под фильтр запроса.
	Total int `json:"total"`
}

// ScanIssueQuery — параметры списка записей о проблемах сканирования.
type ScanIssueQuery struct {
	LibraryID    uuid.UUID
	GenerationID uuid.UUID
	Codes        []string
	// ActiveOnly ограничивает выборку активным поколением библиотеки
	// (требует заданный LibraryID).
	ActiveOnly bool
	Page       int
	PageSize   int
	Offset     int
}

// NormalizeScanIssueQuery нормализует и валидирует параметры списка проблем
// сканирования: заполняет значения по умолчанию и рассчитывает Offset.
func NormalizeScanIssueQuery(query *ScanIssueQuery) error {
	if query.ActiveOnly && query.LibraryID == uuid.Nil {
		return ValidationError("libraryId is required with active=true")
	}
	codes, err := NormalizeScanIssueCodes(query.Codes)
	if err != nil {
		return err
	}
	query.Codes = codes
	if query.Page == 0 {
		query.Page = 1
	}
	if query.Page < 1 {
		return ValidationError("page must be greater than or equal to 1")
	}
	if query.PageSize == 0 {
		query.PageSize = DefaultPublicationLimit
	}
	if query.PageSize < 1 || query.PageSize > MaxPublicationLimit {
		return ValidationError(fmt.Sprintf("pageSize must be between 1 and %d", MaxPublicationLimit))
	}
	query.Offset = (query.Page - 1) * query.PageSize
	return nil
}

// ScanIssuePage — страница записей о проблемах сканирования.
type ScanIssuePage struct {
	Items    []ScanIssue `json:"items"`
	Page     int         `json:"page"`
	PageSize int         `json:"pageSize"`
	HasMore  bool        `json:"hasMore"`
	// Total — общее число записей, подходящих под фильтр запроса.
	Total int `json:"total"`
	// ByCode — сводка количества записей по кодам в рамках фильтров
	// библиотеки/поколения/active, без учёта фильтра Codes.
	ByCode map[string]int `json:"byCode,omitempty"`
}

// ImportResult — итог одного импорта библиотеки: созданное поколение и
// счётчики импортированных записей, проблем и пропусков.
type ImportResult struct {
	Generation    ImportGeneration `json:"generation"`
	ImportedCount int              `json:"importedCount"`
	IssueCount    int              `json:"issueCount"`
	// SkippedCount — количество пропущенных записей источника (удалённые,
	// отфильтрованные по формату и т.п.). Заполняется INPX-импортом.
	SkippedCount int `json:"skippedCount,omitempty"`
}

// AvailabilityRefreshResult — итог пересчёта доступности архивных файлов
// библиотеки (refresh availability).
type AvailabilityRefreshResult struct {
	LibraryID    uuid.UUID `json:"libraryId"`
	SetAvailable int64     `json:"setAvailable"`
	SetMissing   int64     `json:"setMissing"`
}

// FileOrigin — полный контекст происхождения media-файла: сам файл,
// библиотека-владелец и публикация. Используется диагностическим
// endpoint'ом origin.
type FileOrigin struct {
	File              MediaFile
	LibraryID         uuid.UUID
	LibraryName       string
	LibraryKind       LibraryKind
	LibrarySourceType SourceType
	LibraryRootPath   string
	PublicationID     uuid.UUID
	PublicationTitle  string
	PublicationLibID  string
}

// ImportStatus — живое состояние импорта библиотеки для наблюдения за
// прогрессом. Хранится в памяти процесса; история импортов переживает
// перезапуск в import_generations.
type ImportStatus struct {
	LibraryID     uuid.UUID        `json:"libraryId"`
	GenerationID  uuid.UUID        `json:"generationId"`
	Status        GenerationStatus `json:"status"`
	StartedAt     time.Time        `json:"startedAt"`
	FinishedAt    *time.Time       `json:"finishedAt,omitempty"`
	ImportedCount int              `json:"importedCount"`
	SkippedCount  int              `json:"skippedCount"`
	IssueCount    int              `json:"issueCount"`
	Error         string           `json:"error,omitempty"`
}

// ImportStatusPage — список живых состояний импортов (в памяти процесса).
type ImportStatusPage struct {
	Items []ImportStatus `json:"items"`
}

// ImportLibraryOptions — пользовательские опции импорта. Не-nil поля
// переопределяют значения по умолчанию.
type ImportLibraryOptions struct {
	Formats               []string `json:"formats,omitempty"`
	IncludeSubdirectories *bool    `json:"includeSubdirectories,omitempty"`
}

// ImportLibraryRequest — запрос на импорт библиотеки с её UUID и опциями.
type ImportLibraryRequest struct {
	LibraryID uuid.UUID            `json:"libraryId"`
	Options   ImportLibraryOptions `json:"options"`
}

// ImportOptions — нормализованные опции импорта, готовые к использованию
// импортёром (без указателей, с применёнными значениями по умолчанию).
type ImportOptions struct {
	Formats               []string
	IncludeSubdirectories bool
}

// DefaultImportOptions возвращает опции импорта по умолчанию: форматы
// «fb2», «epub», «txt», «md» и «pdf», обход подкаталогов включён.
func DefaultImportOptions() ImportOptions {
	return ImportOptions{
		Formats:               []string{"fb2", "epub", "txt", "md", "pdf"},
		IncludeSubdirectories: true,
	}
}

// NormalizedOptions приводит пользовательский запрос к нормализованным
// опциям импорта книжной библиотеки.
func (request ImportLibraryRequest) NormalizedOptions() (ImportOptions, error) {
	return request.NormalizedOptionsForKind(LibraryKindBooks)
}

// NormalizedOptionsForKind приводит запрос к опциям импорта для указанного
// типа библиотеки: для книг — fb2/epub/txt/md/pdf, для комиксов — cbz/cbr/cb7
// и обычные zip/rar/7z-архивы со сканами.
func (request ImportLibraryRequest) NormalizedOptionsForKind(kind LibraryKind) (ImportOptions, error) {
	options := DefaultImportOptions()
	if kind == LibraryKindComics {
		options.Formats = []string{"cbz", "cbr", "cb7", "zip", "rar", "7z"}
	}

	allowed := make(map[string]struct{}, len(options.Formats))
	for _, format := range options.Formats {
		allowed[format] = struct{}{}
	}
	if len(request.Options.Formats) != 0 {
		formats := make([]string, 0, len(request.Options.Formats))
		seen := make(map[string]struct{}, len(request.Options.Formats))
		for _, format := range request.Options.Formats {
			format = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(format)), ".")
			if _, ok := allowed[format]; !ok {
				if kind == LibraryKindComics {
					return ImportOptions{}, ValidationError("comic formats support only \"cbz\", \"cbr\", \"cb7\", \"zip\", \"rar\" and \"7z\"")
				}
				return ImportOptions{}, ValidationError("formats currently support only \"fb2\", \"epub\", \"txt\", \"md\" and \"pdf\"")
			}
			if _, duplicate := seen[format]; duplicate {
				continue
			}
			seen[format] = struct{}{}
			formats = append(formats, format)
		}
		options.Formats = formats
	}

	if request.Options.IncludeSubdirectories != nil {
		options.IncludeSubdirectories = *request.Options.IncludeSubdirectories
	}
	return options, nil
}

// PublicationImportSession — сессия импорта поколения: запись публикаций
// и проблем сканирования порциями (чанкованные коммиты освобождают writer
// между порциями) с финальным Commit/Rollback. Откат после закоммиченных
// чанков — не откат транзакции, а перепривязка записанных строк обратно
// к активному поколению. Реализация живёт в store-слое.
type PublicationImportSession interface {
	Generation() ImportGeneration
	AddPublication(ctx context.Context, publication Publication) error
	AddIssue(ctx context.Context, issue ScanIssue) error
	Commit(ctx context.Context) error
	Rollback(ctx context.Context) error
	ImportedCount() int
	IssueCount() int
}
