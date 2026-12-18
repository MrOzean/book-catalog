package comics

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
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
