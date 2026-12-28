package comics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/big"
	"os"
	"path"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
)

// Границы автоматического числа параллельных читателей архивов.
const (
	DefaultMinScanWorkers = 2
	DefaultMaxScanWorkers = 8
)

// archiveReadErrorHint подсказывает типовое лечение для повреждённых или
// экзотических архивов, чтобы сообщение об ошибке импорта сразу объясняло,
// что делать с файлом, а не только констатировало факт.
func archiveReadErrorHint(err error) string {
	switch msg := err.Error(); {
	case strings.Contains(msg, "not a valid zip file"):
		return "archive appears corrupted, try repacking the file"
	case strings.Contains(msg, "unsupported compression method"):
		return "archive uses an unsupported compression method, try repacking the file"
	case strings.Contains(msg, "unsupported archive format"):
		return "file is not a supported archive"
	default:
		return ""
	}
}

// DefaultScanWorkers подбирает число параллельных читателей архивов по
// числу ядер CPU (2..8). Сетевые/SMB-библиотеки упираются в latency
// открытия и чтения заголовков, поэтому параллелизм даже на 2–4 ядрах
// кратно ускоряет индексацию.
func DefaultScanWorkers() int {
	workers := runtime.NumCPU()
	if workers < DefaultMinScanWorkers {
		workers = DefaultMinScanWorkers
	}
	if workers > DefaultMaxScanWorkers {
		workers = DefaultMaxScanWorkers
	}
	return workers
}

// PreviousComicState — состояние ранее проиндексированного архива:
// позволяет не открывать неизменённый файл повторно.
type PreviousComicState struct {
	Size          int64
	Mtime         time.Time
	PageCount     int
	ComicInfo     *ComicInfo
	ComicInfoJSON string
	ParserVersion int
	// ScanIssues — сохранённые диагностики проблем архива (no_pages,
	// comicinfo_parse_error) из активного поколения. Повторно эмитируются при
	// переиспользовании неизменённого архива без повторного открытия файла.
	ScanIssues []PreviousScanIssue
}

// PreviousScanIssue — сохранённая запись о проблеме сканирования архива.
type PreviousScanIssue struct {
	Code    string
	Message string
}

// StateProvider возвращает состояния архивов предыдущего поколения.
type StateProvider interface {
	PreviousComicStates(ctx context.Context, libraryID uuid.UUID) (map[string]PreviousComicState, error)
}

// Scanner — сканер комикс-библиотеки (folder-источник).
type Scanner struct {
	Limits Limits
	States StateProvider
	// Workers — число параллельных читателей архивов; <= 0 выбирает
	// DefaultScanWorkers(). Эмиссия публикаций и диагностики всегда идёт
	// последовательно в порядке NaturalLess от координатора.
	Workers int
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
	foldersBySeriesKey := make(map[string]map[string]struct{}, len(candidates))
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
		folderPath := match.FolderPath
		if folderPath == "" {
			folderPath = path.Dir(cand.relPath)
		}
		folderSet := foldersBySeriesKey[match.SeriesKey]
		if folderSet == nil {
			folderSet = make(map[string]struct{}, 1)
			foldersBySeriesKey[match.SeriesKey] = folderSet
		}
		folderSet[folderPath] = struct{}{}
		parsed = append(parsed, cand)
	}

	// Одна диагностика на коллизию названия серии, а не на каждый файл в
	// папках (иначе большая коллекция с кроссоверами в двух разделах давала
	// тысячи одинаковых предупреждений на каждом сканировании).
	collidingNames := make([]string, 0, len(keysBySeriesName))
	for seriesName, keys := range keysBySeriesName {
		if len(keys) > 1 {
			collidingNames = append(collidingNames, seriesName)
		}
	}
	sort.Strings(collidingNames)
	for _, seriesName := range collidingNames {
		keys := keysBySeriesName[seriesName]
		folderSet := make(map[string]struct{})
		for k := range keys {
			for folder := range foldersBySeriesKey[k] {
				folderSet[folder] = struct{}{}
			}
		}
		folders := make([]string, 0, len(folderSet))
		for folder := range folderSet {
			folders = append(folders, folder)
		}
		sort.Strings(folders)
		pathValue := ""
		if len(folders) > 0 {
			pathValue = folders[0]
		}
		if err := emitIssue(catalog.ScanIssue{
			Path: pathValue,
			Code: string(catalog.ScanIssueCodeParallelSeriesDir),
			Message: fmt.Sprintf("series %q appears in parallel directories %v; kept separate",
				seriesName, folders),
		}); err != nil {
			return err
		}
		issues++
	}

	// Смешанная папка (несколько разных серий в одном каталоге при профиле
	// comic): одна диагностика на каталог, а не на каждый архив.
	if library.ParserProfile == catalog.ParserProfileComic {
		dirSeriesNames := make(map[string]map[string]string)
		dirFolderSeries := make(map[string]string)
		for _, cand := range parsed {
			dir := path.Dir(cand.relPath)
			if dir == "." {
				continue
			}
			match := cand.match
			if match.Unparsed || match.IsSpecial || match.Number == "" || match.FileSeries == "" {
				continue
			}
			names := dirSeriesNames[dir]
			if names == nil {
				names = make(map[string]string)
				dirSeriesNames[dir] = names
				dirFolderSeries[dir] = match.SeriesName
			}
			lower := strings.ToLower(match.FileSeries)
			if _, exists := names[lower]; !exists {
				names[lower] = match.FileSeries
			}
		}
		mixedDirs := make([]string, 0)
		for dir, names := range dirSeriesNames {
			if len(names) >= 2 {
				mixedDirs = append(mixedDirs, dir)
			}
		}
		sort.Strings(mixedDirs)
		for _, dir := range mixedDirs {
			names := dirSeriesNames[dir]
			lowerNames := make([]string, 0, len(names))
			for lower := range names {
				lowerNames = append(lowerNames, lower)
			}
			sort.Strings(lowerNames)
			displayNames := make([]string, 0, len(lowerNames))
			for _, lower := range lowerNames {
				displayNames = append(displayNames, names[lower])
			}
			shown := displayNames
			extra := ""
			if len(shown) > 8 {
				extra = fmt.Sprintf(" (+%d more)", len(shown)-8)
				shown = shown[:8]
			}
			if err := emitIssue(catalog.ScanIssue{
				Path: dir,
				Code: string(catalog.ScanIssueCodeMultipleSeriesInDir),
				Message: fmt.Sprintf("directory contains multiple series (%d): %s%s; imported under folder series %q",
					len(displayNames), strings.Join(shown, ", "), extra, dirFolderSeries[dir]),
			}); err != nil {
				return err
			}
			issues++
		}
	}

	// Фаза 3: параллельная индексация новых/изменённых архивов пулом воркеров.
	// Сортировка по пути и упорядоченная эмиссия через reorder-буфер делают
	// порядок коммитов, детекцию дубликатов и диагностики детерминированными.
	sort.SliceStable(parsed, func(i, j int) bool {
		return NaturalLess(parsed[i].relPath, parsed[j].relPath)
	})

	workers := s.Workers
	if workers <= 0 {
		workers = DefaultScanWorkers()
	}
	if workers > len(parsed) {
		workers = len(parsed)
	}
	if workers > 0 {
		phaseIssues, err := s.indexAndEmit(ctx, library, parsed, previous, limits, workers, seenIssueNumbers, emitPublication, emitIssue)
		issues += phaseIssues
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	logger().Info("comic library scan finished",
		"library_id", library.ID,
		"files", len(parsed),
		"workers", workers,
		"issues", issues,
		"duration", time.Since(startedAt),
	)
	return nil
}

// archiveIndexResult — результат чтения одного архива воркером. Колбэки
// emit* из воркеров не вызываются: сессия импорта и счётчики диагностики
// живут в координаторе.
type archiveIndexResult struct {
	index           int
	cand            candidateFile
	comicInfo       *ComicInfo
	comicInfoJSON   string
	pageCount       int
	reused          bool
	readErr         error
	noPages         bool
	nonImageEntries []string
	warnings        []string
	storedIssues    []PreviousScanIssue
}

// indexAndEmit запускает пул воркеров с ограниченным окном незавершённых
// задач и передаёт результаты в координатор строго в порядке NaturalLess.
// Возвращает число зафиксированных проблем сканирования.
func (s Scanner) indexAndEmit(
	ctx context.Context,
	library catalog.Library,
	parsed []candidateFile,
	previous map[string]PreviousComicState,
	limits Limits,
	workers int,
	seenIssueNumbers map[string]string,
	emitPublication func(catalog.Publication) error,
	emitIssue func(catalog.ScanIssue) error,
) (int, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	window := workers * 4
	if window < 8 {
		window = 8
	}
	jobs := make(chan int, window)
	results := make(chan archiveIndexResult, window)

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				res := indexCandidate(ctx, library, index, parsed[index], previous, limits)
				select {
				case results <- res:
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for index := range parsed {
			select {
			case jobs <- index:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()

	issues := 0
	pending := make(map[int]archiveIndexResult, window)
	next := 0
	var fatalErr error

	for res := range results {
		if fatalErr != nil {
			continue
		}
		pending[res.index] = res
		for {
			ready, ok := pending[next]
			if !ok {
				break
			}
			delete(pending, next)
			count, err := emitIndexedArchive(ready, library.ParserProfile, seenIssueNumbers, emitPublication, emitIssue)
			issues += count
			next++
			if err != nil {
				fatalErr = err
				cancel()
				break
			}
		}
	}
	if fatalErr != nil {
		// Отменяем воркеров и ждём завершения уже открытых архивов, чтобы
		// не оставлять горутины и хэндлы файлов после ошибки записи в БД.
		cancel()
		return issues, fatalErr
	}
	if err := ctx.Err(); err != nil {
		return issues, err
	}
	return issues, nil
}

func indexCandidate(
	ctx context.Context,
	library catalog.Library,
	index int,
	cand candidateFile,
	previous map[string]PreviousComicState,
	limits Limits,
) archiveIndexResult {
	res := archiveIndexResult{index: index, cand: cand, comicInfoJSON: "{}"}
	if err := ctx.Err(); err != nil {
		res.readErr = err
		return res
	}
	if prev, ok := previous[cand.relPath]; ok &&
		prev.ParserVersion == catalog.ComicParserVersion &&
		prev.Size == cand.size &&
		prev.Mtime.Equal(cand.mtime) {
		res.reused = true
		res.comicInfo = prev.ComicInfo
		res.comicInfoJSON = prev.ComicInfoJSON
		res.pageCount = prev.PageCount
		res.storedIssues = prev.ScanIssues
		hasNoPagesIssue := false
		for _, si := range prev.ScanIssues {
			if si.Code == string(catalog.ScanIssueCodeNoPages) {
				hasNoPagesIssue = true
				break
			}
		}
		// Если no_pages уже есть в сохранённых диагностиках, повторно не эмитим.
		res.noPages = prev.PageCount == 0 && !hasNoPagesIssue
		return res
	}

	archivePath := path.Join(library.RootPath, cand.relPath)
	archive, err := archives.Open(archivePath)
	if err != nil {
		res.readErr = err
		return res
	}
	pageIndex, err := IndexArchive(archive, limits)
	_ = archive.Close()
	if err != nil {
		res.readErr = err
		return res
	}
	res.pageCount = len(pageIndex.Pages)
	res.comicInfo = pageIndex.ComicInfo
	res.noPages = len(pageIndex.Pages) == 0
	res.nonImageEntries = pageIndex.NonImageEntries
	res.warnings = pageIndex.Warnings
	if res.comicInfo != nil {
		data, err := json.Marshal(res.comicInfo)
		if err != nil {
			res.readErr = fmt.Errorf("encode ComicInfo: %w", err)
			return res
		}
		res.comicInfoJSON = string(data)
	}
	return res
}

// emitIndexedArchive выполняет разбор метаданных, диагностику и эмиссию
// одного проиндексированного архива из горутины координатора.
func emitIndexedArchive(
	res archiveIndexResult,
	profile catalog.ParserProfile,
	seenIssueNumbers map[string]string,
	emitPublication func(catalog.Publication) error,
	emitIssue func(catalog.ScanIssue) error,
) (int, error) {
	cand := res.cand
	if res.readErr != nil {
		if errors.Is(res.readErr, context.Canceled) {
			return 0, res.readErr
		}
		message := res.readErr.Error()
		if hint := archiveReadErrorHint(res.readErr); hint != "" {
			message += "; " + hint
		}
		err := emitIssue(catalog.ScanIssue{
			Path:    cand.relPath,
			Code:    string(catalog.ScanIssueCodeArchiveReadError),
			Message: message,
		})
		return 1, err
	}

	issues := 0
	if res.reused {
		for _, si := range res.storedIssues {
			if err := emitIssue(catalog.ScanIssue{
				Path:    cand.relPath,
				Code:    si.Code,
				Message: si.Message,
			}); err != nil {
				return issues, err
			}
			issues++
		}
	}
	if res.noPages {
		message := "archive contains no supported page images"
		if len(res.nonImageEntries) > 0 {
			names := make([]string, 0, len(res.nonImageEntries))
			for _, name := range res.nonImageEntries {
				names = append(names, fmt.Sprintf("%q", name))
			}
			message = fmt.Sprintf("%s (found non-image entries: %s)", message, strings.Join(names, ", "))
		}
		if err := emitIssue(catalog.ScanIssue{
			Path:    cand.relPath,
			Code:    string(catalog.ScanIssueCodeNoPages),
			Message: message,
		}); err != nil {
			return issues, err
		}
		issues++
	}
	for _, warning := range res.warnings {
		if err := emitIssue(catalog.ScanIssue{
			Path:    cand.relPath,
			Code:    string(catalog.ScanIssueCodeComicInfoParseError),
			Message: warning,
		}); err != nil {
			return issues, err
		}
		issues++
	}

	match := ParseFile(profile, cand.relPath, res.comicInfo)
	if match.Unparsed {
		if match.Number == "" {
			if err := emitIssue(catalog.ScanIssue{
				Path:    cand.relPath,
				Code:    string(catalog.ScanIssueCodeMissingIssueNumber),
				Message: fmt.Sprintf("missing issue/chapter number in filename (series %q)", match.SeriesName),
			}); err != nil {
				return issues, err
			}
		} else {
			message := "could not determine series match for filename"
			if match.FileSeries != "" {
				message = fmt.Sprintf("filename series %q differs from folder series %q", match.FileSeries, match.SeriesName)
			}
			if err := emitIssue(catalog.ScanIssue{
				Path:    cand.relPath,
				Code:    string(catalog.ScanIssueCodeUnparsedFilename),
				Message: message,
			}); err != nil {
				return issues, err
			}
		}
		issues++
	}
	if res.comicInfo != nil && res.comicInfo.Series != "" &&
		profile != catalog.ParserProfileComicVine &&
		!strings.EqualFold(match.SeriesName, res.comicInfo.Series) {
		if err := emitIssue(catalog.ScanIssue{
			Path:    cand.relPath,
			Code:    string(catalog.ScanIssueCodeMetadataDirConflict),
			Message: fmt.Sprintf("ComicInfo series %q differs from folder series %q", res.comicInfo.Series, match.SeriesName),
		}); err != nil {
			return issues, err
		}
		issues++
	}
	if info := res.comicInfo; info != nil {
		// Приоритет ComicInfo над именем файла общий для всех профилей, поэтому
		// расхождение значений фиксируем независимо от профиля.
		if info.Number != "" && match.FileNumber != "" && !comicMetadataValuesEqual(info.Number, match.FileNumber) {
			if err := emitIssue(catalog.ScanIssue{
				Path:    cand.relPath,
				Code:    string(catalog.ScanIssueCodeMetadataValueConflict),
				Message: fmt.Sprintf("ComicInfo number %q differs from filename number %q (ComicInfo value used)", info.Number, match.FileNumber),
			}); err != nil {
				return issues, err
			}
			issues++
		}
		if info.Volume != "" && match.FileVolume != "" && !comicMetadataValuesEqual(info.Volume, match.FileVolume) {
			if err := emitIssue(catalog.ScanIssue{
				Path:    cand.relPath,
				Code:    string(catalog.ScanIssueCodeMetadataValueConflict),
				Message: fmt.Sprintf("ComicInfo volume %q differs from filename volume %q (ComicInfo value used)", info.Volume, match.FileVolume),
			}); err != nil {
				return issues, err
			}
			issues++
		}
	}

	// Маркер ревизии ((v1), "001 v2") отличает обновлённую версию выпуска
	// от настоящего дубликата: обе копии импортируются и идут подряд в
	// порядке чтения, а предупреждение остаётся для одинаковых ревизий.
	// Подсерии/спин-оффы в одной папке ('68 - Scars #1 vs '68 #1,
	// American Jesus - Revelation #1 vs Chosen #1) и скобочные варианты
	// одного номера ("Moon Knight 008 (Devil's Reign)" vs "Moon Knight 008")
	// тоже не дублируют друг друга.
	subSeries := ""
	if match.FileSeries != "" && !strings.EqualFold(match.FileSeries, match.SeriesName) {
		subSeries = strings.ToLower(match.FileSeries)
	}
	variant := normalizeVariantQualifier(match.Subtitle)
	issueIdentity := fmt.Sprintf("%s|%s|%s|%s|%s|%d", match.SeriesKey, match.Volume, match.Number, subSeries, variant, match.Version)
	if match.Number != "" && !match.IsSpecial {
		if other, exists := seenIssueNumbers[issueIdentity]; exists {
			if err := emitIssue(catalog.ScanIssue{
				Path:    cand.relPath,
				Code:    string(catalog.ScanIssueCodeDuplicateIssueNumber),
				Message: fmt.Sprintf("duplicate issue number %s in series (already seen in %s)", match.Number, other),
			}); err != nil {
				return issues, err
			}
			issues++
		} else {
			seenIssueNumbers[issueIdentity] = cand.relPath
		}
	}

	publication := buildPublication(cand, match, res.comicInfo, res.comicInfoJSON, res.pageCount)
	if err := emitPublication(publication); err != nil {
		return issues, err
	}
	if res.reused {
		logger().Debug("reused unchanged comic archive index", "path", cand.relPath)
	}
	return issues, nil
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
			Medium:        match.Medium,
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
		Version:          match.Version,
		IssueKind:        match.IssueKind,
		IsSpecial:        match.IsSpecial,
		Format:           format,
		AgeRating:        ageRatingOf(info),
		PageCount:        pageCount,
		ReadingDirection: match.ReadingDir,
		Medium:           match.Medium,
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

// comicMetadataValuesEqual сравнивает значения тома/номера из ComicInfo и
// имени файла: числовые ("005" и "5") равны по значению, остальные — без учёта
// регистра после тримма.
func comicMetadataValuesEqual(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	ra, okA := new(big.Rat).SetString(a)
	rb, okB := new(big.Rat).SetString(b)
	if okA && okB {
		return ra.Cmp(rb) == 0
	}
	return strings.EqualFold(a, b)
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
