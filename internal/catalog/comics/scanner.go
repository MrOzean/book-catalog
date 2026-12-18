package comics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
)

// PreviousComicState — состояние ранее проиндексированного архива:
// позволяет не открывать неизменённый файл повторно.
type PreviousComicState struct {
	Size          int64
	Mtime         time.Time
	PageCount     int
	ComicInfo     *ComicInfo
	ComicInfoJSON string
	ParserVersion int
}

// StateProvider возвращает состояния архивов предыдущего поколения.
type StateProvider interface {
	PreviousComicStates(ctx context.Context, libraryID uuid.UUID) (map[string]PreviousComicState, error)
}

// Scanner — сканер комикс-библиотеки (folder-источник).
type Scanner struct {
	Limits Limits
	States StateProvider
}

type candidateFile struct {
	relPath string
	format  string
	size    int64
	mtime   time.Time
	match   FileMatch
}

func logger() *slog.Logger { return slog.Default().With("component", "comics") }

// Scan обходит дерево библиотеки, группирует архивы в серии, читает
// ComicInfo.xml и страницы новых/изменённых архивов и публикует выпуски.
func (s Scanner) Scan(
	ctx context.Context,
	library catalog.Library,
	options catalog.ImportOptions,
	emitPublication func(catalog.Publication) error,
	emitIssue func(catalog.ScanIssue) error,
) error {
	if strings.TrimSpace(library.RootPath) == "" {
		return catalog.ValidationError("comic library root path is required")
	}
	startedAt := time.Now()
	limits := s.Limits.withDefaults()

	var previous map[string]PreviousComicState
	if s.States != nil {
		states, err := s.States.PreviousComicStates(ctx, library.ID)
		if err != nil {
			return fmt.Errorf("load previous comic states: %w", err)
		}
		previous = states
	}

	// Фаза 1: дешёвая инвентаризация путей без открытия архивов.
	libraryFS := os.DirFS(library.RootPath)
	supported := make(map[string]struct{}, len(options.Formats))
	for _, format := range options.Formats {
		supported["."+strings.ToLower(format)] = struct{}{}
	}
	candidates := make([]candidateFile, 0, 256)
	err := fs.WalkDir(libraryFS, ".", func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if filePath == "." {
				return walkErr
			}
			return emitIssue(catalog.ScanIssue{
				Path:    filePath,
				Code:    string(catalog.ScanIssueCodeFileRead),
				Message: walkErr.Error(),
			})
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if filePath == "." || entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if entry.IsDir() {
			base := entry.Name()
			if strings.HasPrefix(base, ".") || base == "__MACOSX" {
				return fs.SkipDir
			}
			if !options.IncludeSubdirectories && filePath != "." {
				return fs.SkipAll
			}
			return nil
		}
		format := strings.TrimPrefix(strings.ToLower(path.Ext(filePath)), ".")
		if _, ok := supported["."+format]; !ok {
			return nil
		}
		rel := path.Clean(filePath)
		info, err := entry.Info()
		if err != nil {
			return emitIssue(catalog.ScanIssue{
				Path:    rel,
				Code:    string(catalog.ScanIssueCodeFileInfo),
				Message: err.Error(),
			})
		}
		candidates = append(candidates, candidateFile{
			relPath: rel,
			format:  format,
			size:    info.Size(),
			mtime:   info.ModTime().UTC(),
		})
		return nil
	})
	if err != nil {
		return fmt.Errorf("walk comic library: %w", err)
	}

	// Фаза 2: разбор имён и группировка по сериям (без открытия архивов).
	seenIssueNumbers := make(map[string]string, len(candidates))
	seriesNamesByKey := make(map[string]string, len(candidates))
	keysBySeriesName := make(map[string]map[string]struct{}, len(candidates))
	parsed := make([]candidateFile, 0, len(candidates))
	var issues int

	for _, cand := range candidates {
		if path.Dir(cand.relPath) == "." {
			if err := emitIssue(catalog.ScanIssue{
				Path:    cand.relPath,
				Code:    string(catalog.ScanIssueCodeRootLevelFile),
				Message: "comic archive at library root is not assigned to a series directory",
			}); err != nil {
				return err
			}
			issues++
			continue
		}
		// Быстрый разбор без ComicInfo для диагностики структуры.
		match := ParseFile(library.ParserProfile, cand.relPath, nil)
		cand.match = match
		seriesNamesByKey[match.SeriesKey] = match.SeriesName
		byKey := keysBySeriesName[strings.ToLower(match.SeriesName)]
		if byKey == nil {
			byKey = make(map[string]struct{}, 1)
			keysBySeriesName[strings.ToLower(match.SeriesName)] = byKey
		}
		byKey[match.SeriesKey] = struct{}{}
		parsed = append(parsed, cand)
	}

	for seriesName, keys := range keysBySeriesName {
		if len(keys) <= 1 {
			continue
		}
		keyList := make([]string, 0, len(keys))
		for k := range keys {
			keyList = append(keyList, k)
		}
		sort.Strings(keyList)
		for _, cand := range parsed {
			if _, ok := keys[cand.match.SeriesKey]; !ok {
				continue
			}
			if err := emitIssue(catalog.ScanIssue{
				Path: cand.match.FolderPath,
				Code: string(catalog.ScanIssueCodeParallelSeriesDir),
				Message: fmt.Sprintf("series %q appears in parallel directories %v; kept separate",
					seriesName, keyList),
			}); err != nil {
				return err
			}
			issues++
		}
	}

	// Фаза 3: индексация новых/изменённых архивов и эмиссия публикаций.
	// Сортировка по пути делает порядок коммитов и диагностики детерминированным.
	sort.SliceStable(parsed, func(i, j int) bool {
		return NaturalLess(parsed[i].relPath, parsed[j].relPath)
	})

	for _, cand := range parsed {
		if err := ctx.Err(); err != nil {
			return err
		}
		match := ParseFile(library.ParserProfile, cand.relPath, nil)
		var comicInfo *ComicInfo
		comicInfoJSON := "{}"
		pageCount := 0
		reused := false

		if prev, ok := previous[cand.relPath]; ok &&
			prev.ParserVersion == catalog.ComicParserVersion &&
			prev.Size == cand.size &&
			prev.Mtime.Equal(cand.mtime) {
			reused = true
			comicInfo = prev.ComicInfo
			comicInfoJSON = prev.ComicInfoJSON
			pageCount = prev.PageCount
		} else {
			archivePath := path.Join(library.RootPath, cand.relPath)
			archive, err := archives.Open(archivePath)
			if err != nil {
				if err := emitIssue(catalog.ScanIssue{
					Path:    cand.relPath,
					Code:    string(catalog.ScanIssueCodeArchiveReadError),
					Message: err.Error(),
				}); err != nil {
					return err
				}
				issues++
				continue
			}
			index, err := IndexArchive(archive, limits)
			_ = archive.Close()
			if err != nil {
				if err := emitIssue(catalog.ScanIssue{
					Path:    cand.relPath,
					Code:    string(catalog.ScanIssueCodeArchiveReadError),
					Message: err.Error(),
				}); err != nil {
					return err
				}
				issues++
				continue
			}
			pageCount = len(index.Pages)
			comicInfo = index.ComicInfo
			if len(index.Pages) == 0 {
				if err := emitIssue(catalog.ScanIssue{
					Path:    cand.relPath,
					Code:    string(catalog.ScanIssueCodeNoPages),
					Message: "archive contains no supported page images",
				}); err != nil {
					return err
				}
				issues++
			}
			for _, warning := range index.Warnings {
				if err := emitIssue(catalog.ScanIssue{
					Path:    cand.relPath,
					Code:    string(catalog.ScanIssueCodeComicInfoParseError),
					Message: warning,
				}); err != nil {
					return err
				}
				issues++
			}
			if comicInfo != nil {
				data, err := json.Marshal(comicInfo)
				if err != nil {
					return fmt.Errorf("encode ComicInfo %q: %w", cand.relPath, err)
				}
				comicInfoJSON = string(data)
			}
		}

		if comicInfo != nil {
			match = ParseFile(library.ParserProfile, cand.relPath, comicInfo)
		}
		if match.Unparsed {
			if err := emitIssue(catalog.ScanIssue{
				Path:    cand.relPath,
				Code:    string(catalog.ScanIssueCodeUnparsedFilename),
				Message: "could not determine issue/chapter number or series mismatch",
			}); err != nil {
				return err
			}
			issues++
		}
		if comicInfo != nil && comicInfo.Series != "" &&
			library.ParserProfile != catalog.ParserProfileComicVine &&
			!strings.EqualFold(match.SeriesName, comicInfo.Series) {
			if err := emitIssue(catalog.ScanIssue{
				Path:    cand.relPath,
				Code:    string(catalog.ScanIssueCodeMetadataDirConflict),
				Message: fmt.Sprintf("ComicInfo series %q differs from folder series %q", comicInfo.Series, match.SeriesName),
			}); err != nil {
				return err
			}
			issues++
		}

		issueIdentity := fmt.Sprintf("%s|%s|%s", match.SeriesKey, match.Volume, match.Number)
		if match.Number != "" && !match.IsSpecial {
			if other, exists := seenIssueNumbers[issueIdentity]; exists {
				if err := emitIssue(catalog.ScanIssue{
					Path:    cand.relPath,
					Code:    string(catalog.ScanIssueCodeDuplicateIssueNumber),
					Message: fmt.Sprintf("duplicate issue number %s in series (already seen in %s)", match.Number, other),
				}); err != nil {
					return err
				}
				issues++
			} else {
				seenIssueNumbers[issueIdentity] = cand.relPath
			}
		}

		publication := buildPublication(cand, match, comicInfo, comicInfoJSON, pageCount)
		if err := emitPublication(publication); err != nil {
			return err
		}
		if reused {
			logger().Debug("reused unchanged comic archive index", "path", cand.relPath)
		}
	}

	logger().Info("comic library scan finished",
		"library_id", library.ID,
		"files", len(parsed),
		"issues", issues,
		"duration", time.Since(startedAt),
	)
	return nil
}

func buildPublication(
	cand candidateFile,
	match FileMatch,
	info *ComicInfo,
	comicInfoJSON string,
	pageCount int,
) catalog.Publication {
	title := match.Title
	if info != nil && info.Title != "" {
		title = info.Title
	}
	if title == "" {
		title = defaultIssueTitle(match, cand.relPath)
	}
	seriesSummary := ""
	if info != nil {
		seriesSummary = info.Summary
	}

	var seriesID *uuid.UUID
	var series *catalog.ComicSeries
	if match.FolderPath != "" {
		series = &catalog.ComicSeries{
			LibraryID:     uuid.Nil, // заполняется import-сервисом
			SourceKey:     match.SeriesKey,
			Name:          match.SeriesName,
			LocalizedName: match.LocalizedName,
			SortName:      strings.ToLower(match.SeriesSort),
			Publisher:     match.Publisher,
			Imprint:       match.Imprint,
			FolderPath:    match.FolderPath,
			StartingYear:  match.Year,
			Summary:       seriesSummary,
			AgeRating:     ageRatingOf(info),
			Language:      languageOf(info),
		}
		_ = seriesID
	}

	var authors []catalog.Contributor
	if info != nil {
		for _, name := range SplitCredits(info.Writer) {
			authors = append(authors, catalog.Contributor{
				Name:     name,
				SortName: strings.ToLower(name),
				Role:     "author",
			})
		}
	}

	var genres []string
	if info != nil {
		genres = append(genres, SplitTags(info.Genre)...)
		for _, tag := range SplitTags(info.Tags) {
			if !containsFold(genres, tag) {
				genres = append(genres, tag)
			}
		}
	}

	format := infoFormat(info)
	metadata := &catalog.ComicMetadata{
		Publisher:        match.Publisher,
		Imprint:          match.Imprint,
		Volume:           match.Volume,
		VolumeSort:       match.VolumeSort,
		Number:           match.Number,
		NumberSort:       match.NumberSort,
		Chapter:          match.Chapter,
		ChapterSort:      match.ChapterSort,
		IssueKind:        match.IssueKind,
		IsSpecial:        match.IsSpecial,
		Format:           format,
		AgeRating:        ageRatingOf(info),
		PageCount:        pageCount,
		ReadingDirection: match.ReadingDir,
		SortKey:          BuildSortKey(match),
		ParserVersion:    catalog.ComicParserVersion,
		ComicInfoJSON:    comicInfoJSON,
	}
	if info != nil {
		metadata.StoryArc = info.StoryArc
		metadata.StoryArcNumber = info.StoryArcNumber
	}

	return catalog.Publication{
		SourceItemKey:     cand.relPath,
		Title:             title,
		SortTitle:         strings.ToLower(title),
		Annotation:        seriesSummary,
		AnnotationChecked: true,
		Authors:           authors,
		Language:          languageOf(info),
		Genres:            genres,
		Keywords:          SplitTags(tagsOf(info)),
		Year:              match.Year,
		ISBN:              gtinOf(info),
		SeriesName:        match.SeriesName,
		SeriesNumber:      match.Number,
		ComicSeries:       series,
		Comic:             metadata,
		File: &catalog.MediaFile{
			SourceItemKey: cand.relPath,
			RelativePath:  cand.relPath,
			Format:        cand.format,
			Size:          cand.size,
			Mtime:         cand.mtime,
			Availability:  "available",
		},
	}
}

func defaultIssueTitle(match FileMatch, relPath string) string {
	if match.SeriesName == "" {
		base := strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
		return strings.TrimSpace(strings.ReplaceAll(base, "_", " "))
	}
	if match.Number == "" {
		return match.SeriesName
	}
	if match.Title != "" {
		return fmt.Sprintf("%s #%s — %s", match.SeriesName, match.Number, match.Title)
	}
	return fmt.Sprintf("%s #%s", match.SeriesName, match.Number)
}

func infoFormat(info *ComicInfo) string {
	if info == nil {
		return ""
	}
	return info.Format
}

func ageRatingOf(info *ComicInfo) string {
	if info == nil {
		return ""
	}
	return info.AgeRating
}

func languageOf(info *ComicInfo) string {
	if info == nil {
		return ""
	}
	return info.LanguageISO
}

func tagsOf(info *ComicInfo) string {
	if info == nil {
		return ""
	}
	return info.Tags
}

func gtinOf(info *ComicInfo) string {
	if info == nil {
		return ""
	}
	return info.GTIN
}

func containsFold(values []string, target string) bool {
	for _, v := range values {
		if strings.EqualFold(v, target) {
			return true
		}
	}
	return false
}

var _ = errors.Is
