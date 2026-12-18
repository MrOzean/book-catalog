// Package comics — прикладной сервис комикс-библиотек: навигация по сериям,
// порядок чтения, прогресс серии, недостающие выпуски и манифест читалки.
package comics

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	catalogcomics "bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/reading"
)

// Repository — доступ к каталогу комиксов.
type Repository interface {
	ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error)
	ListComicSeries(ctx context.Context, query catalog.ComicSeriesQuery) (catalog.ComicSeriesPage, error)
	GetComicSeries(ctx context.Context, id uuid.UUID) (catalog.ComicSeries, error)
	ListComicSeriesIssues(ctx context.Context, seriesID uuid.UUID) ([]catalog.Publication, error)
	ListComicPublishers(ctx context.Context, libraryID uuid.UUID) ([]catalog.ComicPublisherFacet, error)
}

// PageIndexReader — чтение индекса страниц архива (content.Service).
type PageIndexReader interface {
	GetComicIndex(ctx context.Context, fileID uuid.UUID) (*catalogcomics.PageIndex, catalog.MediaFile, uuid.UUID, error)
}

// ProgressReader — личный прогресс и отметки прочитанного (reading.Store).
type ProgressReader interface {
	LastProgressByPublications(ctx context.Context, userID uuid.UUID, publicationIDs []uuid.UUID) (map[uuid.UUID]reading.Progress, error)
	ReadSet(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]struct{}, error)
}

// Service — прикладной сервис комиксов.
type Service struct {
	repo     Repository
	pages    PageIndexReader
	progress ProgressReader
}

// NewService собирает сервис комиксов; progress опционален.
func NewService(repo Repository, pages PageIndexReader, progress ProgressReader) *Service {
	return &Service{repo: repo, pages: pages, progress: progress}
}

// ListSeries возвращает страницу серий комиксов.
func (s *Service) ListSeries(ctx context.Context, query catalog.ComicSeriesQuery) (catalog.ComicSeriesPage, error) {
	if err := validateLibraryIDs(query.LibraryIDs); err != nil {
		return catalog.ComicSeriesPage{}, err
	}
	return s.repo.ListComicSeries(ctx, query)
}

// ListPublishers возвращает фасет издателей комиксов.
func (s *Service) ListPublishers(ctx context.Context, libraryID uuid.UUID) ([]catalog.ComicPublisherFacet, error) {
	return s.repo.ListComicPublishers(ctx, libraryID)
}

// GetSeries возвращает серию с выпусками в порядке чтения и прогрессом.
func (s *Service) GetSeries(ctx context.Context, seriesID, userID uuid.UUID) (catalog.ComicSeriesDetail, error) {
	if seriesID == uuid.Nil {
		return catalog.ComicSeriesDetail{}, catalog.ValidationError("seriesId is required")
	}
	series, err := s.repo.GetComicSeries(ctx, seriesID)
	if err != nil {
		return catalog.ComicSeriesDetail{}, err
	}
	issues, err := s.repo.ListComicSeriesIssues(ctx, seriesID)
	if err != nil {
		return catalog.ComicSeriesDetail{}, err
	}
	detail := catalog.ComicSeriesDetail{
		Series:  series,
		Issues:  make([]catalog.ComicSeriesIssue, 0, len(issues)),
		Volumes: []string{},
	}
	pubIDs := make([]uuid.UUID, len(issues))
	for i, issue := range issues {
		pubIDs[i] = issue.ID
	}

	var readSet map[uuid.UUID]struct{}
	var progressMap map[uuid.UUID]reading.Progress
	if userID != uuid.Nil && s.progress != nil && len(pubIDs) > 0 {
		if readSet, err = s.progress.ReadSet(ctx, userID); err != nil {
			return catalog.ComicSeriesDetail{}, fmt.Errorf("load read set: %w", err)
		}
		if progressMap, err = s.progress.LastProgressByPublications(ctx, userID, pubIDs); err != nil {
			return catalog.ComicSeriesDetail{}, fmt.Errorf("load series progress: %w", err)
		}
	}

	volumeSet := make(map[string]struct{})
	expectedCount := 0
	var regularNumbers []float64
	var nextUnread *uuid.UUID

	for _, issue := range issues {
		prog := catalog.ComicIssueProgress{}
		if _, ok := readSet[issue.ID]; ok {
			prog.IsRead = true
			prog.Fraction = 1
		} else if p, ok := progressMap[issue.ID]; ok {
			prog.Fraction = p.Fraction
			prog.IsRead = p.Fraction >= reading.ReadDoneFraction
		}
		if issue.File != nil {
			detail.TotalPages += issue.Comic.PageCount
			if prog.IsRead {
				detail.ReadPages += issue.Comic.PageCount
			} else if nextUnread == nil && !issue.Comic.IsSpecial {
				id := issue.File.ID
				nextUnread = &id
			}
		}
		if issue.Comic != nil {
			if issue.Comic.Volume != "" {
				volumeSet[issue.Comic.Volume] = struct{}{}
			}
			if issue.Comic.ComicInfoJSON != "" && issue.Comic.ComicInfoJSON != "{}" {
				var info catalogcomics.ComicInfo
				if err := json.Unmarshal([]byte(issue.Comic.ComicInfoJSON), &info); err == nil && info.Count > expectedCount {
					expectedCount = info.Count
				}
			}
			if !issue.Comic.IsSpecial && issue.Comic.NumberSort != nil {
				regularNumbers = append(regularNumbers, *issue.Comic.NumberSort)
			}
		}
		detail.Issues = append(detail.Issues, catalog.ComicSeriesIssue{Publication: issue, Progress: prog})
	}
	for volume := range volumeSet {
		detail.Volumes = append(detail.Volumes, volume)
	}
	sort.SliceStable(detail.Volumes, func(i, j int) bool {
		return catalogcomics.NaturalLess(detail.Volumes[i], detail.Volumes[j])
	})
	detail.MissingIssues = findMissingIssues(regularNumbers, expectedCount)
	detail.NextUnreadID = nextUnread
	return detail, nil
}

// GetManifest строит манифест читалки: страницы архива, направление
// чтения и ссылки на предыдущий/следующий/непрочитанный выпуск серии.
func (s *Service) GetManifest(ctx context.Context, fileID, userID uuid.UUID) (catalog.ComicManifest, error) {
	if fileID == uuid.Nil {
		return catalog.ComicManifest{}, catalog.ValidationError("fileId is required")
	}
	index, mediaFile, _, err := s.pages.GetComicIndex(ctx, fileID)
	if err != nil {
		return catalog.ComicManifest{}, err
	}
	pubs, err := s.repo.ListPublicationsByIDs(ctx, []uuid.UUID{mediaFile.PublicationID})
	if err != nil {
		return catalog.ComicManifest{}, err
	}
	if len(pubs) == 0 {
		return catalog.ComicManifest{}, catalog.ErrPublicationNotFound
	}
	pub := pubs[0]
	manifest := catalog.ComicManifest{
		FileID:        fileID,
		PublicationID: pub.ID,
		Title:         pub.Title,
		IssueKind:     catalog.ComicIssueRegular,
		Pages:         index.Pages,
	}
	if manifest.Pages == nil {
		manifest.Pages = []catalog.ComicPage{}
	}
	if pub.Comic != nil {
		manifest.SeriesID = pub.Comic.SeriesID
		manifest.Volume = pub.Comic.Volume
		manifest.Number = pub.Comic.Number
		manifest.Chapter = pub.Comic.Chapter
		manifest.IssueKind = pub.Comic.IssueKind
		manifest.ReadingDirection = pub.Comic.ReadingDirection
	}
	if manifest.ReadingDirection == "" {
		manifest.ReadingDirection = catalog.ComicReadingLTR
	}
	if pub.Comic != nil && pub.Comic.SeriesID != nil {
		series, err := s.repo.GetComicSeries(ctx, *pub.Comic.SeriesID)
		if err == nil {
			manifest.SeriesName = series.Name
		}
		issues, err := s.repo.ListComicSeriesIssues(ctx, *pub.Comic.SeriesID)
		if err == nil {
			manifest.PreviousFileID, manifest.NextFileID, manifest.NextUnreadFileID = s.neighbours(ctx, issues, pub.ID, userID)
		}
	}
	return manifest, nil
}

func (s *Service) neighbours(
	ctx context.Context,
	issues []catalog.Publication,
	currentID uuid.UUID,
	userID uuid.UUID,
) (prev, next, nextUnread *uuid.UUID) {
	var readSet map[uuid.UUID]struct{}
	if userID != uuid.Nil && s.progress != nil {
		if set, err := s.progress.ReadSet(ctx, userID); err == nil {
			readSet = set
		}
	}
	idx := -1
	for i, issue := range issues {
		if issue.ID == currentID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil, nil, nil
	}
	for i := idx - 1; i >= 0; i-- {
		if issues[i].File != nil {
			id := issues[i].File.ID
			prev = &id
			break
		}
	}
	for i := idx + 1; i < len(issues); i++ {
		if issues[i].File != nil {
			id := issues[i].File.ID
			next = &id
			break
		}
	}
	for i, issue := range issues {
		if issue.File == nil || issue.Comic == nil || issue.Comic.IsSpecial {
			continue
		}
		if _, ok := readSet[issue.ID]; !ok {
			id := issue.File.ID
			nextUnread = &id
			break
		}
		_ = i
	}
	return prev, next, nextUnread
}

// findMissingIssues ищет пропуски в нумерации обычных выпусков.
// При известном ComicInfo.Count проверяет 1..Count, иначе — только
// внутренние разрывы между минимальным и максимальным номерами.
func findMissingIssues(numbers []float64, expectedCount int) []string {
	present := make(map[int]struct{}, len(numbers))
	minNum, maxNum := 0, 0
	for _, n := range numbers {
		intPart, frac := mathModf(n)
		if frac == 0 && intPart >= 1 && intPart <= 100000 {
			present[intPart] = struct{}{}
			if maxNum == 0 || intPart < minNum {
				minNum = intPart
			}
			if intPart > maxNum {
				maxNum = intPart
			}
		}
	}
	lower := minNum
	upper := maxNum
	if expectedCount > 0 && expectedCount < 100000 {
		// ComicInfo.Count — точное ожидаемое число выпусков основной нумерации.
		lower, upper = 1, expectedCount
	}
	if upper == 0 {
		return []string{}
	}
	missing := make([]string, 0)
	for i := lower; i <= upper; i++ {
		if _, ok := present[i]; !ok {
			missing = append(missing, strconv.Itoa(i))
		}
	}
	return missing
}

func mathModf(v float64) (int, float64) {
	intPart := int(v)
	return intPart, v - float64(intPart)
}

func validateLibraryIDs(ids []uuid.UUID) error {
	for _, id := range ids {
		if id == uuid.Nil {
			return catalog.ValidationError("libraryId must not be empty")
		}
	}
	return nil
}

var _ = strings.TrimSpace
