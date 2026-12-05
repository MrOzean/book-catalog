package content

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/archives"
	"bookcatalog/internal/catalog"
)

// testdataNestedEPUB — мини-архив формата lib.rus.ec: запись 474900.epub
// внутри себя содержит 7z с деревом EPUB (474900/...), при этом обложка
// OPS/CoverDesign.jpg в дереве отсутствует и лежит в sidecar-архивах
// covers/nested-epub.zip#474900 и images/nested-epub.zip#474900/1 (маппинг
// через FLibraryImageIndex.json в корне вложенного архива).
const testdataNestedEPUB = "nested-epub.7z"

func nestedEPUBService(t *testing.T) (*Service, string) {
	t.Helper()
	root := "testdata"
	service := testService(root, catalog.MediaFile{
		RelativePath:  testdataNestedEPUB,
		ArchivePath:   testdataNestedEPUB,
		InnerPath:     "474900.epub",
		ContainerKind: "7z",
		Format:        "epub",
		Mtime:         time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC),
		Availability:  "available",
	})
	return service, root
}

func openNestedEPUB(t *testing.T, service *Service) File {
	t.Helper()
	opened, err := service.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "epub")
	if err != nil {
		t.Fatalf("OpenFile() error = %v", err)
	}
	t.Cleanup(func() { _ = opened.Reader.Close() })
	return opened
}

// zipEntriesOf читает EPUB-zip из открытого файла и возвращает имена записей
// в порядке следования с их содержимым.
func zipEntriesOf(t *testing.T, opened File) []struct {
	Name string
	Body []byte
} {
	t.Helper()
	if opened.ReaderAt == nil {
		t.Fatal("opened EPUB has no ReaderAt after normalization")
	}
	archive, err := zip.NewReader(opened.ReaderAt, opened.Size)
	if err != nil {
		t.Fatalf("normalized EPUB is not a valid zip: %v", err)
	}
	var result []struct {
		Name string
		Body []byte
	}
	for _, file := range archive.File {
		reader, err := file.Open()
		if err != nil {
			t.Fatalf("open %q in repacked EPUB: %v", file.Name, err)
		}
		body, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatalf("read %q in repacked EPUB: %v", file.Name, err)
		}
		result = append(result, struct {
			Name string
			Body []byte
		}{file.Name, body})
	}
	return result
}

func TestOpenFileRepacksNestedEPUBWithSidecarImages(t *testing.T) {
	t.Parallel()

	service, _ := nestedEPUBService(t)
	opened := openNestedEPUB(t, service)
	if opened.Name != "474900.epub" || opened.Format != "epub" {
		t.Errorf("name/format = %q/%q", opened.Name, opened.Format)
	}

	entries := zipEntriesOf(t, opened)
	if len(entries) == 0 {
		t.Fatal("repacked EPUB is empty")
	}
	// mimetype — первая запись, без сжатия, по спецификации OCF.
	first := entries[0]
	if first.Name != "mimetype" {
		t.Errorf("first entry = %q, want mimetype", first.Name)
	}
	if string(first.Body) != "application/epub+zip" {
		t.Errorf("mimetype body = %q", first.Body)
	}

	byName := make(map[string][]byte, len(entries))
	for _, entry := range entries[1:] {
		byName[entry.Name] = entry.Body
	}
	for _, want := range []string{
		"META-INF/container.xml",
		"OPS/content.opf",
		"OPS/CoverPage.xhtml",
		"OPS/image1.jpg",      // была в дереве
		"OPS/CoverDesign.jpg", // подтянулась из covers/nested-epub.zip#474900
	} {
		if _, ok := byName[want]; !ok {
			t.Errorf("repacked EPUB has no entry %q; entries: %v", want, namesOf(entries))
		}
	}
	if _, ok := byName["FLibraryImageIndex.json"]; ok {
		t.Error("service file FLibraryImageIndex.json must not leak into EPUB")
	}
	// Иллюстрация images/<FILE>/<n> тоже из sidecar.
	if _, ok := byName["OPS/image1.jpg"]; ok {
		if !bytes.HasPrefix(byName["OPS/image1.jpg"], []byte{0xff, 0xd8}) {
			t.Error("tree image content mismatch")
		}
	}

	// Обложка подтянулась именно из sidecar: сравниваем с записью
	// covers/nested-epub.zip#474900.
	sidecarCover := readTestdataZipEntry(t, filepath.Join("testdata", "covers", "nested-epub.zip"), "474900")
	if !bytes.Equal(byName["OPS/CoverDesign.jpg"], sidecarCover) {
		t.Error("OPS/CoverDesign.jpg differs from covers sidecar entry")
	}
}

// stubArchive — in-memory archives.Archive для тестов перепаковки.
type stubArchive struct {
	order   []string
	entries map[string][]byte
}

func (archive *stubArchive) Format() archives.Format { return archives.FormatSevenZIP }

func (archive *stubArchive) Entries() []archives.Entry {
	entries := make([]archives.Entry, 0, len(archive.order))
	for _, name := range archive.order {
		entries = append(entries, archives.Entry{Name: name, Size: int64(len(archive.entries[name]))})
	}
	return entries
}

func (archive *stubArchive) OpenEntry(name string) (io.ReadCloser, error) {
	data, ok := archive.entries[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (archive *stubArchive) WalkEntries(fn func(entry archives.Entry, reader io.Reader) error) error {
	for _, entry := range archive.Entries() {
		if err := fn(entry, bytes.NewReader(archive.entries[entry.Name])); err != nil {
			return err
		}
	}
	return nil
}

func (archive *stubArchive) EntrySize(name string) (int64, bool) {
	data, ok := archive.entries[name]
	if !ok {
		return 0, false
	}
	return int64(len(data)), true
}

func (archive *stubArchive) Close() error { return nil }

// Регрессия (коллекция Traum): mimetype лежит в корне вложенного архива,
// а сам EPUB — в подпапке. Корень дерева определяется по META-INF/container.xml,
// иначе перепаковка давала EPUB с контентом в подпапке, и обложка не извлекалась.
func TestRepackEPUBTreeDetectsRootByContainerXML(t *testing.T) {
	t.Parallel()

	stub := &stubArchive{
		order: []string{"mimetype", "137877/META-INF/container.xml", "137877/OPS/content.opf"},
		entries: map[string][]byte{
			"mimetype":                      []byte("application/epub+zip"),
			"137877/META-INF/container.xml": []byte(`<?xml version="1.0"?><container/>`),
			"137877/OPS/content.opf":        []byte(`<?xml version="1.0"?><package/>`),
		},
	}

	result, err := repackEPUBTree(context.Background(), File{Name: "137877.epub", Format: "epub"}, stub, nil, bookLocation{})
	if err != nil {
		t.Fatalf("repackEPUBTree() error = %v", err)
	}
	t.Cleanup(func() { _ = result.Reader.Close() })

	entries := zipEntriesOf(t, result)
	if len(entries) == 0 || entries[0].Name != "mimetype" {
		t.Fatalf("first entry = %+v, want mimetype", entries)
	}
	byName := make(map[string][]byte, len(entries))
	for _, entry := range entries[1:] {
		byName[entry.Name] = entry.Body
	}
	for _, want := range []string{"META-INF/container.xml", "OPS/content.opf"} {
		if _, ok := byName[want]; !ok {
			t.Errorf("repacked EPUB has no root entry %q; entries: %v", want, namesOf(entries))
		}
	}
}

func TestDetectEPUBRoot(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		entries []string
		want    string
	}{
		{"container at root", []string{"mimetype", "META-INF/container.xml", "OPS/content.opf"}, ""},
		{"tree in subfolder", []string{"474900/mimetype", "474900/META-INF/container.xml"}, "474900"},
		{"traum layout", []string{"mimetype", "137877/META-INF/container.xml"}, "137877"},
		{"mimetype fallback", []string{"474900/mimetype", "474900/OPS/content.opf"}, "474900"},
		{"no markers", []string{"readme.txt"}, ""},
	}
	for _, testCase := range cases {
		entries := make([]archives.Entry, 0, len(testCase.entries))
		for _, name := range testCase.entries {
			entries = append(entries, archives.Entry{Name: name})
		}
		if got := detectEPUBRoot(entries); got != testCase.want {
			t.Errorf("%s: detectEPUBRoot() = %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

func TestOpenFileNormalizesEPUBForOriginDetails(t *testing.T) {
	t.Parallel()

	service, _ := nestedEPUBService(t)
	opened := openNestedEPUB(t, service)
	head := make([]byte, 4)
	if _, err := opened.ReaderAt.ReadAt(head, 0); err != nil {
		t.Fatalf("ReadAt: %v", err)
	}
	if string(head) != "PK\x03\x04" {
		t.Errorf("normalized head = %q, want zip magic", head)
	}
	if opened.ModTime.IsZero() {
		t.Error("ModTime lost during normalization")
	}
}

func TestOpenFilePassesThroughPlainBooks(t *testing.T) {
	t.Parallel()

	// Обычный fb2 в zip-архиве: поток не spool'ится, Seeker не появляется.
	root := t.TempDir()
	zipPath := filepath.Join(root, "fb2-0-9.zip")
	archive, err := os.Create(zipPath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	writer := zip.NewWriter(archive)
	entry, err := writer.Create("1.fb2")
	if err != nil {
		t.Fatalf("create entry: %v", err)
	}
	if _, err := entry.Write([]byte(`<?xml version="1.0"?><FictionBook><body/></FictionBook>`)); err != nil {
		t.Fatalf("write entry: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	_ = archive.Close()

	service := testService(root, catalog.MediaFile{
		RelativePath:  "fb2-0-9.zip",
		ArchivePath:   "fb2-0-9.zip",
		InnerPath:     "1.fb2",
		ContainerKind: "zip",
		Format:        "fb2",
		Availability:  "available",
	})
	opened, err := service.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "fb2")
	if err != nil {
		t.Fatalf("OpenFile() error = %v", err)
	}
	defer opened.Reader.Close()
	if opened.Seeker != nil {
		t.Error("plain fb2 entry should stay a stream")
	}
	body, err := io.ReadAll(opened.Reader)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !strings.HasPrefix(string(body), `<?xml`) {
		t.Errorf("fb2 body = %.32q", body)
	}

	// Gzip-обёртка над fb2 — декодируется во временный файл.
	gzipFB2 := filepath.Join(root, "wrapped.fb2")
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	_, _ = gzipWriter.Write([]byte(`<?xml version="1.0"?><FictionBook/>`))
	_ = gzipWriter.Close()
	if err := os.WriteFile(gzipFB2, buffer.Bytes(), 0o644); err != nil {
		t.Fatalf("write gzip fb2: %v", err)
	}
	wrapped := testService(root, catalog.MediaFile{
		RelativePath: "wrapped.fb2",
		Format:       "fb2",
		Availability: "available",
	})
	opened2, err := wrapped.OpenFile(context.Background(), uuid.Must(uuid.NewV7()), "fb2")
	if err != nil {
		t.Fatalf("OpenFile(gzip fb2) error = %v", err)
	}
	defer opened2.Reader.Close()
	body2, err := io.ReadAll(opened2.Reader)
	if err != nil {
		t.Fatalf("read unwrapped: %v", err)
	}
	if !strings.HasPrefix(string(body2), `<?xml`) {
		t.Errorf("unwrapped fb2 body = %.32q", body2)
	}
}

func namesOf(entries []struct {
	Name string
	Body []byte
}) []string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names
}

// readTestdataZipEntry читает запись zip-файла из testdata.
func readTestdataZipEntry(t *testing.T, zipPath, name string) []byte {
	t.Helper()
	archive, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open %s: %v", zipPath, err)
	}
	defer archive.Close()
	for _, file := range archive.File {
		if file.Name != name {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			t.Fatalf("open entry %q: %v", name, err)
		}
		body, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatalf("read entry %q: %v", name, err)
		}
		return body
	}
	t.Fatalf("entry %q not found in %s", name, zipPath)
	return nil
}
