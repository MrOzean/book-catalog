package metadata

import (
	"archive/zip"
	"bytes"
	"io"
	"testing"
)

// buildEPUB собирает минимальный валидный EPUB-контейнер в памяти и
// возвращает его байты как io.ReaderAt с размером для zip.NewReader.
func buildEPUB(t *testing.T, files map[string]string) (*bytes.Reader, int64) {
	t.Helper()

	buffer := new(bytes.Buffer)
	writer := zip.NewWriter(buffer)
	for name, body := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create %q in EPUB: %v", name, err)
		}
		if _, err := io.WriteString(entry, body); err != nil {
			t.Fatalf("write %q in EPUB: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close EPUB writer: %v", err)
	}
	data := buffer.Bytes()
	return bytes.NewReader(data), int64(len(data))
}

const detailsContainer = `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`

func TestParseEPUBDetails(t *testing.T) {
	t.Parallel()

	readerAt, size := buildEPUB(t, map[string]string{
		"mimetype":               "application/epub+zip",
		"META-INF/container.xml": detailsContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="pub-id">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>Death and the Senator</dc:title>
    <dc:creator>Arthur C. Clarke</dc:creator>
    <dc:publisher>HarperCollins</dc:publisher>
    <dc:date>2008-04-01</dc:date>
    <dc:language>en</dc:language>
    <dc:identifier id="pub-id">urn:isbn:9780000000001</dc:identifier>
    <dc:identifier>clarke-2008-death-senator</dc:identifier>
    <dc:subject>Science Fiction</dc:subject>
    <dc:description>A short story about politics and space.</dc:description>
    <meta property="belongs-to-collection">Complete Stories</meta>
  </metadata>
  <manifest>
    <item id="cover" href="images/cover.png" media-type="image/png" properties="cover-image"/>
    <item id="chapter1" href="chapter1.xhtml" media-type="application/xhtml+xml"/>
    <item id="chapter2" href="chapter2.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
  <spine>
    <itemref idref="chapter1"/>
    <itemref idref="chapter2"/>
  </spine>
</package>`,
		"OEBPS/images/cover.png": "PNGDATA",
		"OEBPS/chapter1.xhtml":   "<html/>",
		"OEBPS/chapter2.xhtml":   "<html/>",
	})

	details, err := ParseEPUBDetails(readerAt, size)
	if err != nil {
		t.Fatalf("ParseEPUBDetails() error = %v", err)
	}

	if details.Title != "Death and the Senator" {
		t.Errorf("title = %q", details.Title)
	}
	if len(details.Creators) != 1 || details.Creators[0] != "Arthur C. Clarke" {
		t.Errorf("creators = %v", details.Creators)
	}
	if details.Publisher != "HarperCollins" || details.Date != "2008-04-01" || details.Language != "en" {
		t.Errorf("publisher/date/language = %q / %q / %q", details.Publisher, details.Date, details.Language)
	}
	if len(details.Identifiers) != 2 || details.Identifiers[0] != "urn:isbn:9780000000001" {
		t.Errorf("identifiers = %v", details.Identifiers)
	}
	if len(details.Subjects) != 1 || details.Subjects[0] != "Science Fiction" {
		t.Errorf("subjects = %v", details.Subjects)
	}
	if details.Description != "A short story about politics and space." {
		t.Errorf("description = %q", details.Description)
	}
	if details.Cover != "OEBPS/images/cover.png" {
		t.Errorf("cover = %q, want OEBPS/images/cover.png", details.Cover)
	}
	if details.SpineItems != 2 || details.ManifestSize != 3 {
		t.Errorf("spine/manifest = %d / %d", details.SpineItems, details.ManifestSize)
	}
	if details.Files != 6 {
		t.Errorf("files = %d, want 6", details.Files)
	}
	if details.TotalSize == 0 {
		t.Error("totalSize = 0")
	}
}

func TestParseEPUBDetailsEPUB2CoverMeta(t *testing.T) {
	t.Parallel()

	readerAt, size := buildEPUB(t, map[string]string{
		"META-INF/container.xml": detailsContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
  <metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
    <dc:title>EPUB2 Book</dc:title>
    <meta name="cover" content="the-cover"/>
  </metadata>
  <manifest>
    <item id="the-cover" href="cover.jpeg" media-type="image/jpeg"/>
  </manifest>
</package>`,
		"OEBPS/cover.jpeg": "JPEGDATA",
	})

	details, err := ParseEPUBDetails(readerAt, size)
	if err != nil {
		t.Fatalf("ParseEPUBDetails() error = %v", err)
	}
	if details.Cover != "OEBPS/cover.jpeg" {
		t.Errorf("cover = %q, want OEBPS/cover.jpeg", details.Cover)
	}
}

func TestParseEPUBDetailsRejectsBrokenContainer(t *testing.T) {
	t.Parallel()

	readerAt, size := buildEPUB(t, map[string]string{
		"META-INF/container.xml": detailsContainer,
	})
	if _, err := ParseEPUBDetails(readerAt, size); err == nil {
		t.Error("ParseEPUBDetails() without OPF error = nil, want failure")
	}
}

func TestResolveEPUBPath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		opfPath, href, want string
	}{
		{"OEBPS/content.opf", "images/cover.png", "OEBPS/images/cover.png"},
		{"content.opf", "cover.jpeg", "cover.jpeg"},
		{"OEBPS/content.opf", "/OEBPS2/x.png", "OEBPS2/x.png"},
		{"OEBPS/content.opf", "../evil.png", "evil.png"},
		{"OEBPS/content.opf", "../../evil.png", ""},
		{"OEBPS/content.opf", "/../evil.png", ""},
		{"content.opf", "", ""},
	}
	for _, testCase := range cases {
		if got := ResolveEPUBPath(testCase.opfPath, testCase.href); got != testCase.want {
			t.Errorf("ResolveEPUBPath(%q, %q) = %q, want %q",
				testCase.opfPath, testCase.href, got, testCase.want)
		}
	}
}
