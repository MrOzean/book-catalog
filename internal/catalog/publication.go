package catalog

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Лимиты пагинации и поиска публикаций.
const (
	DefaultPublicationLimit = 50
	MaxPublicationLimit     = 200
	MaxPublicationSearch    = 500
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
	Availability  string    `json:"availability"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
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

// Publication — книга или выпуск комикса. SourceItemKey — стабильный ключ
// записи в источнике, по нему выполняется upsert при импорте.
type Publication struct {
	ID            uuid.UUID     `json:"id"`
	LibraryID     uuid.UUID     `json:"libraryId"`
	GenerationID  *uuid.UUID    `json:"generationId,omitempty"`
	SourceItemKey string        `json:"sourceItemKey"`
	Title         string        `json:"title"`
	SortTitle     string        `json:"sortTitle"`
	Authors       []Contributor `json:"authors,omitempty"`
	Language      string        `json:"language,omitempty"`
	Genres        []string      `json:"genres,omitempty"`
	Keywords      []string      `json:"keywords,omitempty"`
	Year          int           `json:"year,omitempty"`
	Rating        int           `json:"rating,omitempty"`
	ISBN          string        `json:"isbn,omitempty"`
	SeriesName    string        `json:"seriesName,omitempty"`
	SeriesNumber  string        `json:"seriesNumber,omitempty"`
	File          *MediaFile    `json:"file,omitempty"`
	CreatedAt     time.Time     `json:"createdAt"`
	UpdatedAt     time.Time     `json:"updatedAt"`

	// LibID — внешний идентификатор записи INPX (поле LIBID). Используется
	// для адресации внешних обложек <coversPath>/<LIBID>.<ext>; в JSON не
	// сериализуется.
	LibID string `json:"-"`
}

// PublicationQuery — параметры списка/поиска публикаций. Вызывающий код
// обязан пропустить значение через NormalizePublicationQuery перед
// передачей в хранилище.
type PublicationQuery struct {
	LibraryID uuid.UUID
	Search    string
	Format    string
	Language  string
	Author    string
	Series    string
	Genre     string
	Keyword   string
	ISBN      string
	// Availability фильтрует по доступности файла: "available" или "missing"
	// (записи INPX-источников, ссылающиеся на отсутствующий архив).
	Availability string
	// HideDuplicates включает дедупликацию результатов поиска по ключу
	// «название + язык + полный состав авторов». Только поисковый endpoint.
	HideDuplicates bool
	Year           int
	Rating         int
	RatingMin      int
	Sort           PublicationSort
	Order          SortOrder
	Page           int
	PageSize       int
	Cursor         string
	Offset         int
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
	query.Format = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(query.Format)), ".")
	query.Language = strings.ToLower(strings.TrimSpace(query.Language))
	query.Author = strings.ToLower(strings.TrimSpace(query.Author))
	query.Series = strings.ToLower(strings.TrimSpace(query.Series))
	query.Genre = strings.ToLower(strings.TrimSpace(query.Genre))
	query.Keyword = strings.ToLower(strings.TrimSpace(query.Keyword))
	query.ISBN = normalizePublicationISBN(query.ISBN)
	query.Availability = strings.ToLower(strings.TrimSpace(query.Availability))
	switch query.Availability {
	case "", "available", "missing":
	default:
		return ValidationError("availability must be \"available\" or \"missing\"")
	}
	if query.Year < 0 {
		return ValidationError("year must be greater than or equal to 0")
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

	// Sort/Order тоже чистим от пробелов: значения приходят из query-string,
	// где случайный %20 не должен превращать валидный запрос в 400-ю.
	// Lowercase не применяем: createdAt — camelCase.
	query.Sort = PublicationSort(strings.TrimSpace(string(query.Sort)))
	if query.Sort == "" {
		// Текстовый поиск без явной сортировки ранжируется по релевантности:
		// иначе точное совпадение тонет в выдаче, отсортированной по id.
		query.Sort = PublicationSortID
		if query.Search != "" {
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
	Limit     int
}

// NormalizeFilterValueQuery нормализует и валидирует запрос подсказки
// значений фильтра.
func NormalizeFilterValueQuery(query *FilterValueQuery) error {
	switch query.Field {
	case FilterValueLanguages, FilterValueAuthors, FilterValueSeries, FilterValueGenres, FilterValueKeywords, FilterValueFormats:
	default:
		return ValidationError("field must be languages, authors, series, genres, keywords or formats")
	}
	query.Search = strings.ToLower(strings.TrimSpace(query.Search))
	if len(query.Search) > MaxPublicationSearch {
		return ValidationError(fmt.Sprintf("query must be at most %d characters", MaxPublicationSearch))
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
// сортировки. Format — опциональный фильтр по формату доступного файла.
// Позиция курсора — значение колонки сортировки и id последней отданной
// записи; HasCursor=false включает номерной режим (Offset).
type AvailableBrowseQuery struct {
	Sort      PublicationSort
	Order     SortOrder
	Format    string
	PageSize  int
	Offset    int
	HasCursor bool
	AfterKey  string
	AfterID   uuid.UUID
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
}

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
	Page         int
	PageSize     int
	Offset       int
}

// NormalizeScanIssueQuery нормализует и валидирует параметры списка проблем
// сканирования: заполняет значения по умолчанию и рассчитывает Offset.
func NormalizeScanIssueQuery(query *ScanIssueQuery) error {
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
// «fb2» и «epub», обход подкаталогов включён.
func DefaultImportOptions() ImportOptions {
	return ImportOptions{
		Formats:               []string{"fb2", "epub"},
		IncludeSubdirectories: true,
	}
}

// NormalizedOptions приводит пользовательский запрос к нормализованным
// опциям импорта: форматы в нижнем регистре без точки, без дубликатов,
// только допустимые значения; не указанные поля заполняются значениями
// по умолчанию.
func (request ImportLibraryRequest) NormalizedOptions() (ImportOptions, error) {
	options := DefaultImportOptions()

	if len(request.Options.Formats) != 0 {
		formats := make([]string, 0, len(request.Options.Formats))
		seen := make(map[string]struct{}, len(request.Options.Formats))
		for _, format := range request.Options.Formats {
			format = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(format)), ".")
			if format != "fb2" && format != "epub" {
				return ImportOptions{}, ValidationError("formats currently support only \"fb2\" and \"epub\"")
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

// PublicationImportSession — сессия импорта поколения: буферизованная
// запись публикаций и проблем сканирования с финальным Commit/Rollback.
// Реализация живёт в store-слое и привязана к транзакции.
type PublicationImportSession interface {
	Generation() ImportGeneration
	AddPublication(ctx context.Context, publication Publication) error
	AddIssue(ctx context.Context, issue ScanIssue) error
	Commit(ctx context.Context) error
	Rollback() error
	ImportedCount() int
	IssueCount() int
}
