package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/custom"
	"github.com/blevesearch/bleve/v2/analysis/lang/cjk"
	"github.com/blevesearch/bleve/v2/analysis/lang/de"
	"github.com/blevesearch/bleve/v2/analysis/lang/en"
	"github.com/blevesearch/bleve/v2/analysis/lang/es"
	"github.com/blevesearch/bleve/v2/analysis/lang/ru"
	"github.com/blevesearch/bleve/v2/analysis/token/lowercase"
	bleveunicode "github.com/blevesearch/bleve/v2/analysis/tokenizer/unicode"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search/query"
	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

// comicSeriesIndexBatchSize — размер порции серий при сбросе батча в Bleve.
// Меньше книжного батча: каждая серия агрегирует метаданные десятков выпусков.
const comicSeriesIndexBatchSize = 500

// doneUsersField, seriesWantUsersField, seriesReadingUsersField — поля
// документов серий с пользователями, для которых серия прочитана целиком,
// читается или отложена как «хочу прочитать».
const (
	doneUsersField          = "doneUsers"
	seriesWantUsersField    = "wantUsers"
	seriesReadingUsersField = "readingUsers"
)

// ErrComicIndexSchemaMismatch возвращается при обращении к полям новой схемы
// индекса серий (фасеты ComicInfo, статусы чтения), если индекс создан старой
// версией. Лечится полным пересозданием (Reindex / POST /api/v1/search/reindex).
var ErrComicIndexSchemaMismatch = errors.New(
	"comic series search index has an older schema; run POST /api/v1/search/reindex without libraryId to rebuild it",
)

// ComicSeriesRepository — источник серий комиксов из каталога SQLite:
// потоковое чтение серий, пакетная агрегация их выпусков и гидрация карточек.
type ComicSeriesRepository interface {
	ListComicSeriesForIndex(ctx context.Context, libraryID uuid.UUID, afterID uuid.UUID, limit int) ([]catalog.ComicSeries, error)
	ListComicSeriesByIDs(ctx context.Context, ids []uuid.UUID) ([]catalog.ComicSeries, error)
	ListComicSeriesIssueSummaries(ctx context.Context, seriesIDs []uuid.UUID) (map[uuid.UUID][]catalog.ComicSeriesIssueSummary, error)
}

// ComicSeriesIndex — Bleve-индекс серий комиксов и манги: полнотекстовый
// поиск по названию и метаданным выпусков, фасеты ComicInfo, фильтрация по
// эффективному статусу чтения пользователя.
type ComicSeriesIndex struct {
	path string
	repo ComicSeriesRepository

	indexMu             sync.RWMutex
	index               bleve.Index
	schemaHasComicInfo  bool
	schemaHasReadStatus bool
	schemaHasFolders    bool

	dictMu        sync.RWMutex
	dictSnapshots map[string]*fieldDictSnapshot

	syncMu  sync.Mutex
	readSet ReadSetProvider
}

// OpenComicSeriesIndex открывает существующий индекс серий по пути path или
// создаёт новый. Возвращает created=true, если индекс был только что создан.
func OpenComicSeriesIndex(path string, repo ComicSeriesRepository) (*ComicSeriesIndex, bool, error) {
	if path == "" {
		return nil, false, fmt.Errorf("comic series index path is required")
	}
	if repo == nil {
		return nil, false, fmt.Errorf("comic series repository is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, fmt.Errorf("create comic series index directory: %w", err)
	}
	indexMapping, err := buildComicSeriesMapping()
	if err != nil {
		return nil, false, fmt.Errorf("build comic series mapping: %w", err)
	}
	index, err := bleve.Open(path)
	created := false
	if err != nil {
		index, err = bleve.New(path, indexMapping)
		created = err == nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("open Bleve comic series index %q: %w", path, err)
	}
	result := &ComicSeriesIndex{
		path:                path,
		repo:                repo,
		index:               index,
		schemaHasComicInfo:  indexMappingHasField(index, "medium") && indexMappingHasField(index, "characters_display"),
		schemaHasReadStatus: indexMappingHasField(index, doneUsersField) && indexMappingHasField(index, seriesReadingUsersField),
		schemaHasFolders: indexMappingHasField(index, "folderPath") &&
			indexMappingHasField(index, "publisherExact") && indexMappingHasField(index, "hasPublisher"),
	}
	logger().Info("comic series search index opened",
		"path", path,
		"created", created,
		"schema_has_comic_info", result.schemaHasComicInfo,
		"schema_has_read_status", result.schemaHasReadStatus,
		"schema_has_folders", result.schemaHasFolders,
	)
	return result, created, nil
}

// SetReadSetProvider подключает проекцию статусов чтения users.sqlite для
// декорации документов серий при синхронизации.
func (index *ComicSeriesIndex) SetReadSetProvider(provider ReadSetProvider) {
	index.readSet = provider
}

// NeedsReindex сообщает, что схема индекса устарела и требует пересоздания.
func (index *ComicSeriesIndex) NeedsReindex() bool {
	index.indexMu.RLock()
	defer index.indexMu.RUnlock()
	return !index.schemaHasComicInfo || !index.schemaHasReadStatus || !index.schemaHasFolders
}

// Recreate полностью пересоздаёт индекс серий с актуальной схемой.
func (index *ComicSeriesIndex) Recreate() error {
	index.syncMu.Lock()
	defer index.syncMu.Unlock()

	index.indexMu.Lock()
	defer index.indexMu.Unlock()
	start := time.Now()
	if err := index.index.Close(); err != nil {
		return fmt.Errorf("close comic series index for rebuild: %w", err)
	}
	if err := os.RemoveAll(index.path); err != nil {
		return fmt.Errorf("remove comic series index %q: %w", index.path, err)
	}
	indexMapping, err := buildComicSeriesMapping()
	if err != nil {
		return err
	}
	newIndex, err := bleve.New(index.path, indexMapping)
	if err != nil {
		return fmt.Errorf("create comic series index %q: %w", index.path, err)
	}
	index.index = newIndex
	index.schemaHasComicInfo = true
	index.schemaHasReadStatus = true
	index.schemaHasFolders = true
	index.invalidateDictSnapshots()
	logger().Info("comic series search index recreated", "path", index.path, "duration", time.Since(start))
	return nil
}

// buildComicSeriesMapping описывает статическую схему документов серий.
func buildComicSeriesMapping() (*mapping.IndexMappingImpl, error) {
	indexMapping := bleve.NewIndexMapping()
	if err := indexMapping.AddCustomAnalyzer(searchExactAnalyzerName, map[string]interface{}{
		"type":          custom.Name,
		"tokenizer":     bleveunicode.Name,
		"token_filters": []string{lowercase.Name},
	}); err != nil {
		return nil, fmt.Errorf("define comic series exact analyzer: %w", err)
	}
	indexMapping.DefaultMapping.Dynamic = false

	doc := bleve.NewDocumentMapping()
	doc.AddFieldMappingsAt("id", keywordField(true))
	doc.AddFieldMappingsAt("libraryId", keywordField(true))
	doc.AddFieldMappingsAt("sortName", keywordField(true))
	doc.AddFieldMappingsAt("updatedAt", datetimeField(true))
	doc.AddFieldMappingsAt("startingYear", bleve.NewNumericFieldMapping())
	doc.AddFieldMappingsAt("totalIssues", bleve.NewNumericFieldMapping())
	doc.AddFieldMappingsAt("language", keywordField(true))
	doc.AddFieldMappingsAt("medium", keywordField(true))
	doc.AddFieldMappingsAt("folderPath", keywordField(true))
	doc.AddFieldMappingsAt("publisherExact", keywordField(true))
	doc.AddFieldMappingsAt("hasPublisher", bleve.NewBooleanFieldMapping())
	doc.AddFieldMappingsAt(doneUsersField, keywordField(false))
	doc.AddFieldMappingsAt(seriesWantUsersField, keywordField(false))
	doc.AddFieldMappingsAt(seriesReadingUsersField, keywordField(false))

	doc.AddFieldMappingsAt("name_exact", textField(searchExactAnalyzerName))
	doc.AddFieldMappingsAt("localized_exact", textField(searchExactAnalyzerName))
	doc.AddFieldMappingsAt("name", textField(""))
	doc.AddFieldMappingsAt("name_ru", textField(ru.AnalyzerName))
	doc.AddFieldMappingsAt("name_en", textField(en.AnalyzerName))
	doc.AddFieldMappingsAt("name_de", textField(de.AnalyzerName))
	doc.AddFieldMappingsAt("name_es", textField(es.AnalyzerName))
	doc.AddFieldMappingsAt("name_cjk", textField(cjk.AnalyzerName))
	doc.AddFieldMappingsAt("summary", textField(""))

	doc.AddFieldMappingsAt("issueKinds", keywordField(true))
	doc.AddFieldMappingsAt("readingDirections", keywordField(true))
	for _, field := range comicSeriesListFieldNames {
		doc.AddFieldMappingsAt(field+"_raw", keywordField(false))
		doc.AddFieldMappingsAt(field+"_display", keywordField(true))
	}
	doc.AddFieldMappingsAt("seriesCreditsText", textField(""))
	doc.AddFieldMappingsAt("seriesStoryArcs", textField(""))
	doc.AddFieldMappingsAt("seriesCharacters", textField(""))
	doc.AddFieldMappingsAt("seriesWriters_exact", textField(searchExactAnalyzerName))
	doc.AddFieldMappingsAt("seriesCharacters_exact", textField(searchExactAnalyzerName))

	indexMapping.DefaultMapping = doc
	return indexMapping, nil
}

var comicSeriesListFieldNames = []string{
	"publishers", "imprints", "ageRatings", "comicFormats", "storyArcs",
	"characters", "teams", "locations", "writers", "artists", "inkers",
	"colorists", "letterers", "editors", "translators", "genres", "keywords", "volumes",
}

type comicSeriesDocument struct {
	ID                string    `json:"id"`
	LibraryID         string    `json:"libraryId"`
	SortName          string    `json:"sortName"`
	UpdatedAt         time.Time `json:"updatedAt"`
	StartingYear      int       `json:"startingYear,omitempty"`
	TotalIssues       int       `json:"totalIssues"`
	Language          string    `json:"language,omitempty"`
	Medium            string    `json:"medium,omitempty"`
	FolderPath        string    `json:"folderPath"`
	PublisherExact    string    `json:"publisherExact,omitempty"`
	HasPublisher      bool      `json:"hasPublisher"`
	DoneUsers         []string  `json:"doneUsers,omitempty"`
	WantUsers         []string  `json:"wantUsers,omitempty"`
	ReadingUsers      []string  `json:"readingUsers,omitempty"`
	NameExact         string    `json:"name_exact,omitempty"`
	LocalizedExact    string    `json:"localized_exact,omitempty"`
	Name              string    `json:"name,omitempty"`
	NameRu            string    `json:"name_ru,omitempty"`
	NameEn            string    `json:"name_en,omitempty"`
	NameDe            string    `json:"name_de,omitempty"`
	NameEs            string    `json:"name_es,omitempty"`
	NameCJK           string    `json:"name_cjk,omitempty"`
	Summary           string    `json:"summary,omitempty"`
	IssueKinds        []string  `json:"issueKinds,omitempty"`
	ReadingDirections []string  `json:"readingDirections,omitempty"`

	PublishersRaw       []string `json:"publishers_raw,omitempty"`
	ImprintsRaw         []string `json:"imprints_raw,omitempty"`
	AgeRatingsRaw       []string `json:"ageRatings_raw,omitempty"`
	ComicFormatsRaw     []string `json:"comicFormats_raw,omitempty"`
	StoryArcsRaw        []string `json:"storyArcs_raw,omitempty"`
	CharactersRaw       []string `json:"characters_raw,omitempty"`
	TeamsRaw            []string `json:"teams_raw,omitempty"`
	LocationsRaw        []string `json:"locations_raw,omitempty"`
	WritersRaw          []string `json:"writers_raw,omitempty"`
	ArtistsRaw          []string `json:"artists_raw,omitempty"`
	InkersRaw           []string `json:"inkers_raw,omitempty"`
	ColoristsRaw        []string `json:"colorists_raw,omitempty"`
	LetterersRaw        []string `json:"letterers_raw,omitempty"`
	EditorsRaw          []string `json:"editors_raw,omitempty"`
	TranslatorsRaw      []string `json:"translators_raw,omitempty"`
	GenresRaw           []string `json:"genres_raw,omitempty"`
	KeywordsRaw         []string `json:"keywords_raw,omitempty"`
	VolumesRaw          []string `json:"volumes_raw,omitempty"`
	PublishersDisplay   []string `json:"publishers_display,omitempty"`
	ImprintsDisplay     []string `json:"imprints_display,omitempty"`
	AgeRatingsDisplay   []string `json:"ageRatings_display,omitempty"`
	ComicFormatsDisplay []string `json:"comicFormats_display,omitempty"`
	StoryArcsDisplay    []string `json:"storyArcs_display,omitempty"`
	CharactersDisplay   []string `json:"characters_display,omitempty"`
	TeamsDisplay        []string `json:"teams_display,omitempty"`
	LocationsDisplay    []string `json:"locations_display,omitempty"`
	WritersDisplay      []string `json:"writers_display,omitempty"`
	ArtistsDisplay      []string `json:"artists_display,omitempty"`
	InkersDisplay       []string `json:"inkers_display,omitempty"`
	ColoristsDisplay    []string `json:"colorists_display,omitempty"`
	LetterersDisplay    []string `json:"letterers_display,omitempty"`
	EditorsDisplay      []string `json:"editors_display,omitempty"`
	TranslatorsDisplay  []string `json:"translators_display,omitempty"`
	GenresDisplay       []string `json:"genres_display,omitempty"`
	KeywordsDisplay     []string `json:"keywords_display,omitempty"`
	VolumesDisplay      []string `json:"volumes_display,omitempty"`

	CreditsText     string   `json:"seriesCreditsText,omitempty"`
	StoryArcsText   []string `json:"seriesStoryArcs,omitempty"`
	CharactersText  []string `json:"seriesCharacters,omitempty"`
	WritersExact    []string `json:"seriesWriters_exact,omitempty"`
	CharactersExact []string `json:"seriesCharacters_exact,omitempty"`
}

func documentFromComicSeries(
	series catalog.ComicSeries,
	issues []catalog.ComicSeriesIssueSummary,
	statusUsers reading.StatusUsers,
) comicSeriesDocument {
	// В Bleve пустая строка не индексируется как терм, поэтому корень
	// библиотеки кодируем явным разделителем "/".
	folderPath := series.FolderPath
	if folderPath == "" {
		folderPath = "/"
	}
	doc := comicSeriesDocument{
		ID:             series.ID.String(),
		LibraryID:      series.LibraryID.String(),
		SortName:       strings.ToLower(firstNonEmptyTrimmed(series.SortName, series.Name)),
		UpdatedAt:      series.UpdatedAt.UTC(),
		StartingYear:   series.StartingYear,
		TotalIssues:    len(issues),
		Language:       normalizeLanguageCode(series.Language),
		Medium:         string(series.Medium),
		FolderPath:     folderPath,
		PublisherExact: series.Publisher,
		HasPublisher:   series.Publisher != "",
		DoneUsers:      uuidStrings(statusUsers.Done),
		WantUsers:      uuidStrings(statusUsers.Want),
		ReadingUsers:   uuidStrings(statusUsers.Reading),
		NameExact:      series.Name,
		LocalizedExact: series.LocalizedName,
		Summary:        series.Summary,
	}
	switch seriesAnalyzerKey(series.Language) {
	case ru.AnalyzerName:
		doc.NameRu = series.Name
	case en.AnalyzerName:
		doc.NameEn = series.Name
	case de.AnalyzerName:
		doc.NameDe = series.Name
	case es.AnalyzerName:
		doc.NameEs = series.Name
	case cjk.AnalyzerName:
		doc.NameCJK = series.Name
	default:
		doc.Name = series.Name
	}
	// Название серии почти всегда на языке оригинала, даже если язык чтения
	// не указан: дублируем в стандартное поле для поиска без стемминга.
	if doc.Name == "" && series.Language == "" {
		doc.Name = series.Name
	}

	publishers := singleComicList(series.Publisher)
	imprints := singleComicList(series.Imprint)
	ageRatings := singleComicList(series.AgeRating)
	var (
		formats, storyArcs, characters, teams, locations, writers, artists []string
		inkers, colorists, letterers, editors, translators                 []string
		genres, keywords, volumes, issueKinds, directions                  []string
		textParts                                                          []string
	)
	add := func(target *[]string, values ...string) {
		*target = appendUniqueFold(*target, values...)
	}
	for _, issue := range issues {
		var info comicInfoIndexSnapshot
		if issue.ComicInfoJSON != "" && issue.ComicInfoJSON != "{}" {
			_ = json.Unmarshal([]byte(issue.ComicInfoJSON), &info)
		}
		if doc.Medium == "" && issue.Medium != "" {
			doc.Medium = string(issue.Medium)
		}
		add(&publishers, singleComicList(issue.Publisher)...)
		add(&imprints, singleComicList(issue.Imprint)...)
		add(&ageRatings, singleComicList(issue.AgeRating)...)
		add(&formats, singleComicList(issue.Format)...)
		add(&storyArcs, singleComicList(issue.StoryArc)...)
		add(&volumes, singleComicList(issue.Volume)...)
		add(&issueKinds, string(issue.IssueKind))
		add(&directions, string(issue.ReadingDirection))
		add(&genres, issue.Genres...)
		add(&keywords, issue.Keywords...)
		issueWriters := catalog.SplitComicList(info.Writer)
		issueArtists := appendUniqueFold(catalog.SplitComicList(info.Penciller), catalog.SplitComicList(info.CoverArtist)...)
		issueCharacters := catalog.SplitComicList(info.Characters)
		add(&writers, issueWriters...)
		add(&artists, issueArtists...)
		add(&inkers, catalog.SplitComicList(info.Inker)...)
		add(&colorists, catalog.SplitComicList(info.Colorist)...)
		add(&letterers, catalog.SplitComicList(info.Letterer)...)
		add(&editors, catalog.SplitComicList(info.Editor)...)
		add(&translators, catalog.SplitComicList(info.Translator)...)
		add(&characters, issueCharacters...)
		add(&teams, catalog.SplitComicList(info.Teams)...)
		add(&locations, catalog.SplitComicList(info.Locations)...)
		textParts = append(textParts, info.Summary, info.Notes, info.SeriesGroup, strings.Join(issueArtists, " "))
	}

	if doc.Medium == "" {
		doc.Medium = string(catalog.ComicMediumComic)
	}
	slices.Sort(volumes)
	doc.IssueKinds = issueKinds
	doc.ReadingDirections = directions
	setSeriesListFields(&doc, "publishers", publishers)
	setSeriesListFields(&doc, "imprints", imprints)
	setSeriesListFields(&doc, "ageRatings", ageRatings)
	setSeriesListFields(&doc, "comicFormats", formats)
	setSeriesListFields(&doc, "storyArcs", storyArcs)
	setSeriesListFields(&doc, "characters", characters)
	setSeriesListFields(&doc, "teams", teams)
	setSeriesListFields(&doc, "locations", locations)
	setSeriesListFields(&doc, "writers", writers)
	setSeriesListFields(&doc, "artists", artists)
	setSeriesListFields(&doc, "inkers", inkers)
	setSeriesListFields(&doc, "colorists", colorists)
	setSeriesListFields(&doc, "letterers", letterers)
	setSeriesListFields(&doc, "editors", editors)
	setSeriesListFields(&doc, "translators", translators)
	setSeriesListFields(&doc, "genres", genres)
	setSeriesListFields(&doc, "keywords", keywords)
	setSeriesListFields(&doc, "volumes", volumes)

	doc.StoryArcsText = nonEmptyStrings(storyArcs)
	doc.CharactersText = nonEmptyStrings(characters)
	doc.WritersExact = nonEmptyStrings(writers)
	doc.CharactersExact = nonEmptyStrings(characters)
	doc.CreditsText = strings.Join(nonEmptyStrings(textParts), " ")
	return doc
}

func setSeriesListFields(doc *comicSeriesDocument, prefix string, values []string) {
	if len(values) == 0 {
		return
	}
	raw := lowerStrings(values)
	display := nonEmptyStrings(values)
	switch prefix {
	case "publishers":
		doc.PublishersRaw, doc.PublishersDisplay = raw, display
	case "imprints":
		doc.ImprintsRaw, doc.ImprintsDisplay = raw, display
	case "ageRatings":
		doc.AgeRatingsRaw, doc.AgeRatingsDisplay = raw, display
	case "comicFormats":
		doc.ComicFormatsRaw, doc.ComicFormatsDisplay = raw, display
	case "storyArcs":
		doc.StoryArcsRaw, doc.StoryArcsDisplay = raw, display
	case "characters":
		doc.CharactersRaw, doc.CharactersDisplay = raw, display
	case "teams":
		doc.TeamsRaw, doc.TeamsDisplay = raw, display
	case "locations":
		doc.LocationsRaw, doc.LocationsDisplay = raw, display
	case "writers":
		doc.WritersRaw, doc.WritersDisplay = raw, display
	case "artists":
		doc.ArtistsRaw, doc.ArtistsDisplay = raw, display
	case "inkers":
		doc.InkersRaw, doc.InkersDisplay = raw, display
	case "colorists":
		doc.ColoristsRaw, doc.ColoristsDisplay = raw, display
	case "letterers":
		doc.LetterersRaw, doc.LetterersDisplay = raw, display
	case "editors":
		doc.EditorsRaw, doc.EditorsDisplay = raw, display
	case "translators":
		doc.TranslatorsRaw, doc.TranslatorsDisplay = raw, display
	case "genres":
		doc.GenresRaw, doc.GenresDisplay = raw, display
	case "keywords":
		doc.KeywordsRaw, doc.KeywordsDisplay = raw, display
	case "volumes":
		doc.VolumesRaw, doc.VolumesDisplay = raw, display
	}
}

// AggregateComicSeriesStatusUsers вычисляет статус серии по её выпускам:
//   - done: прочитаны все доступные обычные (не special/extra) выпуски
//     (если обычных нет — все доступные; серия без доступных выпусков не done);
//   - reading: серия не завершена, но есть хотя бы один читаемый или частично
//     прочитанный выпуск;
//   - want: серия не завершена, и хотя бы один выпуск отложен как want.
func AggregateComicSeriesStatusUsers(
	issues []catalog.ComicSeriesIssueSummary,
	statusByPublication map[uuid.UUID]reading.StatusUsers,
) reading.StatusUsers {
	var target, available []uuid.UUID
	for _, issue := range issues {
		if !issue.Available {
			continue
		}
		available = append(available, issue.PublicationID)
		if !issue.IsSpecial && issue.IssueKind != catalog.ComicIssueSpecial && issue.IssueKind != catalog.ComicIssueExtra {
			target = append(target, issue.PublicationID)
		}
	}
	if len(target) == 0 {
		target = available
	}
	if len(target) == 0 {
		return reading.StatusUsers{}
	}

	users := make(map[uuid.UUID]struct{})
	for _, issue := range issues {
		st := statusByPublication[issue.PublicationID]
		for _, id := range st.Done {
			users[id] = struct{}{}
		}
		for _, id := range st.Reading {
			users[id] = struct{}{}
		}
		for _, id := range st.Want {
			users[id] = struct{}{}
		}
	}

	var result reading.StatusUsers
	for userID := range users {
		readCount := 0
		for _, pubID := range target {
			if slices.Contains(statusByPublication[pubID].Done, userID) {
				readCount++
			}
		}
		if readCount == len(target) {
			result.Done = append(result.Done, userID)
			continue
		}
		if readCount > 0 {
			result.Reading = append(result.Reading, userID)
		} else {
			for _, issue := range issues {
				if slices.Contains(statusByPublication[issue.PublicationID].Reading, userID) {
					result.Reading = append(result.Reading, userID)
					break
				}
			}
		}
		for _, issue := range issues {
			if slices.Contains(statusByPublication[issue.PublicationID].Want, userID) {
				result.Want = append(result.Want, userID)
				break
			}
		}
	}
	sortUUIDs(result.Done)
	sortUUIDs(result.Reading)
	sortUUIDs(result.Want)
	return result
}

func sortUUIDs(ids []uuid.UUID) {
	slices.SortFunc(ids, func(a, b uuid.UUID) int {
		return strings.Compare(a.String(), b.String())
	})
}

// IndexSeries обновляет один документ серии в индексе (точечное обновление
// статуса чтения без полной пересинхронизации библиотеки).
func (index *ComicSeriesIndex) IndexSeries(ctx context.Context, seriesID uuid.UUID) error {
	index.indexMu.RLock()
	hasReadStatus := index.schemaHasReadStatus
	index.indexMu.RUnlock()
	if !hasReadStatus {
		return ErrComicIndexSchemaMismatch
	}
	seriesList, err := index.repo.ListComicSeriesByIDs(ctx, []uuid.UUID{seriesID})
	if err != nil {
		return fmt.Errorf("load comic series %s: %w", seriesID, err)
	}
	if len(seriesList) == 0 {
		return nil
	}
	summaries, err := index.repo.ListComicSeriesIssueSummaries(ctx, []uuid.UUID{seriesID})
	if err != nil {
		return fmt.Errorf("load comic series issues %s: %w", seriesID, err)
	}
	issues := summaries[seriesID]
	var statusUsers reading.StatusUsers
	if index.readSet != nil && len(issues) > 0 {
		pubIDs := make([]uuid.UUID, 0, len(issues))
		for _, issue := range issues {
			pubIDs = append(pubIDs, issue.PublicationID)
		}
		byPub, err := index.readSet.ReadStatusUsersByPublications(ctx, pubIDs)
		if err != nil {
			logger().WarnContext(ctx, "load series read users failed", "series_id", seriesID, "error", err)
		} else {
			statusUsers = AggregateComicSeriesStatusUsers(issues, byPub)
		}
	}
	index.indexMu.RLock()
	defer index.indexMu.RUnlock()
	if err := index.index.Index(seriesID.String(), documentFromComicSeries(seriesList[0], issues, statusUsers)); err != nil {
		return fmt.Errorf("index comic series %s: %w", seriesID, err)
	}
	return nil
}

// SyncLibrary пересинхронизирует серии одной комикс-библиотеки в Bleve:
// удаляет прежние документы библиотеки и индексирует активные серии из SQLite
// вместе с агрегатами метаданных выпусков и статусами чтения.
// Реализует importing.SearchSync.
func (index *ComicSeriesIndex) SyncLibrary(ctx context.Context, libraryID uuid.UUID) error {
	start := time.Now()
	index.syncMu.Lock()
	defer index.syncMu.Unlock()

	index.indexMu.RLock()
	defer index.indexMu.RUnlock()

	if err := index.deleteLibraryDocuments(ctx, libraryID); err != nil {
		return err
	}

	afterID := uuid.Nil
	total := 0
	batch := index.index.NewBatch()
	defer batch.Reset()

	flush := func() error {
		if batch.Size() == 0 {
			return nil
		}
		if err := index.index.Batch(batch); err != nil {
			return fmt.Errorf("index comic series batch: %w", err)
		}
		batch.Reset()
		return nil
	}

	for {
		seriesList, err := index.repo.ListComicSeriesForIndex(ctx, libraryID, afterID, comicSeriesIndexBatchSize)
		if err != nil {
			return fmt.Errorf("list comic series for index: %w", err)
		}
		if len(seriesList) == 0 {
			break
		}
		seriesIDs := make([]uuid.UUID, len(seriesList))
		for i, series := range seriesList {
			seriesIDs[i] = series.ID
		}
		summaries, err := index.repo.ListComicSeriesIssueSummaries(ctx, seriesIDs)
		if err != nil {
			return fmt.Errorf("list comic series issue summaries: %w", err)
		}
		statusByPub := make(map[uuid.UUID]reading.StatusUsers)
		if index.readSet != nil {
			var pubIDs []uuid.UUID
			for _, issues := range summaries {
				for _, issue := range issues {
					pubIDs = append(pubIDs, issue.PublicationID)
				}
			}
			if len(pubIDs) > 0 {
				statusByPub, err = index.readSet.ReadStatusUsersByPublications(ctx, pubIDs)
				if err != nil {
					logger().WarnContext(ctx, "load comic series read users failed", "library_id", libraryID, "error", err)
					statusByPub = nil
				}
			}
		}
		for _, series := range seriesList {
			issues := summaries[series.ID]
			status := AggregateComicSeriesStatusUsers(issues, statusByPub)
			if err := batch.Index(series.ID.String(), documentFromComicSeries(series, issues, status)); err != nil {
				return fmt.Errorf("index comic series %s: %w", series.ID, err)
			}
			total++
		}
		if err := flush(); err != nil {
			return err
		}
		if len(seriesList) < comicSeriesIndexBatchSize {
			break
		}
		afterID = seriesList[len(seriesList)-1].ID
	}
	logger().InfoContext(ctx, "comic series search sync completed",
		"library_id", libraryID, "count", total, "duration", time.Since(start))
	return nil
}

func (index *ComicSeriesIndex) deleteLibraryDocuments(ctx context.Context, libraryID uuid.UUID) error {
	termQuery := bleve.NewTermQuery(libraryID.String())
	termQuery.SetField("libraryId")
	from := 0
	batch := index.index.NewBatch()
	defer batch.Reset()
	for {
		request := bleve.NewSearchRequestOptions(termQuery, deleteSearchSize, from, false)
		request.Score = bleve.ScoreNone
		result, err := index.index.SearchInContext(ctx, request)
		if err != nil {
			return fmt.Errorf("find comic series of library %s: %w", libraryID, err)
		}
		for _, hit := range result.Hits {
			batch.Delete(hit.ID)
		}
		if len(result.Hits) < deleteSearchSize {
			break
		}
		from += deleteSearchSize
	}
	if batch.Size() == 0 {
		return nil
	}
	if err := index.index.Batch(batch); err != nil {
		return fmt.Errorf("remove comic series of library %s: %w", libraryID, err)
	}
	return nil
}

// Close закрывает Bleve-индекс серий.
func (index *ComicSeriesIndex) Close() error {
	index.indexMu.Lock()
	defer index.indexMu.Unlock()
	index.invalidateDictSnapshots()
	return index.index.Close()
}

var (
	seriesSearchExactFields = []searchFieldSpec{
		{"name_exact", 20},
		{"localized_exact", 12},
		{"seriesWriters_exact", 3},
		{"seriesCharacters_exact", 3},
	}
	seriesSearchTextFields = []searchFieldSpec{
		{"name", 5},
		{"name_ru", 5},
		{"name_en", 5},
		{"name_de", 5},
		{"name_es", 5},
		{"name_cjk", 5},
		{"summary", 0.5},
		{"seriesStoryArcs", 1.5},
		{"seriesCharacters", 1.5},
		{"seriesCreditsText", 0.8},
	}
)

// Search выполняет поиск серий с фильтрами ComicInfo, сортировкой и
// персональными фильтрами статуса чтения. Возвращает идентификаторы страницы,
// общее число совпадений и признак следующей страницы.
func (index *ComicSeriesIndex) Search(
	ctx context.Context,
	seriesQuery catalog.ComicSeriesQuery,
) ([]uuid.UUID, int, bool, error) {
	if err := catalog.NormalizeComicSeriesQuery(&seriesQuery); err != nil {
		return nil, 0, false, err
	}
	// Не-nil пустой список ID — активный фильтр без совпадений (например,
	// пользователь не отметил ни одной серии выбранным статусом).
	if seriesQuery.IDs != nil && len(seriesQuery.IDs) == 0 {
		return []uuid.UUID{}, 0, false, nil
	}

	index.indexMu.RLock()
	defer index.indexMu.RUnlock()
	if !seriesQuery.Comic.Empty() && !index.schemaHasComicInfo {
		return nil, 0, false, ErrComicIndexSchemaMismatch
	}
	if (seriesQuery.HideRead || len(seriesQuery.ReadingStatuses) > 0) && !index.schemaHasReadStatus {
		return nil, 0, false, ErrComicIndexSchemaMismatch
	}
	if (seriesQuery.FilterByFolder || seriesQuery.PublisherExact != "" || seriesQuery.EmptyPublisher) && !index.schemaHasFolders {
		return nil, 0, false, ErrComicIndexSchemaMismatch
	}

	must := make([]query.Query, 0, 8)
	if seriesQuery.IDs != nil {
		// DocIDQuery работает по внутренним ID документов Bleve, которые
		// равны series.ID.String() при индексации. Учитывается и в total.
		idStrings := make([]string, 0, len(seriesQuery.IDs))
		for _, id := range seriesQuery.IDs {
			idStrings = append(idStrings, id.String())
		}
		must = append(must, bleve.NewDocIDQuery(idStrings))
	}
	if len(seriesQuery.LibraryIDs) > 0 {
		libraryQueries := make([]query.Query, 0, len(seriesQuery.LibraryIDs))
		for _, id := range seriesQuery.LibraryIDs {
			libraryQueries = append(libraryQueries, termFilter("libraryId", id.String()))
		}
		must = append(must, orFilters(libraryQueries))
	}
	if seriesQuery.FilterByFolder {
		if seriesQuery.FolderPath == "" {
			if !seriesQuery.IncludeSubfolders {
				must = append(must, termFilter("folderPath", "/"))
			}
		} else if seriesQuery.IncludeSubfolders {
			must = append(must, orFilters([]query.Query{
				termFilter("folderPath", seriesQuery.FolderPath),
				prefixFilter("folderPath", seriesQuery.FolderPath+"/"),
			}))
		} else {
			must = append(must, termFilter("folderPath", seriesQuery.FolderPath))
		}
	}
	if seriesQuery.EmptyPublisher {
		must = append(must, termFilter("hasPublisher", "F"))
	} else if seriesQuery.PublisherExact != "" {
		must = append(must, termFilter("publisherExact", seriesQuery.PublisherExact))
	}
	if !seriesQuery.Comic.Empty() {
		must = append(must, buildSeriesFilterQueries(seriesQuery.Comic)...)
	}
	if seriesQuery.YearMin != 0 || seriesQuery.YearMax != 0 {
		yearMin := seriesQuery.YearMin
		if yearMin == 0 {
			yearMin = 1
		}
		must = append(must, numericFilter("startingYear", yearMin, seriesQuery.YearMax))
	}

	var mustNot []query.Query
	if seriesQuery.HideRead {
		mustNot = append(mustNot, termFilter(doneUsersField, seriesQuery.ReaderID.String()))
	}
	if len(seriesQuery.ReadingStatuses) > 0 {
		mustNot = append(mustNot, buildSeriesReadingStatusMustNot(seriesQuery.ReadingStatuses, seriesQuery.ReaderID)...)
		if positive := buildSeriesReadingStatusPositive(seriesQuery.ReadingStatuses, seriesQuery.ReaderID); positive != nil {
			must = append(must, positive)
		}
	}

	var sorting []string
	if search := strings.TrimSpace(seriesQuery.Search); search != "" {
		textQuery, _ := buildTextSearchQueryFields(search, seriesSearchExactFields, seriesSearchTextFields, false)
		must = append(must, textQuery)
		sorting = []string{"-_score", "sortName", "id"}
	} else {
		must = append(must, bleve.NewMatchAllQuery())
		sorting = seriesSortOrder(seriesQuery)
	}

	request := bleve.NewSearchRequestOptions(
		query.NewBooleanQuery(must, nil, mustNot),
		seriesQuery.PageSize+1,
		(seriesQuery.Page-1)*seriesQuery.PageSize,
		false,
	)
	request.SortBy(sorting)
	if seriesQuery.Sort != "relevance" || strings.TrimSpace(seriesQuery.Search) == "" {
		request.Score = bleve.ScoreNone
	}

	start := time.Now()
	result, err := index.index.SearchInContext(ctx, request)
	if err != nil {
		logger().ErrorContext(ctx, "Bleve comic series search failed", "error", err)
		return nil, 0, false, fmt.Errorf("search Bleve comic series index: %w", err)
	}
	if log := logger(); log.Enabled(ctx, slog.LevelDebug) {
		log.DebugContext(ctx, "comic series search executed",
			"query", truncateQuery(seriesQuery.Search),
			"hits", len(result.Hits),
			"total", result.Total,
			"duration", time.Since(start),
		)
	}

	hasMore := len(result.Hits) > seriesQuery.PageSize
	ids := make([]uuid.UUID, 0, min(len(result.Hits), seriesQuery.PageSize))
	for _, hit := range result.Hits {
		if len(ids) >= seriesQuery.PageSize {
			break
		}
		id, err := uuid.Parse(hit.ID)
		if err != nil {
			return nil, 0, false, fmt.Errorf("parse comic series result ID %q: %w", hit.ID, err)
		}
		ids = append(ids, id)
	}
	return ids, int(result.Total), hasMore, nil
}

func seriesSortOrder(seriesQuery catalog.ComicSeriesQuery) []string {
	prefix := ""
	if seriesQuery.Order == catalog.SortOrderDescending {
		prefix = "-"
	}
	switch seriesQuery.Sort {
	case "startingYear":
		// Серии без года (0) при asc уходят в начало — поднимаем известные годы
		// при desc; tie-break по названию сохраняет стабильность.
		return []string{prefix + "startingYear", "sortName", "id"}
	case "updatedAt":
		return []string{prefix + "updatedAt", "sortName", "id"}
	default:
		return []string{prefix + "sortName", "id"}
	}
}

func buildSeriesFilterQueries(filter catalog.ComicIssueFilter) []query.Query {
	queries := make([]query.Query, 0, 8)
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
		{"publishers_raw", filter.Publishers},
		{"imprints_raw", filter.Imprints},
		{"ageRatings_raw", filter.AgeRatings},
		{"comicFormats_raw", filter.Formats},
		{"storyArcs_raw", filter.StoryArcs},
		{"characters_raw", filter.Characters},
		{"teams_raw", filter.Teams},
		{"locations_raw", filter.Locations},
		{"writers_raw", filter.Writers},
		{"artists_raw", filter.Artists},
		{"inkers_raw", filter.Inkers},
		{"colorists_raw", filter.Colorists},
		{"letterers_raw", filter.Letterers},
		{"editors_raw", filter.Editors},
		{"translators_raw", filter.Translators},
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
	return queries
}

func buildSeriesReadingStatusPositive(statuses []string, readerID uuid.UUID) query.Query {
	if slices.Contains(statuses, catalog.ReadingStatusNotStarted) {
		return nil
	}
	reader := readerID.String()
	fields := map[string]string{
		catalog.ReadingStatusDone:    doneUsersField,
		catalog.ReadingStatusWant:    seriesWantUsersField,
		catalog.ReadingStatusReading: seriesReadingUsersField,
	}
	disjuncts := make([]query.Query, 0, len(statuses))
	for _, status := range statuses {
		if field, ok := fields[status]; ok {
			disjuncts = append(disjuncts, termFilter(field, reader))
		}
	}
	if len(disjuncts) == 0 {
		return nil
	}
	return orFilters(disjuncts)
}

func buildSeriesReadingStatusMustNot(statuses []string, readerID uuid.UUID) []query.Query {
	if !slices.Contains(statuses, catalog.ReadingStatusNotStarted) {
		return nil
	}
	reader := readerID.String()
	var mustNot []query.Query
	for status, field := range map[string]string{
		catalog.ReadingStatusDone:    doneUsersField,
		catalog.ReadingStatusWant:    seriesWantUsersField,
		catalog.ReadingStatusReading: seriesReadingUsersField,
	} {
		if !slices.Contains(statuses, status) {
			mustNot = append(mustNot, termFilter(field, reader))
		}
	}
	return mustNot
}

// seriesFilterValueFields сопоставляет логическое поле фасета серий полю
// отображения (с DocValues) и «сырому» lowercase-полю для подстроки.
var seriesFilterValueFields = map[catalog.FilterValueField]string{
	catalog.FilterValueComicMediums:           "medium",
	catalog.FilterValueComicPublishers:        "publishers_display",
	catalog.FilterValueComicImprints:          "imprints_display",
	catalog.FilterValueComicAgeRatings:        "ageRatings_display",
	catalog.FilterValueComicFormats:           "comicFormats_display",
	catalog.FilterValueComicStoryArcs:         "storyArcs_display",
	catalog.FilterValueComicCharacters:        "characters_display",
	catalog.FilterValueComicTeams:             "teams_display",
	catalog.FilterValueComicLocations:         "locations_display",
	catalog.FilterValueComicWriters:           "writers_display",
	catalog.FilterValueComicArtists:           "artists_display",
	catalog.FilterValueComicInkers:            "inkers_display",
	catalog.FilterValueComicColorists:         "colorists_display",
	catalog.FilterValueComicLetterers:         "letterers_display",
	catalog.FilterValueComicEditors:           "editors_display",
	catalog.FilterValueComicTranslators:       "translators_display",
	catalog.FilterValueComicIssueKinds:        "issueKinds",
	catalog.FilterValueComicReadingDirections: "readingDirections",
}

var seriesFilterMatchFields = map[catalog.FilterValueField]string{
	catalog.FilterValueComicMediums:           "medium",
	catalog.FilterValueComicPublishers:        "publishers_raw",
	catalog.FilterValueComicImprints:          "imprints_raw",
	catalog.FilterValueComicAgeRatings:        "ageRatings_raw",
	catalog.FilterValueComicFormats:           "comicFormats_raw",
	catalog.FilterValueComicStoryArcs:         "storyArcs_raw",
	catalog.FilterValueComicCharacters:        "characters_raw",
	catalog.FilterValueComicTeams:             "teams_raw",
	catalog.FilterValueComicLocations:         "locations_raw",
	catalog.FilterValueComicWriters:           "writers_raw",
	catalog.FilterValueComicArtists:           "artists_raw",
	catalog.FilterValueComicInkers:            "inkers_raw",
	catalog.FilterValueComicColorists:         "colorists_raw",
	catalog.FilterValueComicLetterers:         "letterers_raw",
	catalog.FilterValueComicEditors:           "editors_raw",
	catalog.FilterValueComicTranslators:       "translators_raw",
	catalog.FilterValueComicIssueKinds:        "issueKinds",
	catalog.FilterValueComicReadingDirections: "readingDirections",
}

// FilterValues возвращает значения фасета серий (из кэшированного снимка
// словаря глобально или фасетным запросом по одной библиотеке).
func (index *ComicSeriesIndex) FilterValues(
	ctx context.Context,
	filterQuery catalog.FilterValueQuery,
) (catalog.FilterValuePage, error) {
	if err := catalog.NormalizeFilterValueQuery(&filterQuery); err != nil {
		return catalog.FilterValuePage{}, err
	}
	field, ok := seriesFilterValueFields[filterQuery.Field]
	if !ok {
		return catalog.FilterValuePage{}, catalog.ValidationError("unsupported comic series filter field")
	}
	index.indexMu.RLock()
	defer index.indexMu.RUnlock()
	if !index.schemaHasComicInfo {
		return catalog.FilterValuePage{}, ErrComicIndexSchemaMismatch
	}
	if filterQuery.LibraryID == uuid.Nil {
		return index.filterValuesFromDictionary(filterQuery, field)
	}
	return index.filterValuesFromFacet(ctx, filterQuery, field)
}

func (index *ComicSeriesIndex) filterValuesFromDictionary(
	filterQuery catalog.FilterValueQuery,
	field string,
) (catalog.FilterValuePage, error) {
	snapshot, err := index.dictSnapshot(field)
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

func (index *ComicSeriesIndex) dictSnapshot(field string) (*fieldDictSnapshot, error) {
	index.dictMu.RLock()
	snapshot := index.dictSnapshots[field]
	index.dictMu.RUnlock()
	if snapshot != nil {
		return snapshot, nil
	}

	index.indexMu.RLock()
	defer index.indexMu.RUnlock()
	index.dictMu.RLock()
	snapshot = index.dictSnapshots[field]
	index.dictMu.RUnlock()
	if snapshot != nil {
		return snapshot, nil
	}

	dict, err := index.index.FieldDict(field)
	if err != nil {
		return nil, fmt.Errorf("comic series field dictionary %q: %w", field, err)
	}
	defer dict.Close()

	terms := make([]dictTerm, 0, 256)
	for {
		entry, err := dict.Next()
		if err != nil {
			return nil, fmt.Errorf("read comic series field dictionary %q: %w", field, err)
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
	index.dictMu.Lock()
	if index.dictSnapshots == nil {
		index.dictSnapshots = make(map[string]*fieldDictSnapshot)
	}
	index.dictSnapshots[field] = snapshot
	index.dictMu.Unlock()
	return snapshot, nil
}

func (index *ComicSeriesIndex) filterValuesFromFacet(
	ctx context.Context,
	filterQuery catalog.FilterValueQuery,
	field string,
) (catalog.FilterValuePage, error) {
	matchField := seriesFilterMatchFields[filterQuery.Field]
	must := []query.Query{termFilter("libraryId", filterQuery.LibraryID.String())}
	if filterQuery.Search != "" {
		value := sanitizeWildcardValue(filterQuery.Search)
		if filterQuery.Match == catalog.FilterValueMatchPrefix {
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
	}
	request := bleve.NewSearchRequestOptions(query.NewBooleanQuery(must, nil, nil), 0, 0, false)
	request.Score = bleve.ScoreNone
	request.AddFacet(string(filterQuery.Field), bleve.NewFacetRequest(field, filterQuery.Limit*4))
	result, err := index.index.SearchInContext(ctx, request)
	if err != nil {
		return catalog.FilterValuePage{}, fmt.Errorf("comic series filter values %q: %w", filterQuery.Field, err)
	}
	facet := result.Facets[string(filterQuery.Field)]
	if facet == nil || facet.Terms == nil {
		return catalog.FilterValuePage{Items: []string{}}, nil
	}
	values := make([]string, 0, len(facet.Terms.Terms()))
	for _, term := range facet.Terms.Terms() {
		if strings.TrimSpace(term.Term) == "" || !filterValueMatches(strings.ToLower(term.Term), filterQuery) {
			continue
		}
		values = append(values, term.Term)
		if len(values) >= filterQuery.Limit {
			break
		}
	}
	return catalog.FilterValuePage{Items: values}, nil
}

func (index *ComicSeriesIndex) invalidateDictSnapshots() {
	index.dictMu.Lock()
	defer index.dictMu.Unlock()
	index.dictSnapshots = make(map[string]*fieldDictSnapshot)
}

func seriesAnalyzerKey(language string) string {
	return analyzerKeyForLanguage(normalizeLanguageCode(language))
}
