package catalog

import (
	"time"

	"github.com/google/uuid"
)

// ComicParserVersion — версия правил разбора имён и ComicInfo.xml.
// Увеличивается при изменении логики парсера, чтобы отличать записи,
// обработанные старыми правилами, от актуальных.
const ComicParserVersion = 1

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

// ComicReadingDirection — направление листания страниц.
type ComicReadingDirection string

// Направления чтения: слева направо (западные комиксы) и справа налево (манга).
const (
	ComicReadingLTR ComicReadingDirection = "ltr"
	ComicReadingRTL ComicReadingDirection = "rtl"
)

// ComicSeries — серия комиксов или манги внутри одной библиотеки.
// Стабильная идентичность определяется парой (LibraryID, SourceKey),
// где SourceKey — относительный путь папки серии (без регистра).
type ComicSeries struct {
	ID            uuid.UUID `json:"id"`
	LibraryID     uuid.UUID `json:"libraryId"`
	SourceKey     string    `json:"sourceKey"`
	Name          string    `json:"name"`
	LocalizedName string    `json:"localizedName,omitempty"`
	SortName      string    `json:"sortName"`
	Publisher     string    `json:"publisher,omitempty"`
	Imprint       string    `json:"imprint,omitempty"`
	FolderPath    string    `json:"folderPath"`
	StartingYear  int       `json:"startingYear,omitempty"`
	Summary       string    `json:"summary,omitempty"`
	AgeRating     string    `json:"ageRating,omitempty"`
	Language      string    `json:"language,omitempty"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// ComicMetadata — метаданные комиксного выпуска (1:1 к Publication).
type ComicMetadata struct {
	PublicationID    uuid.UUID             `json:"publicationId"`
	SeriesID         *uuid.UUID            `json:"seriesId,omitempty"`
	Publisher        string                `json:"publisher,omitempty"`
	Imprint          string                `json:"imprint,omitempty"`
	Volume           string                `json:"volume,omitempty"`
	VolumeSort       *float64              `json:"volumeSort,omitempty"`
	Number           string                `json:"number,omitempty"`
	NumberSort       *float64              `json:"numberSort,omitempty"`
	Chapter          string                `json:"chapter,omitempty"`
	ChapterSort      *float64              `json:"chapterSort,omitempty"`
	IssueKind        ComicIssueKind        `json:"issueKind"`
	IsSpecial        bool                  `json:"isSpecial"`
	Format           string                `json:"format,omitempty"`
	StoryArc         string                `json:"storyArc,omitempty"`
	StoryArcNumber   string                `json:"storyArcNumber,omitempty"`
	AgeRating        string                `json:"ageRating,omitempty"`
	PageCount        int                   `json:"pageCount"`
	ReadingDirection ComicReadingDirection `json:"readingDirection,omitempty"`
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
	FileID           uuid.UUID             `json:"fileId"`
	PublicationID    uuid.UUID             `json:"publicationId"`
	SeriesID         *uuid.UUID            `json:"seriesId,omitempty"`
	SeriesName       string                `json:"seriesName,omitempty"`
	Title            string                `json:"title"`
	Volume           string                `json:"volume,omitempty"`
	Number           string                `json:"number,omitempty"`
	Chapter          string                `json:"chapter,omitempty"`
	IssueKind        ComicIssueKind        `json:"issueKind"`
	ReadingDirection ComicReadingDirection `json:"readingDirection"`
	Pages            []ComicPage           `json:"pages"`
	PreviousFileID   *uuid.UUID            `json:"previousFileId,omitempty"`
	NextFileID       *uuid.UUID            `json:"nextFileId,omitempty"`
	NextUnreadFileID *uuid.UUID            `json:"nextUnreadFileId,omitempty"`
}

// ComicSeriesQuery — параметры списка серий комиксов.
type ComicSeriesQuery struct {
	LibraryIDs []uuid.UUID
	Search     string
	Publisher  string
	Page       int
	PageSize   int
}

// ComicSeriesPage — страница списка серий комиксов.
type ComicSeriesPage struct {
	Items    []ComicSeries `json:"items"`
	Page     int           `json:"page"`
	PageSize int           `json:"pageSize"`
	HasMore  bool          `json:"hasMore"`
	Total    int           `json:"total"`
}

// ComicPublisherFacet — издатель комиксов с числом серий и выпусков.
type ComicPublisherFacet struct {
	Name        string `json:"name"`
	SeriesCount int    `json:"seriesCount"`
	IssuesCount int    `json:"issuesCount"`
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
