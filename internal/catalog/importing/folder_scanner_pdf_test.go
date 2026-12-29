package importing

import (
	"context"
	"path/filepath"
	"testing"

	"bookcatalog/internal/catalog"
)

const minimalTestPDF = "%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R /Lang (ru) >>\nendobj\n2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n3 0 obj\n<< /Type /Page >>\nendobj\n4 0 obj\n<< /Title (Test PDF Title) /Author (Test Author) >>\nendobj\ntrailer\n<< /Size 5 /Root 1 0 R /Info 4 0 R >>\n%%EOF\n"

func TestOSFolderScannerIndexesPDFByDefault(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "valid.pdf"), minimalTestPDF)
	writeTestFile(t, filepath.Join(root, "broken_file.pdf"), "это не pdf-файл")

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
		t.Fatalf("publications = %d, want 2: %+v", len(publications), publications)
	}
	if len(issues) != 1 || issues[0].Path != "broken_file.pdf" ||
		issues[0].Code != string(catalog.ScanIssueCodeMetadataParse) {
		t.Fatalf("issues = %+v, want one metadata_parse for broken_file.pdf", issues)
	}

	byKey := make(map[string]catalog.Publication, len(publications))
	for _, publication := range publications {
		byKey[publication.SourceItemKey] = publication
	}

	valid := byKey["valid.pdf"]
	if valid.Title != "Test PDF Title" {
		t.Errorf("valid PDF title = %q, want Test PDF Title", valid.Title)
	}
	if len(valid.Authors) != 1 || valid.Authors[0].Name != "Test Author" {
		t.Errorf("valid PDF authors = %+v, want Test Author", valid.Authors)
	}
	if valid.Language != "ru" {
		t.Errorf("valid PDF language = %q, want ru", valid.Language)
	}
	if valid.File == nil || valid.File.Format != "pdf" {
		t.Errorf("valid PDF file = %+v, want format pdf", valid.File)
	}

	broken := byKey["broken_file.pdf"]
	if broken.Title != "broken file" {
		t.Errorf("broken PDF fallback title = %q, want broken file", broken.Title)
	}
	if broken.File == nil || broken.File.Format != "pdf" {
		t.Errorf("broken PDF file = %+v, want format pdf", broken.File)
	}
}
