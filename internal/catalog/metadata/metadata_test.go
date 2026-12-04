package metadata

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const testFB2 = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0">
  <description>
    <title-info>
      <genre>sf_action</genre>
      <genre>fantasy</genre>
      <author>
        <first-name>Иван</first-name>
        <last-name>Петров</last-name>
      </author>
      <author>
        <first-name>Мария</first-name>
        <middle-name>Сергеевна</middle-name>
        <last-name>Сидорова</last-name>
      </author>
      <book-title>Книга метаданных</book-title>
      <annotation><p>Описание</p></annotation>
      <date value="2019"/>
      <keywords>тестовая, библиотека, fiction</keywords>
      <lang>ru</lang>
      <sequence name="Тестовая серия" number="2.5"/>
    </title-info>
    <publish-info>
      <year>2020</year>
      <isbn>978-5-17-123456-7</isbn>
    </publish-info>
  </description>
</FictionBook>`

func TestParseFB2(t *testing.T) {
	t.Parallel()

	result, err := ParseFB2(bytes.NewBufferString(testFB2))
	if err != nil {
		t.Fatalf("ParseFB2() error = %v", err)
	}

	if result.Title != "Книга метаданных" {
		t.Errorf("Title = %q", result.Title)
	}
	if len(result.Authors) != 2 || result.Authors[0] != "Иван Петров" || result.Authors[1] != "Мария Сергеевна Сидорова" {
		t.Errorf("Authors = %+v", result.Authors)
	}
	if result.Language != "ru" {
		t.Errorf("Language = %q", result.Language)
	}
	if len(result.Genres) != 2 || result.Genres[0] != "sf_action" || result.Genres[1] != "fantasy" {
		t.Errorf("Genres = %+v", result.Genres)
	}
	if len(result.Keywords) != 3 || result.Keywords[2] != "fiction" {
		t.Errorf("Keywords = %+v", result.Keywords)
	}
	if result.Year != 2019 {
		t.Errorf("Year = %d, want 2019", result.Year)
	}
	if result.ISBN != "9785171234567" {
		t.Errorf("ISBN = %q", result.ISBN)
	}
	if result.SeriesName != "Тестовая серия" || result.SeriesNumber != "2.5" {
		t.Errorf("Series = %q/%q", result.SeriesName, result.SeriesNumber)
	}
	if result.Annotation != "Описание" {
		t.Errorf("Annotation = %q", result.Annotation)
	}
}

func TestParseFB2Windows1251(t *testing.T) {
	t.Parallel()

	// "Книга" в Windows-1251: CA ED E8 E3 E0.
	encoded := []byte(`<?xml version="1.0" encoding="windows-1251"?><FictionBook><description><title-info><book-title>`)
	encoded = append(encoded, 0xCA, 0xED, 0xE8, 0xE3, 0xE0)
	encoded = append(encoded, []byte(`</book-title><lang>ru</lang></title-info></description></FictionBook>`)...)

	result, err := ParseFB2(bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("ParseFB2() error = %v", err)
	}
	if result.Title != "Книга" || result.Language != "ru" {
		t.Errorf("result = %+v", result)
	}
}

func TestParseFB2Windows1252(t *testing.T) {
	t.Parallel()

	body, err := charmap.Windows1252.NewEncoder().Bytes([]byte(`<FictionBook><description><title-info><book-title>Café noir</book-title><lang>fr</lang></title-info></description></FictionBook>`))
	if err != nil {
		t.Fatalf("encode Windows-1252: %v", err)
	}
	encoded := append([]byte(`<?xml version="1.0" encoding="windows-1252"?>`), body...)

	result, err := ParseFB2(bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("ParseFB2() error = %v", err)
	}
	if result.Title != "Café noir" || result.Language != "fr" {
		t.Errorf("result = %+v", result)
	}
}

func TestParseFB2GB18030(t *testing.T) {
	t.Parallel()

	body, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(`<FictionBook><description><title-info><book-title>中文书</book-title><lang>zh</lang></title-info></description></FictionBook>`))
	if err != nil {
		t.Fatalf("encode GB18030: %v", err)
	}
	encoded := append([]byte(`<?xml version="1.0" encoding="gb18030"?>`), body...)

	result, err := ParseFB2(bytes.NewReader(encoded))
	if err != nil {
		t.Fatalf("ParseFB2() error = %v", err)
	}
	if result.Title != "中文书" || result.Language != "zh" {
		t.Errorf("result = %+v", result)
	}
}

func TestParseEPUB(t *testing.T) {
	t.Parallel()

	epubPath := createTestEPUB(t)
	content, err := os.ReadFile(epubPath)
	if err != nil {
		t.Fatalf("read test EPUB: %v", err)
	}

	result, err := ParseEPUB(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		t.Fatalf("ParseEPUB() error = %v", err)
	}

	if result.Title != "EPUB Metadata" {
		t.Errorf("Title = %q", result.Title)
	}
	if len(result.Authors) != 2 || result.Authors[0] != "Alice Writer" || result.Authors[1] != "Bob Coauthor" {
		t.Errorf("Authors = %+v", result.Authors)
	}
	if result.Language != "en" {
		t.Errorf("Language = %q", result.Language)
	}
	if len(result.Genres) != 2 || result.Genres[1] != "Adventure" {
		t.Errorf("Genres = %+v", result.Genres)
	}
	if result.Year != 2021 {
		t.Errorf("Year = %d, want 2021", result.Year)
	}
	if result.Rating != 8 {
		t.Errorf("Rating = %d, want 8", result.Rating)
	}
	if result.ISBN != "9781234567890" {
		t.Errorf("ISBN = %q", result.ISBN)
	}
	if result.SeriesName != "Digital Series" || result.SeriesNumber != "3" {
		t.Errorf("Series = %q/%q", result.SeriesName, result.SeriesNumber)
	}
	if len(result.Keywords) != 2 || result.Keywords[1] != "epub" {
		t.Errorf("Keywords = %+v", result.Keywords)
	}
	if result.Annotation != "Первый абзац & описания.\nВторой абзац." {
		t.Errorf("Annotation = %q", result.Annotation)
	}
}

func createTestEPUB(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "metadata.epub")
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create EPUB: %v", err)
	}
	defer file.Close()

	archive := zip.NewWriter(file)
	writeZIPEntry(t, archive, "META-INF/container.xml", `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles>
    <rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/>
  </rootfiles>
</container>`)
	writeZIPEntry(t, archive, "OEBPS/content.opf", `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" unique-identifier="id">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>EPUB Metadata</dc:title>
    <dc:creator>Alice Writer</dc:creator>
    <dc:creator>Bob Coauthor</dc:creator>
    <dc:identifier opf:scheme="ISBN" xmlns:opf="http://www.idpf.org/2007/opf">978-1-234-56789-0</dc:identifier>
    <dc:date>2021-11-20</dc:date>
    <dc:subject>Fiction</dc:subject>
    <dc:subject>Adventure</dc:subject>
    <dc:description><p>Первый абзац &amp; описания.</p><p>Второй <b>абзац</b>.</p></dc:description>
    <dc:language>en</dc:language>
    <meta name="calibre:series" content="Digital Series"/>
    <meta name="calibre:series_index" content="3"/>
    <meta name="calibre:keywords" content="test, epub"/>
    <meta name="calibre:rating" content="8"/>
  </metadata>
</package>`)
	if err := archive.Close(); err != nil {
		t.Fatalf("close EPUB archive: %v", err)
	}
	return path
}

func writeZIPEntry(t *testing.T, archive *zip.Writer, name string, content string) {
	t.Helper()
	writer, err := archive.Create(name)
	if err != nil {
		t.Fatalf("create ZIP entry %q: %v", name, err)
	}
	if _, err := io.WriteString(writer, content); err != nil {
		t.Fatalf("write ZIP entry %q: %v", name, err)
	}
}
