package importing

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"bookcatalog/internal/catalog"
)

func TestOSFolderScannerFindsBookFilesOnly(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Book_One.FB2"), "one")
	writeTestFile(t, filepath.Join(root, "nested", "book_two.epub"), "two")
	writeTestFile(t, filepath.Join(root, "Plain_Text.Book.txt"), "three")
	writeTestFile(t, filepath.Join(root, "Markdown Book.md"), "four")
	writeTestFile(t, filepath.Join(root, "ignore.doc"), "ignore")

	publications := make([]catalog.Publication, 0)
	err := OSFolderScanner{}.Scan(
		context.Background(),
		root,
		catalog.DefaultImportOptions(),
		func(publication catalog.Publication) error {
			publications = append(publications, publication)
			return nil
		},
		func(catalog.ScanIssue) error { return nil },
	)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(publications) != 4 {
		t.Fatalf("publications = %d, want 4: %+v", len(publications), publications)
	}

	byKey := make(map[string]catalog.Publication, len(publications))
	for _, publication := range publications {
		byKey[publication.SourceItemKey] = publication
		if publication.File == nil {
			t.Fatalf("publication %q has no file", publication.SourceItemKey)
		}
	}

	one := byKey["Book_One.FB2"]
	if one.Title != "Book One" || one.SortTitle != "book one" {
		t.Errorf("Book_One metadata = %q/%q", one.Title, one.SortTitle)
	}
	if one.File.Format != "fb2" || one.File.RelativePath != "Book_One.FB2" {
		t.Errorf("Book_One file = %+v", one.File)
	}

	two := byKey["nested/book_two.epub"]
	if two.Title != "book two" || two.File.Format != "epub" {
		t.Errorf("nested book = %+v", two)
	}

	// TXT/Markdown индексируются без парсера: заголовок — из имени файла.
	three := byKey["Plain_Text.Book.txt"]
	if three.Title != "Plain Text.Book" || three.File.Format != "txt" {
		t.Errorf("txt book = %+v", three)
	}
	four := byKey["Markdown Book.md"]
	if four.Title != "Markdown Book" || four.File.Format != "md" {
		t.Errorf("md book = %+v", four)
	}
	if _, ignored := byKey["ignore.doc"]; ignored {
		t.Error("non-book file was scanned")
	}
}

func TestOSFolderScannerReportsMetadataParseIssue(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "broken.fb2"), "not xml")
	writeTestFile(t, filepath.Join(root, "Valid Book.epub"), "not an epub")

	publications := make([]catalog.Publication, 0)
	issues := make([]catalog.ScanIssue, 0)
	err := OSFolderScanner{}.Scan(
		context.Background(),
		root,
		catalog.DefaultImportOptions(),
		func(publication catalog.Publication) error {
			publications = append(publications, publication)
			return nil
		},
		func(issue catalog.ScanIssue) error {
			issues = append(issues, issue)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(publications) != 2 {
		t.Fatalf("publications = %d, want 2", len(publications))
	}
	if len(issues) != 2 {
		t.Fatalf("issues = %d, want 2: %+v", len(issues), issues)
	}
	issuesByPath := make(map[string]catalog.ScanIssue, len(issues))
	for _, issue := range issues {
		issuesByPath[issue.Path] = issue
	}
	brokenIssue, ok := issuesByPath["broken.fb2"]
	if !ok || brokenIssue.Code != string(catalog.ScanIssueCodeMetadataParse) {
		t.Errorf("broken FB2 issue = %+v", brokenIssue)
	}
	epubIssue, ok := issuesByPath["Valid Book.epub"]
	if !ok || epubIssue.Message == "" {
		t.Errorf("EPUB issue = %+v", epubIssue)
	}
}

func TestOSFolderScannerRequiresRoot(t *testing.T) {
	t.Parallel()

	err := OSFolderScanner{}.Scan(
		context.Background(),
		" ",
		catalog.DefaultImportOptions(),
		func(catalog.Publication) error { return nil },
		func(catalog.ScanIssue) error { return nil },
	)
	if err == nil {
		t.Fatal("Scan() error = nil, want a validation error")
	}
}

func writeTestFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create test directory: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write test file: %v", err)
	}
}
