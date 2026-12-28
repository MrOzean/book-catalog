// Package comics — прикладной сервис комикс-библиотек: навигация по сериям,
// порядок чтения, прогресс серии, недостающие выпуски и манифест читалки.
package comics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	catalogcomics "bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/catalog/search"
	"bookcatalog/internal/reading"
)

// Repository — доступ к каталогу комиксов.
type Repository interface {
	ListPublicationsByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.Publication, error)
	ListComicSeries(ctx context.Context, query catalog.ComicSeriesQuery) (catalog.ComicSeriesPage, error)
	ListComicSeriesByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.ComicSeries, error)
	GetComicSeries(ctx context.Context, id uuid.UUID) (catalog.ComicSeries, error)
	ListComicSeriesIssues(ctx context.Context, seriesID uuid.UUID) ([]catalog.Publication, error)
	ListComicPublishers(ctx context.Context, libraryID uuid.UUID) ([]catalog.ComicPublisherFacet, error)
	ListComicLibraryFolderSummaries(ctx context.Context) ([]catalog.ComicLibraryFolderSummary, error)
	ListComicFolders(ctx context.Context, libraryID uuid.UUID, parent string) ([]catalog.ComicFolderItem, error)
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

// SeriesSearchIndex — полнотекстовый поиск серий в Bleve и фасеты их полей.
type SeriesSearchIndex interface {
	Search(ctx context.Context, query catalog.ComicSeriesQuery) (ids []uuid.UUID, total int, hasMore bool, err error)
	ListFilterValues(ctx context.Context, query catalog.FilterValueQuery) (catalog.FilterValuePage, error)
}

// IssueSearcher — поисковый сервис выпусков комиксов (публикаций).
type IssueSearcher interface {
	Search(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error)
}

// Service — прикладной сервис комиксов.
type Service struct {
	repo     Repository
	pages    PageIndexReader
	progress ProgressReader
	search   SeriesSearchIndex
	issues   IssueSearcher
}

// NewService собирает сервис комиксов; progress опционален.
func NewService(repo Repository, pages PageIndexReader, progress ProgressReader) *Service {
	return &Service{repo: repo, pages: pages, progress: progress}
}

// SetSeriesSearch подключает Bleve-индекс серий для поиска по названию.
func (s *Service) SetSeriesSearch(search SeriesSearchIndex) {
	s.search = search
}

// SetIssueSearch подключает поисковый сервис выпусков комиксов.
func (s *Service) SetIssueSearch(searcher IssueSearcher) {
	s.issues = searcher
}

// SearchIssues возвращает страницу выпусков комиксов и манги с фильтрами
// ComicInfo и личными статусами чтения (kind принудительно ограничен comics).
func (s *Service) SearchIssues(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	if s.issues == nil {
		return catalog.PublicationPage{}, search.ErrComicIndexSchemaMismatch
	}
	query.Kind = catalog.LibraryKindComics
	return s.issues.Search(ctx, query)
}

// ListSeries возвращает страницу серий комиксов. При подключённом поисковом
// сервисе все запросы (и пустой листинг, и фильтры ComicInfo/статусов чтения)
// обслуживаются Bleve с гидрацией карточек и обложек из SQLite. Откат на
// SQLite допускается только для запросов без фильтров, чтобы не терять условия.
func (s *Service) ListSeries(ctx context.Context, query catalog.ComicSeriesQuery) (catalog.ComicSeriesPage, error) {
	if err := validateLibraryIDs(query.LibraryIDs); err != nil {
		return catalog.ComicSeriesPage{}, err
	}
	if err := catalog.NormalizeComicSeriesQuery(&query); err != nil {
		return catalog.ComicSeriesPage{}, err
	}

	if s.search != nil {
		ids, total, hasMore, err := s.search.Search(ctx, query)
		if err != nil {
			if errors.Is(err, search.ErrComicIndexSchemaMismatch) ||
				!query.Comic.Empty() || query.HideRead || len(query.ReadingStatuses) > 0 {
				return catalog.ComicSeriesPage{}, err
			}
			// SQLite-фолбэк ниже поддерживает и query.IDs, поэтому безопасен.
			slog.Default().WarnContext(ctx, "comic series Bleve search failed, falling back to SQLite", "error", err)
		} else {
			series, err := s.repo.ListComicSeriesByIDs(ctx, ids)
			if err != nil {
				return catalog.ComicSeriesPage{}, err
			}
			byID := make(map[uuid.UUID]catalog.ComicSeries, len(series))
			for _, item := range series {
				byID[item.ID] = item
			}
			ordered := make([]catalog.ComicSeries, 0, len(ids))
			for _, id := range ids {
				if item, ok := byID[id]; ok {
					ordered = append(ordered, item)
				}
			}
			return catalog.ComicSeriesPage{
				Items:    ordered,
				Page:     query.Page,
				PageSize: query.PageSize,
				HasMore:  hasMore,
				Total:    total,
			}, nil
		}
	}
	return s.repo.ListComicSeries(ctx, query)
}

// ListSeriesByIDs загружает активные серии по списку ID и восстанавливает
// порядок входного среза (дубликаты схлопываются, ненайденные и удалённые
// серии пропускаются). Результат всегда не-nil.
func (s *Service) ListSeriesByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.ComicSeries, error) {
	ordered := make([]catalog.ComicSeries, 0, len(ids))
	if len(ids) == 0 {
		return ordered, nil
	}
	seen := make(map[uuid.UUID]struct{}, len(ids))
	unique := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			unique = append(unique, id)
		}
	}
	byID := make(map[uuid.UUID]catalog.ComicSeries, len(unique))
	// Чанки по 500 — лимит переменных SQLite в IN (...).
	const chunkSize = 500
	for start := 0; start < len(unique); start += chunkSize {
		end := min(start+chunkSize, len(unique))
		batch, err := s.repo.ListComicSeriesByIDs(ctx, unique[start:end])
		if err != nil {
			return nil, err
		}
		for _, item := range batch {
			byID[item.ID] = item
		}
	}
	// Восстанавливаем порядок исходного среза с дедупликацией.
	added := make(map[uuid.UUID]struct{}, len(byID))
	for _, id := range ids {
		if _, ok := added[id]; ok {
			continue
		}
		if item, ok := byID[id]; ok {
			ordered = append(ordered, item)
			added[id] = struct{}{}
		}
	}
	return ordered, nil
}

// ListSeriesIssues возвращает все выпуски комиксной серии в порядке чтения.
// Несуществующая или удалённая серия — catalog.ErrSeriesNotFound.
func (s *Service) ListSeriesIssues(ctx context.Context, seriesID uuid.UUID) ([]catalog.Publication, error) {
	if seriesID == uuid.Nil {
		return nil, catalog.ErrSeriesNotFound
	}
	if _, err := s.repo.GetComicSeries(ctx, seriesID); err != nil {
		return nil, err
	}
	issues, err := s.repo.ListComicSeriesIssues(ctx, seriesID)
	if err != nil {
		return nil, err
	}
	if issues == nil {
		issues = []catalog.Publication{}
	}
	return issues, nil
}

// ListPublishers возвращает фасет издателей комиксов.
func (s *Service) ListPublishers(ctx context.Context, libraryID uuid.UUID) ([]catalog.ComicPublisherFacet, error) {
	return s.repo.ListComicPublishers(ctx, libraryID)
}

// ListFolders возвращает подпапки текущего уровня и страницу серий в них.
// При пустом LibraryID отдаёт сводку по комикс-библиотекам для выбора корня.
func (s *Service) ListFolders(ctx context.Context, query catalog.ComicFolderQuery) (catalog.ComicFolderPage, error) {
	parent, err := catalog.NormalizeComicFolderPath(query.Parent)
	if err != nil {
		return catalog.ComicFolderPage{}, err
	}
	if query.LibraryID == uuid.Nil {
		libraries, err := s.repo.ListComicLibraryFolderSummaries(ctx)
		if err != nil {
			return catalog.ComicFolderPage{}, err
		}
		return catalog.ComicFolderPage{
			Libraries: libraries,
			Parent:    "",
			Folders:   []catalog.ComicFolderItem{},
		}, nil
	}
	if err := validateLibraryIDs([]uuid.UUID{query.LibraryID}); err != nil {
		return catalog.ComicFolderPage{}, err
	}
	folders, err := s.repo.ListComicFolders(ctx, query.LibraryID, parent)
	if err != nil {
		return catalog.ComicFolderPage{}, err
	}
	if folders == nil {
		folders = []catalog.ComicFolderItem{}
	}
	seriesQuery := query.Series
	seriesQuery.LibraryIDs = []uuid.UUID{query.LibraryID}
	seriesQuery.FilterByFolder = true
	seriesQuery.FolderPath = parent
	seriesQuery.IncludeSubfolders = query.IncludeSubfolders
	seriesPage, err := s.ListSeries(ctx, seriesQuery)
	if err != nil {
		return catalog.ComicFolderPage{}, err
	}
	return catalog.ComicFolderPage{
		Parent:  parent,
		Folders: folders,
		Series:  seriesPage,
	}, nil
}

// ListFilterValues возвращает значения фасета серий (ComicInfo, жанры, теги).
func (s *Service) ListFilterValues(ctx context.Context, query catalog.FilterValueQuery) (catalog.FilterValuePage, error) {
	if s.search == nil {
		return catalog.FilterValuePage{}, search.ErrComicIndexSchemaMismatch
	}
	return s.search.ListFilterValues(ctx, query)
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
	if s.progress != nil && len(pubIDs) > 0 {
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
			} else {
				// Частичный прогресс выпуска тоже учитываем в суммарных страницах серии.
				if p, ok := progressMap[issue.ID]; ok && issue.Comic.PageCount > 0 {
					detail.ReadPages += int(math.Round(p.Fraction * float64(issue.Comic.PageCount)))
				}
				if nextUnread == nil && !issue.Comic.IsSpecial {
					id := issue.File.ID
					nextUnread = &id
				}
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
			manifest.PreviousFileID, manifest.PreviousFileFormat,
				manifest.NextFileID, manifest.NextFileFormat, manifest.NextFileSize,
				manifest.NextUnreadFileID, manifest.NextUnreadFileSize = s.neighbours(ctx, issues, pub.ID, userID)
		}
	}
	return manifest, nil
}

func (s *Service) neighbours(
	ctx context.Context,
	issues []catalog.Publication,
	currentID uuid.UUID,
	userID uuid.UUID,
) (prev *uuid.UUID, prevFormat string, next *uuid.UUID, nextFormat string, nextSize *int64,
	nextUnread *uuid.UUID, nextUnreadSize *int64) {
	var readSet map[uuid.UUID]struct{}
	if s.progress != nil {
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
		return nil, "", nil, "", nil, nil, nil
	}
	for i := idx - 1; i >= 0; i-- {
		if issues[i].File != nil {
			id := issues[i].File.ID
			prev = &id
			prevFormat = issues[i].File.Format
			break
		}
	}
	for i := idx + 1; i < len(issues); i++ {
		if issues[i].File != nil {
			id := issues[i].File.ID
			next = &id
			nextFormat = issues[i].File.Format
			size := issues[i].File.Size
			nextSize = &size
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
			size := issue.File.Size
			nextUnreadSize = &size
			break
		}
		_ = i
	}
	return prev, prevFormat, next, nextFormat, nextSize, nextUnread, nextUnreadSize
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
