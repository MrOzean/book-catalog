package comics

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

type fakeStateProvider struct {
	states map[string]PreviousComicState
}

func (f fakeStateProvider) PreviousComicStates(_ context.Context, _ uuid.UUID) (map[string]PreviousComicState, error) {
	return f.states, nil
}

func TestScannerGroupsSeriesAndReusesUnchanged(t *testing.T) {
	root := t.TempDir()
	writeComicZIP(t, filepath.Join(root, "Marvel/Punisher/v1/Punisher 001.cbz"), `<ComicInfo><Series>Punisher</Series><Number>1</Number><Writer>Frank Castle</Writer></ComicInfo>`)
	writeComicZIP(t, filepath.Join(root, "Marvel/Punisher/v1/Punisher 002.cbz"), "")
	writeComicZIP(t, filepath.Join(root, "DC/Punisher/Punisher 001.cbz"), "")
	writeComicZIP(t, filepath.Join(root, "RootComic.cbz"), "")

	var pubs []catalog.Publication
	var issues []catalog.ScanIssue
	emitPub := func(p catalog.Publication) error { pubs = append(pubs, p); return nil }
	emitIssue := func(i catalog.ScanIssue) error { issues = append(issues, i); return nil }

	lib := catalog.Library{
		ID:            uuid.Must(uuid.NewV7()),
		Kind:          catalog.LibraryKindComics,
		SourceType:    catalog.SourceTypeFolder,
		RootPath:      root,
		ParserProfile: catalog.ParserProfileComic,
		Enabled:       true,
	}
	opts := catalog.DefaultImportOptions()
	opts.Formats = []string{"cbz", "cbr", "cb7", "zip", "rar", "7z"}

	if err := (Scanner{}).Scan(context.Background(), lib, opts, emitPub, emitIssue); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(pubs) != 3 {
		t.Fatalf("len(pubs) = %d, want 3 (root file skipped)", len(pubs))
	}
	seriesKeys := map[string]int{}
	var hasRootIssue, hasParallelIssue, hasUnparsedIssue bool
	for _, issue := range issues {
		switch issue.Code {
		case string(catalog.ScanIssueCodeRootLevelFile):
			hasRootIssue = true
		case string(catalog.ScanIssueCodeParallelSeriesDir):
			hasParallelIssue = true
		case string(catalog.ScanIssueCodeUnparsedFilename):
			hasUnparsedIssue = true
		}
	}
	for _, p := range pubs {
		if p.ComicSeries == nil {
			t.Fatalf("publication %q missing series", p.SourceItemKey)
		}
		seriesKeys[p.ComicSeries.SourceKey]++
		if p.Comic.PageCount != 1 {
			t.Fatalf("PageCount = %d, want 1", p.Comic.PageCount)
		}
	}
	if len(seriesKeys) != 2 {
		t.Fatalf("distinct series = %d, want 2 (parallel dirs not merged)", len(seriesKeys))
	}
	if !hasRootIssue || !hasParallelIssue {
		t.Fatalf("expected root and parallel issues, got %+v", issues)
	}
	_ = hasUnparsedIssue

	// Повторный скан с испорченным архивом: неизменённый (size+mtime)
	// файл не должен открываться заново.
	unchangedPath := filepath.Join(root, "Marvel/Punisher/v1/Punisher 001.cbz")
	info, err := os.Stat(unchangedPath)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]PreviousComicState{
		"Marvel/Punisher/v1/Punisher 001.cbz": {
			Size:          info.Size(),
			Mtime:         info.ModTime().UTC(),
			PageCount:     42,
			ComicInfo:     &ComicInfo{Series: "Punisher", Number: "1"},
			ComicInfoJSON: `{"series":"Punisher","number":"1"}`,
			ParserVersion: catalog.ComicParserVersion,
		},
	}
	pubs = nil
	issues = nil
	if err := (Scanner{States: fakeStateProvider{states: states}}).Scan(context.Background(), lib, opts, emitPub, emitIssue); err != nil {
		t.Fatalf("second Scan() error = %v", err)
	}
	found := false
	for _, p := range pubs {
		if p.SourceItemKey == "Marvel/Punisher/v1/Punisher 001.cbz" {
			found = true
			if p.Comic.PageCount != 42 {
				t.Fatalf("reused PageCount = %d, want 42", p.Comic.PageCount)
			}
		}
	}
	if !found {
		t.Fatal("unchanged publication missing")
	}
}

func TestScannerParallelPreservesOrderAndRevisionVersions(t *testing.T) {
	root := t.TempDir()
	writeComicZIP(t, filepath.Join(root, "Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch2 (247) [Japit].zip"), "")
	writeComicZIP(t, filepath.Join(root, "Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch2 (247) (v1) [Japit].zip"), "")
	writeComicZIP(t, filepath.Join(root, "Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch10 (250) [Japit].zip"), "")
	writeComicZIP(t, filepath.Join(root, "Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch1 (246) [Japit].zip"), "")
	// Настоящий дубликат без маркера ревизии — должен остаться диагностикой.
	writeComicZIP(t, filepath.Join(root, "Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch10 (250) [Other].zip"), "")

	var pubs []catalog.Publication
	var issues []catalog.ScanIssue
	lib := catalog.Library{
		ID:            uuid.Must(uuid.NewV7()),
		Kind:          catalog.LibraryKindComics,
		SourceType:    catalog.SourceTypeFolder,
		RootPath:      root,
		ParserProfile: catalog.ParserProfileManga,
		Enabled:       true,
	}
	opts := catalog.DefaultImportOptions()
	opts.Formats = []string{"cbz", "zip"}

	err := (Scanner{Workers: 4}).Scan(context.Background(), lib, opts,
		func(p catalog.Publication) error { pubs = append(pubs, p); return nil },
		func(i catalog.ScanIssue) error { issues = append(issues, i); return nil },
	)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	var paths []string
	for _, p := range pubs {
		paths = append(paths, p.SourceItemKey)
	}
	wantOrder := []string{
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch1 (246) [Japit].zip",
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch2 (247) (v1) [Japit].zip",
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch2 (247) [Japit].zip",
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch10 (250) [Japit].zip",
		"Onepunchman/Onepunchman_VolXX/Onepunchman_VolXX_Ch10 (250) [Other].zip",
	}
	if len(paths) != len(wantOrder) {
		t.Fatalf("paths = %v, want %v", paths, wantOrder)
	}
	for i := range wantOrder {
		if paths[i] != wantOrder[i] {
			t.Fatalf("paths[%d] = %q, want %q (all: %v)", i, paths[i], wantOrder[i], paths)
		}
	}
	if pubs[1].Comic.Version != 1 || pubs[2].Comic.Version != 0 {
		t.Fatalf("versions = %d, %d, want 1 and 0", pubs[1].Comic.Version, pubs[2].Comic.Version)
	}
	duplicates := 0
	for _, issue := range issues {
		if issue.Code == string(catalog.ScanIssueCodeDuplicateIssueNumber) {
			duplicates++
		}
	}
	if duplicates != 1 {
		t.Fatalf("duplicate issues = %d, want 1 (true duplicate only): %+v", duplicates, issues)
	}
}

func TestScannerDuplicateIssueVariants(t *testing.T) {
	root := t.TempDir()
	// Разные скобочные уточнения одного номера — варианты, а не дубликаты.
	writeComicZIP(t, filepath.Join(root, "Moon Knight/(2021-2023) Moon Knight v9/Moon Knight 008.cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Moon Knight/(2021-2023) Moon Knight v9/Moon Knight 008 (Devil's Reign).cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Moon Knight/(2021-2023) Moon Knight v9/Moon Knight 008 (Devil's Reign) (v2).cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Moon Knight/(2021-2023) Moon Knight v9/Moon Knight 008 (Shadowland).cbz"), "")
	// Та же вариация, что и (Devil's Reign), но с лишним блоком — дубликат.
	writeComicZIP(t, filepath.Join(root, "Moon Knight/(2021-2023) Moon Knight v9/Moon Knight 008 (Devil's Reign) (2).cbz"), "")

	var issues []catalog.ScanIssue
	lib := catalog.Library{
		ID:            uuid.Must(uuid.NewV7()),
		Kind:          catalog.LibraryKindComics,
		SourceType:    catalog.SourceTypeFolder,
		RootPath:      root,
		ParserProfile: catalog.ParserProfileComic,
		Enabled:       true,
	}
	opts := catalog.DefaultImportOptions()
	opts.Formats = []string{"cbz", "zip"}

	err := (Scanner{Workers: 4}).Scan(context.Background(), lib, opts,
		func(catalog.Publication) error { return nil },
		func(i catalog.ScanIssue) error { issues = append(issues, i); return nil },
	)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	var duplicates []string
	for _, issue := range issues {
		if issue.Code == string(catalog.ScanIssueCodeDuplicateIssueNumber) {
			duplicates = append(duplicates, issue.Path)
		}
	}
	// Дубликат ровно один: "(Devil's Reign) (2)" против "(Devil's Reign)" той же
	// ревизии (в естественном порядке "(2)" идёт первым, поэтому диагностика
	// достаётся файлу без лишнего блока); (v2) и (Shadowland) — самостоятельные
	// варианты.
	if len(duplicates) != 1 || !strings.Contains(duplicates[0], "(Devil's Reign)") {
		t.Fatalf("duplicate issues = %v, want exactly 1 for same-variant copy", duplicates)
	}
}

func TestScannerMultipleSeriesAndParallelPathDiagnostics(t *testing.T) {
	root := t.TempDir()
	// Смешанная папка: две разные серии с номерами → одна запись на папку.
	writeComicZIP(t, filepath.Join(root, "Mixed/Red Sonja 001.cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Mixed/Red Sonja 002.cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Mixed/Conan 001.cbz"), "")
	// Обычная папка: варианты, уточнения в скобках и спешлы не считаются смесью серий.
	writeComicZIP(t, filepath.Join(root, "Normal/Series 001.cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Normal/Series 001 (Variant B).cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Normal/Series 002 (Story Arc).cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Normal/Series Annual 1.cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Normal/Series Special.cbz"), "")
	// Параллельные одноимённые серии в разных папках.
	writeComicZIP(t, filepath.Join(root, "DC/Punisher/Punisher 001.cbz"), "")
	writeComicZIP(t, filepath.Join(root, "Marvel/Punisher/Punisher 001.cbz"), "")

	lib := catalog.Library{
		ID:            uuid.Must(uuid.NewV7()),
		Kind:          catalog.LibraryKindComics,
		SourceType:    catalog.SourceTypeFolder,
		RootPath:      root,
		ParserProfile: catalog.ParserProfileComic,
		Enabled:       true,
	}
	opts := catalog.DefaultImportOptions()
	opts.Formats = []string{"cbz"}

	var issues []catalog.ScanIssue
	err := (Scanner{Workers: 2}).Scan(context.Background(), lib, opts,
		func(catalog.Publication) error { return nil },
		func(i catalog.ScanIssue) error { issues = append(issues, i); return nil },
	)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}

	multiCount := 0
	parallelCount := 0
	for _, issue := range issues {
		switch issue.Code {
		case string(catalog.ScanIssueCodeMultipleSeriesInDir):
			multiCount++
			if issue.Path != "Mixed" {
				t.Errorf("multiple_series Path = %q, want Mixed", issue.Path)
			}
			if !strings.Contains(issue.Message, "Conan") || !strings.Contains(issue.Message, "Red Sonja") ||
				!strings.Contains(issue.Message, `"Mixed"`) {
				t.Errorf("multiple_series message = %q", issue.Message)
			}
		case string(catalog.ScanIssueCodeParallelSeriesDir):
			parallelCount++
			if issue.Path != "DC/Punisher" {
				t.Errorf("parallel_series Path = %q, want folder path DC/Punisher", issue.Path)
			}
			if !strings.Contains(issue.Message, "DC/Punisher") || !strings.Contains(issue.Message, "Marvel/Punisher") {
				t.Errorf("parallel_series message = %q", issue.Message)
			}
		}
	}
	if multiCount != 1 {
		t.Errorf("multiple_series count = %d, want 1: %+v", multiCount, issues)
	}
	if parallelCount != 1 {
		t.Errorf("parallel_series count = %d, want 1", parallelCount)
	}
}

func TestScannerMissingIssueNumberAndMetadataValueConflict(t *testing.T) {
	t.Run("manga missing vs unparsed", func(t *testing.T) {
		root := t.TempDir()
		writeComicZIP(t, filepath.Join(root, "MangaSeries/OtherSeries.cbz"), "")
		writeComicZIP(t, filepath.Join(root, "MangaSeries/OtherSeries Ch5.cbz"), "")

		lib := catalog.Library{
			ID:            uuid.Must(uuid.NewV7()),
			Kind:          catalog.LibraryKindComics,
			SourceType:    catalog.SourceTypeFolder,
			RootPath:      root,
			ParserProfile: catalog.ParserProfileManga,
			Enabled:       true,
		}
		opts := catalog.DefaultImportOptions()
		opts.Formats = []string{"cbz"}
		var issues []catalog.ScanIssue
		err := (Scanner{}).Scan(context.Background(), lib, opts,
			func(catalog.Publication) error { return nil },
			func(i catalog.ScanIssue) error { issues = append(issues, i); return nil },
		)
		if err != nil {
			t.Fatalf("Scan() error = %v", err)
		}
		byPath := make(map[string][]catalog.ScanIssue)
		for _, issue := range issues {
			byPath[issue.Path] = append(byPath[issue.Path], issue)
		}
		noNum := byPath["MangaSeries/OtherSeries.cbz"]
		if len(noNum) != 1 || noNum[0].Code != string(catalog.ScanIssueCodeMissingIssueNumber) ||
			!strings.Contains(noNum[0].Message, "MangaSeries") {
			t.Errorf("numberless mismatch issues = %+v, want single missing_issue_number", noNum)
		}
		withNum := byPath["MangaSeries/OtherSeries Ch5.cbz"]
		if len(withNum) != 1 || withNum[0].Code != string(catalog.ScanIssueCodeUnparsedFilename) ||
			!strings.Contains(withNum[0].Message, `"OtherSeries"`) || !strings.Contains(withNum[0].Message, `"MangaSeries"`) {
			t.Errorf("numbered mismatch issues = %+v, want single unparsed_filename", withNum)
		}
	})

	t.Run("metadata value conflicts", func(t *testing.T) {
		root := t.TempDir()
		writeComicZIP(t, filepath.Join(root, "ValA/ValA 005.cbz"), `<ComicInfo><Series>ValA</Series><Number>6</Number></ComicInfo>`)
		writeComicZIP(t, filepath.Join(root, "ValB/ValB 005.cbz"), `<ComicInfo><Series>ValB</Series><Number>5</Number></ComicInfo>`)
		writeComicZIP(t, filepath.Join(root, "ValC/ValC v1 003.cbz"), `<ComicInfo><Number>3</Number><Volume>2</Volume></ComicInfo>`)

		lib := catalog.Library{
			ID:            uuid.Must(uuid.NewV7()),
			Kind:          catalog.LibraryKindComics,
			SourceType:    catalog.SourceTypeFolder,
			RootPath:      root,
			ParserProfile: catalog.ParserProfileComicVine,
			Enabled:       true,
		}
		opts := catalog.DefaultImportOptions()
		opts.Formats = []string{"cbz"}
		var issues []catalog.ScanIssue
		var pubs []catalog.Publication
		err := (Scanner{}).Scan(context.Background(), lib, opts,
			func(p catalog.Publication) error { pubs = append(pubs, p); return nil },
			func(i catalog.ScanIssue) error { issues = append(issues, i); return nil },
		)
		if err != nil {
			t.Fatalf("Scan() error = %v", err)
		}
		byPath := make(map[string][]catalog.ScanIssue)
		for _, issue := range issues {
			if issue.Code == string(catalog.ScanIssueCodeMetadataValueConflict) {
				byPath[issue.Path] = append(byPath[issue.Path], issue)
			}
		}
		if got := byPath["ValA/ValA 005.cbz"]; len(got) != 1 || !strings.Contains(got[0].Message, `"6"`) || !strings.Contains(got[0].Message, `"005"`) {
			t.Errorf("ValA conflicts = %+v, want 1 number conflict", got)
		}
		// 005 и 5 равны как числа — конфликта быть не должно.
		if got := byPath["ValB/ValB 005.cbz"]; len(got) != 0 {
			t.Errorf("ValB conflicts = %+v, want none for 005 vs 5", got)
		}
		// comic_vine тоже сообщает о конфликте тома (ComicInfo приоритетнее файла).
		if got := byPath["ValC/ValC v1 003.cbz"]; len(got) != 1 || !strings.Contains(got[0].Message, "volume") {
			t.Errorf("ValC conflicts = %+v, want 1 volume conflict", got)
		}
		for _, p := range pubs {
			if p.SourceItemKey == "ValA/ValA 005.cbz" && p.Comic.Number != "6" {
				t.Errorf("ValA publication Number = %q, want ComicInfo value 6", p.Comic.Number)
			}
		}
	})
}

func TestScannerReuseReemitsStoredIssues(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "Series/Series 001.cbz")
	writeComicZIP(t, filePath, "")

	lib := catalog.Library{
		ID:            uuid.Must(uuid.NewV7()),
		Kind:          catalog.LibraryKindComics,
		SourceType:    catalog.SourceTypeFolder,
		RootPath:      root,
		ParserProfile: catalog.ParserProfileComic,
		Enabled:       true,
	}
	opts := catalog.DefaultImportOptions()
	opts.Formats = []string{"cbz"}

	info, err := os.Stat(filePath)
	if err != nil {
		t.Fatal(err)
	}
	base := PreviousComicState{
		Size:          info.Size(),
		Mtime:         info.ModTime().UTC(),
		PageCount:     5,
		ComicInfoJSON: "{}",
		ParserVersion: catalog.ComicParserVersion,
	}
	rel := "Series/Series 001.cbz"

	runScan := func(state PreviousComicState) ([]catalog.ScanIssue, int) {
		t.Helper()
		var issues []catalog.ScanIssue
		pageCount := -1
		err := (Scanner{States: fakeStateProvider{states: map[string]PreviousComicState{rel: state}}}).Scan(
			context.Background(), lib, opts,
			func(p catalog.Publication) error { pageCount = p.Comic.PageCount; return nil },
			func(i catalog.ScanIssue) error { issues = append(issues, i); return nil },
		)
		if err != nil {
			t.Fatalf("Scan() error = %v", err)
		}
		return issues, pageCount
	}

	// Хранимые no_pages и comicinfo_parse_error эмитятся повторно, no_pages не дублируется.
	stored := base
	stored.ScanIssues = []PreviousScanIssue{
		{Code: string(catalog.ScanIssueCodeNoPages), Message: "stored empty archive"},
		{Code: string(catalog.ScanIssueCodeComicInfoParseError), Message: "stored bad ComicInfo"},
	}
	issues, pageCount := runScan(stored)
	if pageCount != 5 {
		t.Errorf("reused PageCount = %d, want 5", pageCount)
	}
	if len(issues) != 2 {
		t.Fatalf("reused issues = %+v, want exactly 2 (no duplicate no_pages)", issues)
	}
	if issues[0].Code != string(catalog.ScanIssueCodeNoPages) || issues[0].Message != "stored empty archive" ||
		issues[1].Code != string(catalog.ScanIssueCodeComicInfoParseError) || issues[1].Message != "stored bad ComicInfo" {
		t.Fatalf("reused issue contents = %+v", issues)
	}

	// Fallback: PageCount == 0 без сохранённой записи no_pages → свежая диагностика no_pages.
	fallback := base
	fallback.PageCount = 0
	issues, _ = runScan(fallback)
	if len(issues) != 1 || issues[0].Code != string(catalog.ScanIssueCodeNoPages) {
		t.Fatalf("fallback issues = %+v, want single fresh no_pages", issues)
	}
}

func BenchmarkScannerArchiveIndexing(b *testing.B) {
	root := b.TempDir()
	for i := 0; i < 40; i++ {
		writeComicZIP(&testing.T{}, filepath.Join(root, "Series", fmt.Sprintf("Series %03d.cbz", i)), "")
	}
	lib := catalog.Library{
		ID:            uuid.Must(uuid.NewV7()),
		Kind:          catalog.LibraryKindComics,
		SourceType:    catalog.SourceTypeFolder,
		RootPath:      root,
		ParserProfile: catalog.ParserProfileComic,
		Enabled:       true,
	}
	opts := catalog.DefaultImportOptions()
	opts.Formats = []string{"cbz"}
	emitPub := func(catalog.Publication) error { return nil }
	emitIssue := func(catalog.ScanIssue) error { return nil }

	for _, workers := range []int{1, 4} {
		b.Run(fmt.Sprintf("workers=%d", workers), func(b *testing.B) {
			for b.Loop() {
				if err := (Scanner{Workers: workers}).Scan(context.Background(), lib, opts, emitPub, emitIssue); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func writeComicZIP(t *testing.T, path string, comicInfoXML string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	if comicInfoXML != "" {
		f, _ := w.Create("ComicInfo.xml")
		_, _ = f.Write([]byte(comicInfoXML))
	}
	f, _ := w.Create("1.jpg")
	_, _ = f.Write(encodeJPEG(t, 100, 150))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

var _ = time.Now
