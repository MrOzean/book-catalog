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
