package covers

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"testing"
)

const sampleFB2 = `<?xml version="1.0" encoding="utf-8"?>
<FictionBook xmlns:l="http://www.gribuser.ru/xml/fictionbook/2.0">
  <description>
    <title-info>
      <genre>sf</genre>
      <author><last-name>Автор</last-name></author>
      <book-title>Книга с обложкой</book-title>
      <coverpage><image l:href="#cover.jpg"/></coverpage>
      <lang>ru</lang>
    </title-info>
  </description>
  <body><section><p>Текст</p></section></body>
  <binary id="cover.jpg" content-type="image/jpeg">%s</binary>
  <binary id="other.png" content-type="image/png">QUJD</binary>
</FictionBook>`

var fakeJPEG = bytes.Repeat([]byte{0xff, 0xd8, 0xff, 0xe0, 0x41, 0x42}, 8)

func TestExtractFB2Cover(t *testing.T) {
	t.Parallel()

	encoded := base64.StdEncoding.EncodeToString(fakeJPEG)
	reader := strings.NewReader(fmtSampleFB2(encoded))
	data, contentType, err := ExtractFB2(reader, 1<<20)
	if err != nil {
		t.Fatalf("ExtractFB2() error = %v", err)
	}
	if !bytes.Equal(data, fakeJPEG) {
		t.Errorf("cover data = %d bytes, want %d bytes of source JPEG", len(data), len(fakeJPEG))
	}
	if contentType != "image/jpeg" {
		t.Errorf("content type = %q, want image/jpeg", contentType)
	}
}

func TestExtractFB2WithoutCoverpage(t *testing.T) {
	t.Parallel()

	withoutCover := strings.NewReader(`<?xml version="1.0"?>
<FictionBook><description><title-info><book-title>Без обложки</book-title></title-info></description>
<body><section><p>x</p></section></body>
<binary id="img.png" content-type="image/png">QUJD</binary></FictionBook>`)
	_, _, err := ExtractFB2(withoutCover, 1<<20)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("ExtractFB2() error = %v, want %v", err, ErrNotFound)
	}
}

func fmtSampleFB2(encoded string) string {
	return strings.ReplaceAll(sampleFB2, "%s", encoded)
}

func buildEPUB(t *testing.T, files map[string]string) *zip.Reader {
	t.Helper()

	archiveBuffer := new(bytes.Buffer)
	writer := zip.NewWriter(archiveBuffer)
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
	reader, err := zip.NewReader(bytes.NewReader(archiveBuffer.Bytes()), int64(archiveBuffer.Len()))
	if err != nil {
		t.Fatalf("open EPUB zip: %v", err)
	}
	return reader
}

const epubContainer = `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
  <rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`

func TestExtractEPUBCoverEPUB2Meta(t *testing.T) {
	t.Parallel()

	archive := buildEPUB(t, map[string]string{
		"META-INF/container.xml": epubContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
  <metadata><meta name="cover" content="cover-image"/></metadata>
  <manifest>
    <item id="cover-image" href="images/cover.jpeg" media-type="image/jpeg"/>
    <item id="chapter1" href="chapter1.xhtml" media-type="application/xhtml+xml"/>
  </manifest>
</package>`,
		"OEBPS/images/cover.jpeg": string(fakeJPEG),
	})
	data, contentType, err := ExtractEPUB(archive, 1<<20)
	if err != nil {
		t.Fatalf("ExtractEPUB() error = %v", err)
	}
	if !bytes.Equal(data, fakeJPEG) {
		t.Errorf("EPUB cover data mismatch: %d bytes", len(data))
	}
	if contentType != "image/jpeg" {
		t.Errorf("content type = %q, want image/jpeg", contentType)
	}
}

func TestExtractEPUBCoverEPUB3Properties(t *testing.T) {
	t.Parallel()

	archive := buildEPUB(t, map[string]string{
		"META-INF/container.xml": epubContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <manifest>
    <item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
    <item id="cover" href="cover.png" media-type="image/png" properties="cover-image scripted"/>
  </manifest>
</package>`,
		"OEBPS/cover.png": string(fakeJPEG),
	})
	data, contentType, err := ExtractEPUB(archive, 1<<20)
	if err != nil {
		t.Fatalf("ExtractEPUB() error = %v", err)
	}
	if !bytes.Equal(data, fakeJPEG) {
		t.Errorf("EPUB3 cover data mismatch: %d bytes", len(data))
	}
	if contentType != "image/png" {
		t.Errorf("content type = %q, want image/png", contentType)
	}
}

func TestExtractEPUBWithoutCover(t *testing.T) {
	t.Parallel()

	archive := buildEPUB(t, map[string]string{
		"META-INF/container.xml": epubContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
  <manifest><item id="chapter1" href="chapter1.xhtml" media-type="application/xhtml+xml"/></manifest>
</package>`,
	})
	_, _, err := ExtractEPUB(archive, 1<<20)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("ExtractEPUB() error = %v, want %v", err, ErrNotFound)
	}
}
