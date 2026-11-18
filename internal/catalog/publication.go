package catalog

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	DefaultPublicationLimit = 50
	MaxPublicationLimit     = 200
	MaxPublicationSearch    = 500
)

type PublicationSort string

const (
	PublicationSortID        PublicationSort = "id"
	PublicationSortTitle     PublicationSort = "title"
	PublicationSortCreatedAt PublicationSort = "createdAt"
)

type SortOrder string

const (
	SortOrderAscending  SortOrder = "asc"
	SortOrderDescending SortOrder = "desc"
)

type GenerationStatus string

const (
	GenerationStatusStaging   GenerationStatus = "staging"
	GenerationStatusPublished GenerationStatus = "published"
	GenerationStatusFailed    GenerationStatus = "failed"
	GenerationStatusArchived  GenerationStatus = "archived"
)

type ImportGeneration struct {
	ID          uuid.UUID        `json:"id"`
	LibraryID   uuid.UUID        `json:"libraryId"`
	Revision    int64            `json:"revision"`
	Status      GenerationStatus `json:"status"`
	Fingerprint string           `json:"fingerprint,omitempty"`
	StartedAt   time.Time        `json:"startedAt"`
	FinishedAt  *time.Time       `json:"finishedAt,omitempty"`
	Error       string           `json:"error,omitempty"`
}

type MediaFile struct {
	ID            uuid.UUID `json:"id"`
	PublicationID uuid.UUID `json:"publicationId"`
	SourceItemKey string    `json:"sourceItemKey"`
	RelativePath  string    `json:"relativePath"`
	Format        string    `json:"format"`
	Size          int64     `json:"size"`
	Mtime         time.Time `json:"mtime"`
	Availability  string    `json:"availability"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

type Contributor struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	SortName string    `json:"sortName,omitempty"`
	Role     string    `json:"role"`
}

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
	ISBN          string        `json:"isbn,omitempty"`
	SeriesName    string        `json:"seriesName,omitempty"`
	SeriesNumber  string        `json:"seriesNumber,omitempty"`
	File          *MediaFile    `json:"file,omitempty"`
	CreatedAt     time.Time     `json:"createdAt"`
	UpdatedAt     time.Time     `json:"updatedAt"`
}

type PublicationQuery struct {
	LibraryID uuid.UUID
	Search    string
	Format    string
	Sort      PublicationSort
	Order     SortOrder
	Page      int
	PageSize  int
	Cursor    string
	Offset    int
}

func NormalizePublicationQuery(query *PublicationQuery) error {
	query.Search = strings.TrimSpace(query.Search)
	if len(query.Search) > MaxPublicationSearch {
		return ValidationError(fmt.Sprintf("query must be at most %d characters", MaxPublicationSearch))
	}
	query.Format = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(query.Format)), ".")

	if query.Sort == "" {
		query.Sort = PublicationSortID
	}
	switch query.Sort {
	case PublicationSortID, PublicationSortTitle, PublicationSortCreatedAt:
	default:
		return ValidationError("sort must be \"id\", \"title\" or \"createdAt\"")
	}

	if query.Order == "" {
		query.Order = SortOrderAscending
	}
	switch query.Order {
	case SortOrderAscending, SortOrderDescending:
	default:
		return ValidationError("order must be \"asc\" or \"desc\"")
	}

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

type PublicationPage struct {
	Items      []Publication `json:"items"`
	Page       int           `json:"page,omitempty"`
	PageSize   int           `json:"pageSize"`
	HasMore    bool          `json:"hasMore"`
	NextCursor string        `json:"nextCursor,omitempty"`
}

type ScanIssueCode string

const (
	ScanIssueCodeFileInfo      ScanIssueCode = "file_info_error"
	ScanIssueCodeFileRead      ScanIssueCode = "file_read_error"
	ScanIssueCodeMetadataParse ScanIssueCode = "metadata_parse_error"
)

type ScanIssue struct {
	ID           uuid.UUID  `json:"id"`
	LibraryID    uuid.UUID  `json:"libraryId"`
	GenerationID *uuid.UUID `json:"generationId,omitempty"`
	Path         string     `json:"path"`
	Code         string     `json:"code"`
	Message      string     `json:"message,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
}

type ImportGenerationQuery struct {
	LibraryID uuid.UUID
	Page      int
	PageSize  int
	Offset    int
}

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

type ImportGenerationPage struct {
	Items    []ImportGeneration `json:"items"`
	Page     int                `json:"page"`
	PageSize int                `json:"pageSize"`
	HasMore  bool               `json:"hasMore"`
}

type ScanIssueQuery struct {
	LibraryID    uuid.UUID
	GenerationID uuid.UUID
	Page         int
	PageSize     int
	Offset       int
}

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

type ScanIssuePage struct {
	Items    []ScanIssue `json:"items"`
	Page     int         `json:"page"`
	PageSize int         `json:"pageSize"`
	HasMore  bool        `json:"hasMore"`
}

type ImportResult struct {
	Generation    ImportGeneration `json:"generation"`
	ImportedCount int              `json:"importedCount"`
	IssueCount    int              `json:"issueCount"`
}

type ImportLibraryOptions struct {
	Formats               []string `json:"formats,omitempty"`
	IncludeSubdirectories *bool    `json:"includeSubdirectories,omitempty"`
}

type ImportLibraryRequest struct {
	LibraryID uuid.UUID            `json:"libraryId"`
	Options   ImportLibraryOptions `json:"options"`
}

type ImportOptions struct {
	Formats               []string
	IncludeSubdirectories bool
}

func DefaultImportOptions() ImportOptions {
	return ImportOptions{
		Formats:               []string{"fb2", "epub"},
		IncludeSubdirectories: true,
	}
}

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

type PublicationImportSession interface {
	Generation() ImportGeneration
	AddPublication(ctx context.Context, publication Publication) error
	AddIssue(ctx context.Context, issue ScanIssue) error
	Commit(ctx context.Context) error
	Rollback() error
	ImportedCount() int
	IssueCount() int
}
