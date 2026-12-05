package metadata

import (
	"io"
	"strings"
	"testing"
)

// treeOpener — open-функция поверх map для тестов дерева.
func treeOpener(files map[string]string) func(name string) (io.ReadCloser, error) {
	return func(name string) (io.ReadCloser, error) {
		content, ok := files[name]
		if !ok {
			return nil, io.EOF
		}
		return io.NopCloser(strings.NewReader(content)), nil
	}
}

func treeEntries(files map[string]string) []string {
	entries := make([]string, 0, len(files))
	for name := range files {
		entries = append(entries, name)
	}
	return entries
}

const treeContainer = `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`

const treeOPF = `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" unique-identifier="id">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>Книга</dc:title>
    <dc:description><p>Аннотация из дерева.</p></dc:description>
  </metadata>
</package>`

func TestParseEPUBTreeAnnotationWithRootPrefix(t *testing.T) {
	t.Parallel()

	// Типичный packed EPUB: дерево под префиксом «NNNNNN/».
	files := map[string]string{
		"123456/mimetype":                "application/epub+zip",
		"123456/META-INF/container.xml":  treeContainer,
		"123456/OEBPS/content.opf":       treeOPF,
		"FLibraryImageIndex.json":        "{}",
	}
	annotation, err := ParseEPUBTreeAnnotation(treeEntries(files), treeOpener(files))
	if err != nil {
		t.Fatalf("ParseEPUBTreeAnnotation() error = %v", err)
	}
	if annotation != "Аннотация из дерева." {
		t.Fatalf("ParseEPUBTreeAnnotation() = %q", annotation)
	}
}

func TestParseEPUBTreeAnnotationRootLevelTree(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"META-INF/container.xml": treeContainer,
		"OEBPS/content.opf":      treeOPF,
	}
	annotation, err := ParseEPUBTreeAnnotation(treeEntries(files), treeOpener(files))
	if err != nil {
		t.Fatalf("ParseEPUBTreeAnnotation() error = %v", err)
	}
	if annotation != "Аннотация из дерева." {
		t.Fatalf("ParseEPUBTreeAnnotation() = %q", annotation)
	}
}

func TestParseEPUBTreeAnnotationUnescapesRootfilePath(t *testing.T) {
	t.Parallel()

	// full-path — URI: пробелы экранированы, в имени записи — реальные.
	container := strings.Replace(treeContainer, "OEBPS/content.opf", "OEBPS/my%20book.opf", 1)
	files := map[string]string{
		"META-INF/container.xml": container,
		"OEBPS/my book.opf":      treeOPF,
	}
	annotation, err := ParseEPUBTreeAnnotation(treeEntries(files), treeOpener(files))
	if err != nil {
		t.Fatalf("ParseEPUBTreeAnnotation() error = %v", err)
	}
	if annotation != "Аннотация из дерева." {
		t.Fatalf("ParseEPUBTreeAnnotation() = %q", annotation)
	}
}

func TestParseEPUBTreeAnnotationRejectsNonTree(t *testing.T) {
	t.Parallel()

	files := map[string]string{"random.txt": "не книга"}
	if _, err := ParseEPUBTreeAnnotation(treeEntries(files), treeOpener(files)); err == nil {
		t.Fatal("ParseEPUBTreeAnnotation() без container.xml: error = nil, want ошибку")
	}
}
