package covers

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"io"
	"strings"
	"testing"

	"github.com/gen2brain/jxl"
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

// fakePNG — минимальные валидные magic bytes PNG (sniffing формата).
var fakePNG = append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, fakeJPEG...)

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
		"OEBPS/cover.png": string(fakePNG),
	})
	data, contentType, err := ExtractEPUB(archive, 1<<20)
	if err != nil {
		t.Fatalf("ExtractEPUB() error = %v", err)
	}
	if !bytes.Equal(data, fakePNG) {
		t.Errorf("EPUB3 cover data mismatch: %d bytes", len(data))
	}
	if contentType != "image/png" {
		t.Errorf("content type = %q, want image/png", contentType)
	}
}

func TestExtractEPUBURLEncodedCoverHref(t *testing.T) {
	t.Parallel()

	// Href манифеста — URI: пробелы/скобки экранированы, запись в zip
	// хранится декодированным именем (реальные FB2->EPUB конвертеры).
	archive := buildEPUB(t, map[string]string{
		"META-INF/container.xml": epubContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
  <metadata><meta name="cover" content="c"/></metadata>
  <manifest><item id="c" href="images/The%20Cover%20%5Bv1.0%5D.jpg" media-type="image/jpeg"/></manifest>
</package>`,
		"OEBPS/images/The Cover [v1.0].jpg": string(fakeJPEG),
	})
	data, contentType, err := ExtractEPUB(archive, 1<<20)
	if err != nil {
		t.Fatalf("ExtractEPUB() error = %v", err)
	}
	if !bytes.Equal(data, fakeJPEG) {
		t.Errorf("cover data mismatch: %d bytes", len(data))
	}
	if contentType != "image/jpeg" {
		t.Errorf("content type = %q, want image/jpeg", contentType)
	}
}

func TestExtractEPUBTraumCoverFallback(t *testing.T) {
	t.Parallel()

	// OEB 1.2 (OverDrive) без декларации cover: обложки FBTools в манифесте
	// как «~covNNNN.jpg»; лицевая — наименьший номер.
	archive := buildEPUB(t, map[string]string{
		"META-INF/container.xml": epubContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package>
  <metadata><dc-metadata xmlns:dc="http://purl.org/dc/elements/1.1/"/></metadata>
  <manifest>
    <item id="page" href="page.html" media-type="text/html"/>
    <item id="~cov0005" href="~cov0005.jpg" media-type="image/jpeg"/>
    <item id="~cov0006" href="~cov0006.htm" media-type="text/html"/>
    <item id="~cov0004" href="~cov0004.jpg" media-type="image/jpeg"/>
    <item id="inner" href="images/inner.jpg" media-type="image/jpeg"/>
  </manifest>
</package>`,
		"OEBPS/~cov0004.jpg":     string(fakeJPEG),
		"OEBPS/~cov0005.jpg":     "OTHER",
		"OEBPS/images/inner.jpg": "INNER",
	})
	data, contentType, err := ExtractEPUB(archive, 1<<20)
	if err != nil {
		t.Fatalf("ExtractEPUB() error = %v", err)
	}
	if !bytes.Equal(data, fakeJPEG) {
		t.Errorf("cover data = %q, want ~cov0004.jpg content", data)
	}
	if contentType != "image/jpeg" {
		t.Errorf("content type = %q, want image/jpeg", contentType)
	}
}

func TestExtractEPUBDeclaredCoverXHTMLFallsBackToTraumImage(t *testing.T) {
	t.Parallel()

	// Traum декларирует обложкой XHTML-страницу (~cov0006.htm): кандидат
	// отбрасывается по magic bytes, обложкой становится ~cov0001.jpg.
	archive := buildEPUB(t, map[string]string{
		"META-INF/container.xml": epubContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package>
  <metadata><meta name="cover" content="cover-page"/></metadata>
  <manifest>
    <item id="cover-page" href="~cov0006.htm" media-type="text/html"/>
    <item id="~cov0001" href="~cov0001.jpg" media-type="image/jpeg"/>
  </manifest>
</package>`,
		"OEBPS/~cov0006.htm": "<?xml version=\"1.0\"?><html xmlns=\"http://www.w3.org/1999/xhtml\"/>",
		"OEBPS/~cov0001.jpg": string(fakeJPEG),
	})
	data, contentType, err := ExtractEPUB(archive, 1<<20)
	if err != nil {
		t.Fatalf("ExtractEPUB() error = %v", err)
	}
	if !bytes.Equal(data, fakeJPEG) {
		t.Errorf("cover data = %q, want ~cov0001.jpg content", data)
	}
	if contentType != "image/jpeg" {
		t.Errorf("content type = %q, want image/jpeg", contentType)
	}
}

func TestExtractEPUBDetectsActualImageFormat(t *testing.T) {
	t.Parallel()

	// JPEG XL по magic bytes (FF 0A) транскодируется в JPEG: зеркала
	// пережимают обложки в JXL под именами .jpg.
	jxlData := encodeTestJXL(t)
	archive := buildEPUB(t, map[string]string{
		"META-INF/container.xml": epubContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <manifest><item id="c" href="cover.bin" media-type="image/jpeg" properties="cover-image"/></manifest>
</package>`,
		"OEBPS/cover.bin": string(jxlData),
	})
	data, contentType, err := ExtractEPUB(archive, 1<<20)
	if err != nil {
		t.Fatalf("ExtractEPUB() error = %v", err)
	}
	if contentType != "image/jpeg" {
		t.Errorf("content type = %q, want image/jpeg after JXL transcode", contentType)
	}
	if len(data) < 3 || data[0] != 0xff || data[1] != 0xd8 || data[2] != 0xff {
		t.Errorf("cover head = % x, want JPEG magic after transcode", data[:4])
	}

	// SVG обложка отдаётся как image/svg+xml.
	svg := `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`
	archive = buildEPUB(t, map[string]string{
		"META-INF/container.xml": epubContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <manifest><item id="c" href="cover.svg" media-type="image/svg+xml" properties="cover-image"/></manifest>
</package>`,
		"OEBPS/cover.svg": svg,
	})
	_, contentType, err = ExtractEPUB(archive, 1<<20)
	if err != nil {
		t.Fatalf("ExtractEPUB(svg) error = %v", err)
	}
	if contentType != "image/svg+xml" {
		t.Errorf("content type = %q, want image/svg+xml", contentType)
	}
}

// encodeTestJXL кодирует синтетическое изображение в JPEG XL тестовым
// энкодером (честный JXL codestream для проверки транскодинга).
func encodeTestJXL(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, image.White.C)
		}
	}
	var buffer bytes.Buffer
	if err := jxl.Encode(&buffer, img); err != nil {
		t.Fatalf("encode JXL: %v", err)
	}
	return buffer.Bytes()
}

// TestExtractEPUBDetectsAVIF: AVIF (ISO-BMFF, ftypavif) проходит как есть
// с честным MIME — свежие браузеры декодируют его нативно.
func TestExtractEPUBDetectsAVIF(t *testing.T) {
	t.Parallel()

	avif := append([]byte{0x00, 0x00, 0x00, 0x1c, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f'}, fakeJPEG...)
	archive := buildEPUB(t, map[string]string{
		"META-INF/container.xml": epubContainer,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
  <manifest><item id="c" href="cover.avif" media-type="image/avif" properties="cover-image"/></manifest>
</package>`,
		"OEBPS/cover.avif": string(avif),
	})
	_, contentType, err := ExtractEPUB(archive, 1<<20)
	if err != nil {
		t.Fatalf("ExtractEPUB(avif) error = %v", err)
	}
	if contentType != "image/avif" {
		t.Errorf("content type = %q, want image/avif", contentType)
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
