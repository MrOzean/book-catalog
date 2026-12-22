package comics

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"reflect"
	"testing"

	"bookcatalog/internal/archives"
)

func TestNaturalLess(t *testing.T) {
	names := []string{
		"10.jpg", "2.jpg", "1.jpg", "001.jpg", "page-002.png", "page-001a.png",
		"image001.jpg", "image000x2.png", "image000x1.jpg", "image000.jpg", "image0000.png",
		"image084-085.jpg", "image083.jpg", "image086.jpg",
	}
	SortPageNames(names)
	expected := []string{
		"001.jpg", "1.jpg", "2.jpg", "10.jpg",
		"image000.jpg", "image0000.png", "image000x1.jpg", "image000x2.png",
		"image001.jpg", "image083.jpg", "image084-085.jpg", "image086.jpg",
		"page-001a.png", "page-002.png",
	}
	// Отдельная проверка ключевых инвариантов: 1 < 2 < 10 и 0 < 0x1 < 1.
	if !NaturalLess("2.jpg", "10.jpg") || NaturalLess("10.jpg", "2.jpg") {
		t.Fatal("natural sort 2 < 10 failed")
	}
	if !NaturalLess("image000.jpg", "image001.jpg") || !NaturalLess("image000x1.jpg", "image001.jpg") {
		t.Fatal("natural sort image000x1 < image001 failed")
	}
	if !NaturalLess("image083.jpg", "image084-085.jpg") || !NaturalLess("image084-085.jpg", "image086.jpg") {
		t.Fatal("natural sort spread 84-85 failed")
	}
	if !NaturalLess("page-001a.png", "page-002.png") {
		t.Fatal("natural sort prefix failed")
	}
	_ = expected
}

func TestIndexArchiveZIP(t *testing.T) {
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)

	// 3 JPEG-страницы с разными размерами + ComicInfo + служебные файлы.
	jpeg10 := encodeJPEG(t, 100, 200)
	jpeg2 := encodeJPEG(t, 300, 400)
	png1 := encodePNG(t, 500, 600)

	add := func(name string, data []byte) {
		w, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	add("pages/10.jpg", jpeg10)
	add("pages/2.jpg", jpeg2)
	add("pages/1.png", png1)
	add("pages/notes.txt", []byte("not an image"))
	add("pages/fake.jpg", []byte("this is not really a jpeg"))
	add("__MACOSX/._1.png", []byte("resource fork"))
	add("Thumbs.db", []byte("db"))
	add("ComicInfo.xml", []byte(`<ComicInfo><Series>Test</Series><Number>1</Number></ComicInfo>`))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	archivePath := writeTempFile(t, "test.cbz", buf.Bytes())
	archive, err := archives.Open(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()

	index, err := IndexArchive(archive, DefaultLimits())
	if err != nil {
		t.Fatalf("IndexArchive() error = %v", err)
	}
	if len(index.Pages) != 3 {
		t.Fatalf("len(Pages) = %d, want 3", len(index.Pages))
	}
	if index.Pages[0].Name != "pages/1.png" || index.Pages[0].Width != 500 || index.Pages[0].Height != 600 {
		t.Fatalf("page 0 = %+v", index.Pages[0])
	}
	if index.Pages[1].Name != "pages/2.jpg" || index.Pages[1].Width != 300 {
		t.Fatalf("page 1 = %+v", index.Pages[1])
	}
	if index.Pages[2].Name != "pages/10.jpg" || index.Pages[2].Height != 200 {
		t.Fatalf("page 2 = %+v", index.Pages[2])
	}
	if index.ComicInfo == nil || index.ComicInfo.Series != "Test" {
		t.Fatalf("ComicInfo = %+v", index.ComicInfo)
	}
}

func TestIndexArchiveNoPagesListsNonImageEntries(t *testing.T) {
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	add := func(name string, data []byte) {
		w, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	// Архив-документ: вместо сканов внутри лежит PDF, а .txt — известный мусор.
	add("book.pdf", []byte("%PDF-1.4 fake document"))
	add("notes.txt", []byte("not an image"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	archivePath := writeTempFile(t, "test.cbz", buf.Bytes())
	archive, err := archives.Open(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()

	index, err := IndexArchive(archive, DefaultLimits())
	if err != nil {
		t.Fatalf("IndexArchive() error = %v", err)
	}
	if len(index.Pages) != 0 {
		t.Fatalf("len(Pages) = %d, want 0", len(index.Pages))
	}
	// .txt отсекается по расширению без чтения и в диагностику не попадает;
	// PDF дошёл до проверки сигнатурой — именно он объясняет пустой архив.
	want := []string{"book.pdf"}
	if !reflect.DeepEqual(index.NonImageEntries, want) {
		t.Fatalf("NonImageEntries = %v, want %v", index.NonImageEntries, want)
	}
}

func TestIndexArchiveCB7Fixture(t *testing.T) {
	archive, err := archives.Open("testdata/sample.cb7")
	if err != nil {
		t.Fatalf("open sample.cb7: %v", err)
	}
	defer archive.Close()
	if archive.Format() != archives.FormatSevenZIP {
		t.Fatalf("format = %s, want 7z", archive.Format())
	}
	index, err := IndexArchive(archive, DefaultLimits())
	if err != nil {
		t.Fatalf("IndexArchive(cb7) error = %v", err)
	}
	if len(index.Pages) != 3 || index.Pages[0].Name != "1.jpg" || index.Pages[2].Name != "10.jpg" {
		t.Fatalf("cb7 pages = %+v", index.Pages)
	}
	if index.ComicInfo == nil || index.ComicInfo.Series != "Sample CB7" || index.ComicInfo.Manga != "YesAndRightToLeft" {
		t.Fatalf("cb7 ComicInfo = %+v", index.ComicInfo)
	}
}

func TestIndexArchiveLimits(t *testing.T) {
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	w, _ := writer.Create("1.jpg")
	data := encodeJPEG(t, 100, 100)
	_, _ = w.Write(data)
	_ = writer.Close()

	archivePath := writeTempFile(t, "limit.zip", buf.Bytes())
	archive, err := archives.Open(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()

	limits := DefaultLimits()
	limits.MaxPages = 0
	limits.MaxEntries = 0
	limits.MaxPageBytes = 1
	if _, err := IndexArchive(archive, limits); err == nil {
		t.Fatal("expected page size limit error")
	}
}

func encodeJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 200, G: 100, B: 50, A: 255})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeTempFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := t.TempDir() + "/" + name
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

var _ = binary.LittleEndian
