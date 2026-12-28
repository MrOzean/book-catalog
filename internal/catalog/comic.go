package catalog

import (
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ComicParserVersion — версия правил разбора имён и ComicInfo.xml.
// Увеличивается при изменении логики парсера, чтобы отличать записи,
// обработанные старыми правилами, от актуальных.
// v2: поддержка маркеров ревизии ((v1), "Series 001 v2") и их учёт в SortKey.
const ComicParserVersion = 2

// ComicMedium — вид издания: западный комикс или манга.
type ComicMedium string

// Виды комиксных изданий.
const (
	ComicMediumComic ComicMedium = "comic"
	ComicMediumManga ComicMedium = "manga"
)

// ResolveComicMedium определяет вид издания по приоритету:
// 1) ComicInfo.Manga (Yes/YesAndRightToLeft → manga, No → comic);
// 2) профиль библиотеки manga → manga;
// 3) направление чтения rtl → manga;
// 4) иначе — западный комикс.
func ResolveComicMedium(profile ParserProfile, mangaTag string, direction ComicReadingDirection) ComicMedium {
	switch strings.ToLower(strings.TrimSpace(mangaTag)) {
	case "yes", "yesandrighttoleft":
		return ComicMediumManga
	case "no":
		return ComicMediumComic
	}
	if profile == ParserProfileManga {
		return ComicMediumManga
	}
	if direction == ComicReadingRTL {
		return ComicMediumManga
	}
	return ComicMediumComic
}

// SplitComicList разбивает многозначное поле ComicInfo (обычно через запятую
// или точку с запятой) в список значений без пустых элементов и дубликатов
// без учёта регистра. Порядок первых вхождений сохраняется.
func SplitComicList(value string) []string {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';'
	})
	seen := make(map[string]struct{}, len(fields))
	names := make([]string, 0, len(fields))
	for _, field := range fields {
		name := strings.TrimSpace(field)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		names = append(names, name)
	}
	return names
}

// ComicIssueKind — класс выпуска внутри серии (обычный выпуск/глава
// либо специальный выпуск).
type ComicIssueKind string

// Виды выпусков комиксов и манги.
const (
	ComicIssueRegular ComicIssueKind = "regular"
	ComicIssueSpecial ComicIssueKind = "special"
	ComicIssueAnnual  ComicIssueKind = "annual"
	ComicIssueOneShot ComicIssueKind = "one_shot"
	ComicIssueTPB     ComicIssueKind = "tpb"
	ComicIssueOmnibus ComicIssueKind = "omnibus"
	ComicIssueExtra   ComicIssueKind = "extra"
	ComicIssueArtbook ComicIssueKind = "artbook"
)

// Valid сообщает, что вид выпуска входит в допустимый набор.
func (kind ComicIssueKind) Valid() bool {
	switch kind {
	case ComicIssueRegular, ComicIssueSpecial, ComicIssueAnnual, ComicIssueOneShot,
		ComicIssueTPB, ComicIssueOmnibus, ComicIssueExtra, ComicIssueArtbook:
		return true
	}
	return false
}

// ComicIssueFilter — фильтры по метаданным ComicInfo и comic_publication_metadata.
// Применяется к выпускам комиксов и манги; значения внутри списка объединяются
// по OR, разные поля — по AND. Пустые срезы означают «без фильтра».
type ComicIssueFilter struct {
	Mediums           []ComicMedium           `json:"mediums,omitempty"`
	Publishers        []string                `json:"publishers,omitempty"`
	Imprints          []string                `json:"imprints,omitempty"`
	AgeRatings        []string                `json:"ageRatings,omitempty"`
	Formats           []string                `json:"formats,omitempty"`
	StoryArcs         []string                `json:"storyArcs,omitempty"`
	Characters        []string                `json:"characters,omitempty"`
	Teams             []string                `json:"teams,omitempty"`
	Locations         []string                `json:"locations,omitempty"`
	Writers           []string                `json:"writers,omitempty"`
	Artists           []string                `json:"artists,omitempty"`
	Inkers            []string                `json:"inkers,omitempty"`
	Colorists         []string                `json:"colorists,omitempty"`
	Letterers         []string                `json:"letterers,omitempty"`
	Editors           []string                `json:"editors,omitempty"`
	Translators       []string                `json:"translators,omitempty"`
	IssueKinds        []ComicIssueKind        `json:"issueKinds,omitempty"`
	ReadingDirections []ComicReadingDirection `json:"readingDirections,omitempty"`
	SpecialOnly       bool                    `json:"specialOnly,omitempty"`
}

// Empty сообщает, что ни один фильтр ComicInfo не задан.
func (filter ComicIssueFilter) Empty() bool {
	return len(filter.Mediums) == 0 &&
		len(filter.Publishers) == 0 &&
		len(filter.Imprints) == 0 &&
		len(filter.AgeRatings) == 0 &&
		len(filter.Formats) == 0 &&
		len(filter.StoryArcs) == 0 &&
		len(filter.Characters) == 0 &&
		len(filter.Teams) == 0 &&
		len(filter.Locations) == 0 &&
		len(filter.Writers) == 0 &&
		len(filter.Artists) == 0 &&
		len(filter.Inkers) == 0 &&
		len(filter.Colorists) == 0 &&
		len(filter.Letterers) == 0 &&
		len(filter.Editors) == 0 &&
		len(filter.Translators) == 0 &&
		len(filter.IssueKinds) == 0 &&
		len(filter.ReadingDirections) == 0 &&
		!filter.SpecialOnly
}

// Equal сравнивает наборы фильтров для проверки соответствия поискового курсора.
func (filter ComicIssueFilter) Equal(other ComicIssueFilter) bool {
	return slices.Equal(filter.Mediums, other.Mediums) &&
		slices.Equal(filter.Publishers, other.Publishers) &&
		slices.Equal(filter.Imprints, other.Imprints) &&
		slices.Equal(filter.AgeRatings, other.AgeRatings) &&
		slices.Equal(filter.Formats, other.Formats) &&
		slices.Equal(filter.StoryArcs, other.StoryArcs) &&
		slices.Equal(filter.Characters, other.Characters) &&
		slices.Equal(filter.Teams, other.Teams) &&
		slices.Equal(filter.Locations, other.Locations) &&
		slices.Equal(filter.Writers, other.Writers) &&
		slices.Equal(filter.Artists, other.Artists) &&
		slices.Equal(filter.Inkers, other.Inkers) &&
		slices.Equal(filter.Colorists, other.Colorists) &&
		slices.Equal(filter.Letterers, other.Letterers) &&
		slices.Equal(filter.Editors, other.Editors) &&
		slices.Equal(filter.Translators, other.Translators) &&
		slices.Equal(filter.IssueKinds, other.IssueKinds) &&
		slices.Equal(filter.ReadingDirections, other.ReadingDirections) &&
		filter.SpecialOnly == other.SpecialOnly
}

// ComicReadingDirection — направление листания страниц.
type ComicReadingDirection string

// Направления чтения: слева направо (западные комиксы) и справа налево (манга).
const (
	ComicReadingLTR ComicReadingDirection = "ltr"
	ComicReadingRTL ComicReadingDirection = "rtl"
)

// Valid сообщает, что направление чтения допустимо.
func (direction ComicReadingDirection) Valid() bool {
	return direction == ComicReadingLTR || direction == ComicReadingRTL
}

// ComicSeries — серия комиксов или манги внутри одной библиотеки.
// Стабильная идентичность определяется парой (LibraryID, SourceKey),
// где SourceKey — относительный путь папки серии (без регистра).
type ComicSeries struct {
	ID            uuid.UUID   `json:"id"`
	LibraryID     uuid.UUID   `json:"libraryId"`
	SourceKey     string      `json:"sourceKey"`
	Name          string      `json:"name"`
	LocalizedName string      `json:"localizedName,omitempty"`
	SortName      string      `json:"sortName"`
	Publisher     string      `json:"publisher,omitempty"`
	Imprint       string      `json:"imprint,omitempty"`
	FolderPath    string      `json:"folderPath"`
	StartingYear  int         `json:"startingYear,omitempty"`
	Summary       string      `json:"summary,omitempty"`
	AgeRating     string      `json:"ageRating,omitempty"`
	Language      string      `json:"language,omitempty"`
	Medium        ComicMedium `json:"medium,omitempty"`
	// CoverFileID — файл первого доступного выпуска в порядке чтения (обложка серии в UI).
	CoverFileID *uuid.UUID `json:"coverFileId,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
}

// ComicMetadata — метаданные комиксного выпуска (1:1 к Publication).
type ComicMetadata struct {
	PublicationID uuid.UUID  `json:"publicationId"`
	SeriesID      *uuid.UUID `json:"seriesId,omitempty"`
	Publisher     string     `json:"publisher,omitempty"`
	Imprint       string     `json:"imprint,omitempty"`
	Volume        string     `json:"volume,omitempty"`
	VolumeSort    *float64   `json:"volumeSort,omitempty"`
	Number        string     `json:"number,omitempty"`
	NumberSort    *float64   `json:"numberSort,omitempty"`
	Chapter       string     `json:"chapter,omitempty"`
	ChapterSort   *float64   `json:"chapterSort,omitempty"`
	// Version — номер ревизии выпуска из имени файла ((v1), "001 v2");
	// 0 — обычный (безымянная) выпуск.
	Version          int                   `json:"version,omitempty"`
	IssueKind        ComicIssueKind        `json:"issueKind"`
	IsSpecial        bool                  `json:"isSpecial"`
	Format           string                `json:"format,omitempty"`
	StoryArc         string                `json:"storyArc,omitempty"`
	StoryArcNumber   string                `json:"storyArcNumber,omitempty"`
	AgeRating        string                `json:"ageRating,omitempty"`
	PageCount        int                   `json:"pageCount"`
	ReadingDirection ComicReadingDirection `json:"readingDirection,omitempty"`
	Medium           ComicMedium           `json:"medium,omitempty"`
	SortKey          string                `json:"sortKey"`
	ParserVersion    int                   `json:"parserVersion"`
	// ComicInfoJSON — нормализованный снимок ComicInfo.xml для серверных
	// вычислений без повторного чтения архива; в JSON API не отдаётся.
	ComicInfoJSON string `json:"-"`
}

// ComicPage — одна страница в индексе архива: порядковый номер после
// естественной сортировки, исходный путь записи и геометрия изображения.
type ComicPage struct {
	Index  int    `json:"index"`
	Name   string `json:"name"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Size   int64  `json:"size"`
	Format string `json:"format"`
}

// ComicManifest — манифест для читалки: упорядоченный список страниц
// архива и сведения о выпуске.
type ComicManifest struct {
	FileID             uuid.UUID             `json:"fileId"`
	PublicationID      uuid.UUID             `json:"publicationId"`
	SeriesID           *uuid.UUID            `json:"seriesId,omitempty"`
	SeriesName         string                `json:"seriesName,omitempty"`
	Title              string                `json:"title"`
	Volume             string                `json:"volume,omitempty"`
	Number             string                `json:"number,omitempty"`
	Chapter            string                `json:"chapter,omitempty"`
	IssueKind          ComicIssueKind        `json:"issueKind"`
	ReadingDirection   ComicReadingDirection `json:"readingDirection"`
	Pages              []ComicPage           `json:"pages"`
	PreviousFileID     *uuid.UUID            `json:"previousFileId,omitempty"`
	PreviousFileFormat string                `json:"previousFileFormat,omitempty"`
	NextFileID         *uuid.UUID            `json:"nextFileId,omitempty"`
	NextFileFormat     string                `json:"nextFileFormat,omitempty"`
	NextFileSize       *int64                `json:"nextFileSize,omitempty"`
	NextUnreadFileID   *uuid.UUID            `json:"nextUnreadFileId,omitempty"`
	NextUnreadFileSize *int64                `json:"nextUnreadFileSize,omitempty"`
}

// ComicSeriesQuery — параметры списка серий комиксов.
type ComicSeriesQuery struct {
	LibraryIDs []uuid.UUID
	Search     string
	// Publisher и Medium — одиночные фильтры обратной совместимости;
	// при нормализации объединяются с Comic.Publishers и Comic.Mediums.
	Publisher string
	Medium    ComicMedium
	Comic     ComicIssueFilter
	// FilterByFolder включает фильтр по папке серии (навигация group=folder).
	// Пустой FolderPath означает корень библиотеки; IncludeSubfolders
	// расширяет выборку на всё поддерево папки.
	FolderPath        string
	FilterByFolder    bool
	IncludeSubfolders bool
	// PublisherExact — точное совпадение издателя серии (переход по секции
	// издателей), в отличие от подстрокового фильтра Publisher/Comic.Publishers.
	PublisherExact string
	// EmptyPublisher — только серии без указанного издателя.
	EmptyPublisher  bool
	YearMin         int
	YearMax         int
	HideRead        bool
	ReadingStatuses []string
	ReaderID        uuid.UUID
	// IDs — внутреннее ограничение списка серий (заполняется HTTP-слоем
	// после разрешения личного фильтра seriesStatus). nil — без ограничения;
	// не-nil пустой срез — пустой результат. Нормализация не трогает срез,
	// чтобы различать nil и пустой не-nil. Пользовательские страницы серий
	// в результат-кэше не хранятся (кэшируются только фасеты).
	IDs []uuid.UUID
	// Sort: relevance (при непустом Search), name, startingYear, updatedAt.
	Sort     string
	Order    SortOrder
	Page     int
	PageSize int
}

// NormalizeComicSeriesQuery нормализует и валидирует параметры списка серий.
func NormalizeComicSeriesQuery(query *ComicSeriesQuery) error {
	query.Search = strings.TrimSpace(query.Search)
	if publisher := strings.TrimSpace(query.Publisher); publisher != "" {
		query.Comic.Publishers = append(query.Comic.Publishers, publisher)
	}
	query.Publisher = ""
	if query.Medium != "" {
		query.Comic.Mediums = append(query.Comic.Mediums, query.Medium)
	}
	query.Medium = ""
	var err error
	if query.FolderPath, err = NormalizeComicFolderPath(query.FolderPath); err != nil {
		return err
	}
	query.PublisherExact = strings.TrimSpace(query.PublisherExact)
	if err := normalizeComicIssueFilter(&query.Comic); err != nil {
		return err
	}
	if query.YearMin < 0 || query.YearMax < 0 {
		return ValidationError("year range must be greater than or equal to 0")
	}
	if query.YearMin != 0 && query.YearMax != 0 && query.YearMin > query.YearMax {
		return ValidationError("yearMin must be less than or equal to yearMax")
	}
	if query.ReadingStatuses, err = normalizeReadingStatuses(query.ReadingStatuses); err != nil {
		return err
	}
	query.Sort = strings.ToLower(strings.TrimSpace(query.Sort))
	if query.Sort == "" {
		if query.Search != "" {
			query.Sort = "relevance"
		} else {
			query.Sort = "name"
		}
	}
	switch query.Sort {
	case "relevance", "name", "startingYear", "updatedAt":
	default:
		return ValidationError("sort must be \"relevance\", \"name\", \"startingYear\" or \"updatedAt\"")
	}
	if query.Sort == "relevance" && query.Search == "" {
		query.Sort = "name"
	}
	query.Order = SortOrder(strings.ToLower(strings.TrimSpace(string(query.Order))))
	if query.Order == "" {
		query.Order = SortOrderAscending
	}
	if query.Order != SortOrderAscending && query.Order != SortOrderDescending {
		return ValidationError("order must be \"asc\" or \"desc\"")
	}
	if query.Page <= 0 {
		query.Page = 1
	}
	if query.PageSize <= 0 {
		query.PageSize = DefaultPublicationLimit
	}
	if query.PageSize > MaxPublicationLimit {
		query.PageSize = MaxPublicationLimit
	}
	return nil
}

// ComicSeriesIssueSummary — агрегируемые метаданные выпуска для построения
// документа серии в поисковом индексе без повторного чтения архивов.
type ComicSeriesIssueSummary struct {
	SeriesID         uuid.UUID
	PublicationID    uuid.UUID
	Medium           ComicMedium
	Publisher        string
	Imprint          string
	AgeRating        string
	Format           string
	StoryArc         string
	Volume           string
	IssueKind        ComicIssueKind
	IsSpecial        bool
	ReadingDirection ComicReadingDirection
	Available        bool
	ComicInfoJSON    string
	Genres           []string
	Keywords         []string
}

// ComicSeriesPage — страница списка серий комиксов.
type ComicSeriesPage struct {
	Items    []ComicSeries `json:"items"`
	Page     int           `json:"page"`
	PageSize int           `json:"pageSize"`
	HasMore  bool          `json:"hasMore"`
	Total    int           `json:"total"`
}

// NormalizeComicFolderPath нормализует относительный путь папки серии
// относительно корня библиотеки к виду "a/b" (корень — пустая строка).
// Абсолютные пути и сегменты ".." отклоняются.
func NormalizeComicFolderPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "." || raw == "/" || raw == `\` {
		return "", nil
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) ||
		(len(raw) >= 2 && raw[1] == ':') {
		return "", ValidationError("folder must be a relative path")
	}
	raw = strings.ReplaceAll(raw, `\`, "/")
	for _, segment := range strings.Split(raw, "/") {
		if segment == ".." {
			return "", ValidationError("folder must not contain '..'")
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", ValidationError("folder must not contain '..'")
	}
	return cleaned, nil
}

// ComicFolderQuery — параметры навигации по дереву папок комиксов.
type ComicFolderQuery struct {
	// LibraryID — библиотека; uuid.Nil возвращает сводку по библиотекам.
	LibraryID uuid.UUID
	// Parent — относительный путь текущей папки ("" — корень библиотеки).
	Parent            string
	IncludeSubfolders bool
	// Series — общие фильтры и пагинация списка серий текущего уровня.
	Series ComicSeriesQuery
}

// ComicLibraryFolderSummary — сводка комикс-библиотеки для корня навигации по папкам.
type ComicLibraryFolderSummary struct {
	LibraryID     uuid.UUID     `json:"libraryId"`
	Name          string        `json:"name"`
	ParserProfile ParserProfile `json:"parserProfile,omitempty"`
	SeriesCount   int           `json:"seriesCount"`
	FolderCount   int           `json:"folderCount"`
}

// ComicFolderItem — непосредственная подпапка текущего уровня.
type ComicFolderItem struct {
	Path        string     `json:"path"`
	Name        string     `json:"name"`
	SeriesCount int        `json:"seriesCount"`
	IssuesCount int        `json:"issuesCount"`
	CoverFileID *uuid.UUID `json:"coverFileId,omitempty"`
}

// ComicFolderPage — подпапки текущего уровня и страница серий в них.
type ComicFolderPage struct {
	Libraries []ComicLibraryFolderSummary `json:"libraries,omitempty"`
	Parent    string                      `json:"parent"`
	Folders   []ComicFolderItem           `json:"folders"`
	Series    ComicSeriesPage             `json:"series"`
}

// ComicPublisherFacet — издатель комиксов с числом серий и выпусков.
type ComicPublisherFacet struct {
	Name        string     `json:"name"`
	SeriesCount int        `json:"seriesCount"`
	IssuesCount int        `json:"issuesCount"`
	CoverFileID *uuid.UUID `json:"coverFileId,omitempty"`
}

// ComicIssueProgress — прогресс чтения одного выпуска серии.
type ComicIssueProgress struct {
	Fraction float64 `json:"fraction"`
	IsRead   bool    `json:"isRead"`
}

// ComicSeriesIssue — выпуск серии с прогрессом чтения текущего пользователя.
type ComicSeriesIssue struct {
	Publication Publication        `json:"publication"`
	Progress    ComicIssueProgress `json:"progress"`
}

// ComicSeriesDetail — карточка серии с выпусками, разбивкой по томам,
// недостающими номерами и сводным прогрессом.
type ComicSeriesDetail struct {
	Series        ComicSeries        `json:"series"`
	Issues        []ComicSeriesIssue `json:"issues"`
	Volumes       []string           `json:"volumes"`
	MissingIssues []string           `json:"missingIssues"`
	TotalPages    int                `json:"totalPages"`
	ReadPages     int                `json:"readPages"`
	NextUnreadID  *uuid.UUID         `json:"nextUnreadFileId,omitempty"`
}
