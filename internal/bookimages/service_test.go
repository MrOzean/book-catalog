package bookimages

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/content"
	"bookcatalog/internal/iolimit"
)

type fakeSourceStore struct {
	source catalog.CoverSource
	err    error
}

func (store *fakeSourceStore) GetCoverSource(_ context.Context, _ uuid.UUID) (catalog.CoverSource, error) {
	return store.source, store.err
}

type fakeFileOpener struct {
	data      []byte
	format    string
	err       error
	openCalls atomic.Int32
}

func (opener *fakeFileOpener) OpenFile(_ context.Context, _ uuid.UUID, _ string) (content.File, error) {
	opener.openCalls.Add(1)
	if opener.err != nil {
		return content.File{}, opener.err
	}
	return fileFromBytes(opener.data, opener.format), nil
}

// buildSidecarLibrary создаёт структуру FLibrary:
//
//	<root>/covers/b.zip      запись "100"
//	<root>/images/b.zip      записи "100/0", "100/1"
func buildSidecarLibrary(t *testing.T) (root string, coverJPEG, image0, image1 []byte) {
	t.Helper()

	root = t.TempDir()
	coverJPEG = bytes.Repeat([]byte{0xff, 0xd8, 0xff, 0xe0, 0x41}, 16)
	image0 = bytes.Repeat([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, 8)
	image1 = bytes.Repeat([]byte{0x47, 'I', 'F', '8', 0x39, 0x61}, 8)

	writeZip(t, filepath.Join(root, "covers", "b.zip"), map[string][]byte{"100": coverJPEG})
	writeZip(t, filepath.Join(root, "images", "b.zip"), map[string][]byte{
		"100/0": image0,
		"100/1": image1,
	})
	return root, coverJPEG, image0, image1
}

func writeZip(t *testing.T, path string, entries map[string][]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	writer := zip.NewWriter(file)
	for name, data := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create entry %s: %v", name, err)
		}
		if _, err := entry.Write(data); err != nil {
			t.Fatalf("write entry %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
}

// packedEPUBBook собирает запись .epub, которая является ZIP-контейнером
// с FLibraryImageIndex.json (в реальных коллекциях вложенный контейнер —
// 7z, для теста достаточно ZIP: детект по magic bytes общий).
func packedEPUBBook(t *testing.T, indexJSON string) []byte {
	t.Helper()

	archive := new(bytes.Buffer)
	writer := zip.NewWriter(archive)
	entry, err := writer.Create("FLibraryImageIndex.json")
	if err != nil {
		t.Fatalf("create index entry: %v", err)
	}
	if _, err := io.WriteString(entry, indexJSON); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close packed epub: %v", err)
	}
	return archive.Bytes()
}

func fileFromBytes(data []byte, format string) content.File {
	return content.File{
		Reader:  io.NopCloser(bytes.NewReader(data)),
		Name:    "book." + format,
		Format:  format,
		Size:    int64(len(data)),
		ModTime: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC),
	}
}

func newTestService(t *testing.T, source *fakeSourceStore, opener *fakeFileOpener) *Service {
	t.Helper()
	return NewService(
		source,
		opener,
		filepath.Join(t.TempDir(), "resources"),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		iolimit.New(2),
		30*time.Second,
	)
}

func sidecarSource(root string, format string) catalog.CoverSource {
	return catalog.CoverSource{
		RootPath:     root,
		CoversPath:   "covers",
		ArchivePath:  "books/b.7z",
		InnerPath:    "100." + format,
		Format:       format,
		Availability: "available",
		Mtime:        time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC),
	}
}

func TestFB2ExternalImages(t *testing.T) {
	t.Parallel()

	root, coverJPEG, image0, image1 := buildSidecarLibrary(t)
	fb2 := []byte(`<?xml version="1.0"?><FictionBook xmlns:l="x">
<description><title-info><book-title>T</book-title>
<coverpage><image l:href="#cover"/></coverpage></title-info></description>
<body><section><image l:href="#0"/><image l:href="#1"/><image l:href="#1"/><p>x</p></section></body>
</FictionBook>`)

	source := &fakeSourceStore{source: sidecarSource(root, "fb2")}
	opener := &fakeFileOpener{data: fb2, format: "fb2"}
	service := newTestService(t, source, opener)
	fileID := uuid.Must(uuid.NewV7())
	ctx := context.Background()

	refs, err := service.Index(ctx, fileID)
	if err != nil {
		t.Fatalf("Index() error = %v", err)
	}
	want := []ImageRef{{ID: "cover", Num: -1}, {ID: "0", Num: 0}, {ID: "1", Num: 1}}
	if len(refs) != len(want) {
		t.Fatalf("Index() = %+v, want %+v", refs, want)
	}
	for i := range want {
		if refs[i] != want[i] {
			t.Errorf("Index()[%d] = %+v, want %+v", i, refs[i], want[i])
		}
	}

	cases := []struct {
		id     string
		want   []byte
		wantCT string
	}{
		{"cover", coverJPEG, "image/jpeg"},
		{"0", image0, "image/png"},
		{"1", image1, "image/gif"},
	}
	for _, testCase := range cases {
		resource, err := service.Resource(ctx, fileID, testCase.id)
		if err != nil {
			t.Fatalf("Resource(%q) error = %v", testCase.id, err)
		}
		if !bytes.Equal(resource.Data, testCase.want) {
			t.Errorf("Resource(%q) = %d bytes, want %d", testCase.id, len(resource.Data), len(testCase.want))
		}
		if resource.ContentType != testCase.wantCT {
			t.Errorf("Resource(%q) type = %q, want %q", testCase.id, resource.ContentType, testCase.wantCT)
		}
	}

	// Кэш действует на ресурс: Index и три разных ресурса открывают книгу
	// четырежды, повторный запрос того же ресурса — попадание в кэш.
	if _, err := service.Resource(ctx, fileID, "1"); err != nil {
		t.Fatalf("cached Resource() error = %v", err)
	}
	if opener.openCalls.Load() != 4 {
		t.Errorf("OpenFile calls = %d, want 4 (Index + one per distinct resource)", opener.openCalls.Load())
	}

	if _, err := service.Resource(ctx, fileID, "5"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Resource(5) error = %v, want %v", err, ErrNotFound)
	}
}

func TestPackedEPUBExternalImages(t *testing.T) {
	t.Parallel()

	root, coverJPEG, _, image1 := buildSidecarLibrary(t)
	packed := packedEPUBBook(t, `[{"id":"coverpg.jpg","num":-1},{"id":"logo.png","num":1}]`)

	source := &fakeSourceStore{source: sidecarSource(root, "epub")}
	opener := &fakeFileOpener{data: packed, format: "epub"}
	service := newTestService(t, source, opener)
	fileID := uuid.Must(uuid.NewV7())
	ctx := context.Background()

	refs, err := service.Index(ctx, fileID)
	if err != nil {
		t.Fatalf("Index() error = %v", err)
	}
	want := []ImageRef{{ID: "coverpg.jpg", Num: -1}, {ID: "logo.png", Num: 1}}
	if len(refs) != len(want) || refs[0] != want[0] || refs[1] != want[1] {
		t.Fatalf("Index() = %+v, want %+v", refs, want)
	}

	resource, err := service.Resource(ctx, fileID, "coverpg.jpg")
	if err != nil {
		t.Fatalf("Resource(coverpg.jpg) error = %v", err)
	}
	if !bytes.Equal(resource.Data, coverJPEG) {
		t.Error("coverpg.jpg does not match covers sidecar entry")
	}

	resource, err = service.Resource(ctx, fileID, "logo.png")
	if err != nil {
		t.Fatalf("Resource(logo.png) error = %v", err)
	}
	if !bytes.Equal(resource.Data, image1) {
		t.Error("logo.png does not match images/100/1 sidecar entry")
	}

	if _, err := service.Resource(ctx, fileID, "missing.png"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Resource(missing) error = %v, want %v", err, ErrNotFound)
	}
}

func TestSelfContainedEPUBHasNoExternalResources(t *testing.T) {
	t.Parallel()

	// Обычный EPUB: zip без FLibraryImageIndex.json.
	epub := new(bytes.Buffer)
	writer := zip.NewWriter(epub)
	entry, err := writer.Create("mimetype")
	if err != nil {
		t.Fatalf("create mimetype: %v", err)
	}
	if _, err := entry.Write([]byte("application/epub+zip")); err != nil {
		t.Fatalf("write mimetype: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close epub: %v", err)
	}

	source := &fakeSourceStore{source: catalog.CoverSource{
		Format: "epub", Availability: "available",
	}}
	opener := &fakeFileOpener{data: epub.Bytes(), format: "epub"}
	service := newTestService(t, source, opener)
	fileID := uuid.Must(uuid.NewV7())
	ctx := context.Background()

	refs, err := service.Index(ctx, fileID)
	if err != nil {
		t.Fatalf("Index() error = %v", err)
	}
	if len(refs) != 0 {
		t.Errorf("Index() = %+v, want empty for self-contained EPUB", refs)
	}
	if _, err := service.Resource(ctx, fileID, "cover"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Resource() error = %v, want %v", err, ErrNotFound)
	}
}

func TestServiceMapsUnavailableAndMissingFiles(t *testing.T) {
	t.Parallel()

	missingStore := &fakeSourceStore{err: catalog.ErrMediaFileNotFound}
	service := newTestService(t, missingStore, &fakeFileOpener{})
	if _, err := service.Index(context.Background(), uuid.Must(uuid.NewV7())); !errors.Is(err, catalog.ErrMediaFileNotFound) {
		t.Errorf("Index() error = %v, want %v", err, catalog.ErrMediaFileNotFound)
	}

	unavailable := &fakeSourceStore{source: catalog.CoverSource{
		Format: "fb2", Availability: "missing", SourceItemKey: "inpx:x",
	}}
	service = newTestService(t, unavailable, &fakeFileOpener{})
	if _, err := service.Resource(context.Background(), uuid.Must(uuid.NewV7()), "cover"); !errors.Is(err, content.ErrFileUnavailable) {
		t.Errorf("Resource() error = %v, want %v", err, content.ErrFileUnavailable)
	}
}
