package content

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/gen2brain/jxl"

	"bookcatalog/internal/archives"
)

// fakeNestedArchive — archives.Archive поверх map для юнит-тестов
// перепаковки без файлов на диске.
type fakeNestedArchive struct {
	entries map[string][]byte
}

func (archive *fakeNestedArchive) Format() archives.Format { return archives.FormatSevenZIP }

func (archive *fakeNestedArchive) Entries() []archives.Entry {
	entries := make([]archives.Entry, 0, len(archive.entries))
	for name := range archive.entries {
		entries = append(entries, archives.Entry{Name: name, Size: int64(len(archive.entries[name]))})
	}
	return entries
}

func (archive *fakeNestedArchive) OpenEntry(name string) (io.ReadCloser, error) {
	data, ok := archive.entries[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (archive *fakeNestedArchive) WalkEntries(fn func(entry archives.Entry, reader io.Reader) error) error {
	for _, entry := range archive.Entries() {
		if err := fn(entry, bytes.NewReader(archive.entries[entry.Name])); err != nil {
			return err
		}
	}
	return nil
}

func (archive *fakeNestedArchive) EntrySize(name string) (int64, bool) {
	data, ok := archive.entries[name]
	if !ok {
		return 0, false
	}
	return int64(len(data)), true
}

func (archive *fakeNestedArchive) Close() error { return nil }

// TestRepackTranscodesSidecarJXL: иллюстрация в sidecar-архиве, пережатая
// в JPEG XL под именем .jpg, должна попасть в EPUB уже настоящим JPEG.
func TestRepackTranscodesSidecarJXL(t *testing.T) {
	t.Parallel()

	// 1) Синтезируем JXL.
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	var jxlBuffer bytes.Buffer
	if err := jxl.Encode(&jxlBuffer, img); err != nil {
		t.Fatalf("encode JXL: %v", err)
	}

	// 2) Библиотека: covers/book-archive.zip#7 (JXL).
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "covers"), 0o755); err != nil {
		t.Fatal(err)
	}
	sidecar, err := os.Create(filepath.Join(root, "covers", "book-archive.zip"))
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(sidecar)
	entry, err := writer.Create("7")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(jxlBuffer.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	_ = sidecar.Close()

	// 3) Перепаковка дерева: картинка в дереве сама в JXL (под именем .jpg)
	// плюс индекс, ссылающийся на sidecar-запись (тоже JXL).
	nested := &fakeNestedArchive{entries: map[string][]byte{
		"7/mimetype":              []byte(epubMediaType),
		"META-INF/container.xml":  []byte("container"),
		"7/content.opf":           []byte("opf"),
		"7/pic.jpg":               jxlBuffer.Bytes(),
		"FLibraryImageIndex.json": []byte(`[{"id":"cover.jpg","num":-1}]`),
	}}
	opened := File{Name: "7.epub", Format: "epub"}
	result, err := repackEPUBTree(context.Background(), opened, nested, nil, bookLocation{
		rootPath:    root,
		archivePath: "book-archive.7z",
		innerPath:   "7.epub",
	})
	if err != nil {
		t.Fatalf("repackEPUBTree() error = %v", err)
	}
	defer result.Reader.Close()

	archive, err := zip.NewReader(result.ReaderAt, result.Size)
	if err != nil {
		t.Fatalf("repacked epub is not a zip: %v", err)
	}
	checked := make(map[string]bool)
	for _, file := range archive.File {
		if file.Name != "cover.jpg" && file.Name != "7/pic.jpg" {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(data) < 3 || data[0] != 0xff || data[1] != 0xd8 || data[2] != 0xff {
			t.Errorf("%s head = % x, want JPEG magic after JXL transcode", file.Name, data[:min(4, len(data))])
		}
		checked[file.Name] = true
	}
	if !checked["cover.jpg"] {
		t.Error("cover.jpg (sidecar) not found in repacked epub")
	}
	if !checked["7/pic.jpg"] {
		t.Error("7/pic.jpg (tree) not found in repacked epub")
	}
}
