package covers

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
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
	calls  atomic.Int32
}

func (store *fakeSourceStore) GetCoverSource(_ context.Context, _ uuid.UUID) (catalog.CoverSource, error) {
	store.calls.Add(1)
	return store.source, store.err
}

type fakeFileOpener struct {
	file      content.File
	err       error
	openCalls atomic.Int32
}

func (opener *fakeFileOpener) OpenFile(_ context.Context, _ uuid.UUID, _ string) (content.File, error) {
	opener.openCalls.Add(1)
	return opener.file, opener.err
}

func fb2File(t *testing.T) content.File {
	t.Helper()
	encoded := []byte(base64.StdEncoding.EncodeToString(fakeJPEG))
	data := []byte(`<?xml version="1.0"?><FictionBook xmlns:l="x">` +
		`<description><title-info><book-title>T</book-title>` +
		`<coverpage><image l:href="#c"/></coverpage></title-info></description>` +
		`<body><section><p>x</p></section></body>` +
		`<binary id="c" content-type="image/jpeg">` + string(encoded) + `</binary></FictionBook>`)
	return content.File{
		Reader:  io.NopCloser(bytes.NewReader(data)),
		Name:    "book.fb2",
		Format:  "fb2",
		Size:    int64(len(data)),
		ModTime: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC),
	}
}

func newTestService(t *testing.T, source *fakeSourceStore, opener *fakeFileOpener) *Service {
	t.Helper()
	return NewService(
		source,
		opener,
		filepath.Join(t.TempDir(), "covers"),
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		iolimit.New(2),
		30*time.Second,
	)
}

func TestServiceExtractsEmbeddedFB2AndCaches(t *testing.T) {
	t.Parallel()

	source := &fakeSourceStore{source: catalog.CoverSource{
		Format: "fb2", Availability: "available",
		Mtime: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC),
	}}
	opener := &fakeFileOpener{file: fb2File(t)}
	service := newTestService(t, source, opener)
	fileID := uuid.Must(uuid.NewV7())

	cover, err := service.Cover(context.Background(), fileID)
	if err != nil {
		t.Fatalf("Cover() error = %v", err)
	}
	if cover.ContentType != "image/jpeg" || len(cover.Data) == 0 {
		t.Errorf("cover = %d bytes, %q", len(cover.Data), cover.ContentType)
	}
	if opener.openCalls.Load() != 1 {
		t.Errorf("OpenFile calls = %d, want 1", opener.openCalls.Load())
	}

	// Второй запрос обслуживается дисковым кэшем: файл не открывается заново.
	cover2, err := service.Cover(context.Background(), fileID)
	if err != nil {
		t.Fatalf("second Cover() error = %v", err)
	}
	if !bytes.Equal(cover2.Data, cover.Data) {
		t.Error("cached cover differs from extracted cover")
	}
	if opener.openCalls.Load() != 1 {
		t.Errorf("OpenFile calls after cache hit = %d, want 1", opener.openCalls.Load())
	}
}

func TestServicePrefersExternalCover(t *testing.T) {
	t.Parallel()

	libraryRoot := t.TempDir()
	coversDir := filepath.Join(libraryRoot, "covers")
	if err := os.MkdirAll(coversDir, 0o755); err != nil {
		t.Fatalf("mkdir covers: %v", err)
	}
	// Sidecar-ZIP формата FLibrary/Heimdall: имя = базе книжного архива,
	// запись = FILE без расширения.
	externalJPEG := bytes.Repeat([]byte{0xff, 0xd8, 0xff, 0xe0, 0x41}, 32)
	archivePath := filepath.Join(coversDir, "fb2-000000-009999.zip")
	zipFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("create cover zip: %v", err)
	}
	zipWriter := zip.NewWriter(zipFile)
	entry, err := zipWriter.Create("12345")
	if err != nil {
		t.Fatalf("create zip entry: %v", err)
	}
	if _, err := entry.Write(externalJPEG); err != nil {
		t.Fatalf("write zip entry: %v", err)
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := zipFile.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}

	source := &fakeSourceStore{source: catalog.CoverSource{
		RootPath:     libraryRoot,
		CoversPath:   "covers",
		LibID:        "12345",
		ArchivePath:  "books/fb2-000000-009999.7z",
		InnerPath:    "12345.fb2",
		Format:       "fb2",
		Availability: "available",
	}}
	opener := &fakeFileOpener{file: fb2File(t)}
	service := newTestService(t, source, opener)

	cover, err := service.Cover(context.Background(), uuid.Must(uuid.NewV7()))
	if err != nil {
		t.Fatalf("Cover() error = %v", err)
	}
	if !bytes.Equal(cover.Data, externalJPEG) {
		t.Errorf("cover data = %d bytes, want sidecar entry %d bytes", len(cover.Data), len(externalJPEG))
	}
	if !strings.HasPrefix(cover.ContentType, "image/") {
		t.Errorf("content type = %q, want image/*", cover.ContentType)
	}
	if opener.openCalls.Load() != 0 {
		t.Errorf("OpenFile calls = %d, want 0 for external cover", opener.openCalls.Load())
	}
}

func TestServiceFallsBackToEmbeddedWhenExternalMissing(t *testing.T) {
	t.Parallel()

	// CoversPath настроен, но sidecar-ZIP для этого архива отсутствует.
	source := &fakeSourceStore{source: catalog.CoverSource{
		RootPath:     t.TempDir(),
		CoversPath:   "covers",
		LibID:        "99999",
		ArchivePath:  "books/fb2-000000-009999.7z",
		InnerPath:    "99999.fb2",
		Format:       "fb2",
		Availability: "available",
	}}
	opener := &fakeFileOpener{file: fb2File(t)}
	service := newTestService(t, source, opener)

	cover, err := service.Cover(context.Background(), uuid.Must(uuid.NewV7()))
	if err != nil {
		t.Fatalf("Cover() error = %v", err)
	}
	if cover.ContentType != "image/jpeg" {
		t.Errorf("content type = %q, want embedded image/jpeg", cover.ContentType)
	}
	if opener.openCalls.Load() != 1 {
		t.Errorf("OpenFile calls = %d, want 1", opener.openCalls.Load())
	}
}

func TestServiceFallsBackWhenCoverEntryMissing(t *testing.T) {
	t.Parallel()

	libraryRoot := t.TempDir()
	coversDir := filepath.Join(libraryRoot, "covers")
	if err := os.MkdirAll(coversDir, 0o755); err != nil {
		t.Fatalf("mkdir covers: %v", err)
	}
	// Sidecar-ZIP есть, но записи с FILE книги в нём нет.
	zipFile, err := os.Create(filepath.Join(coversDir, "fb2-000000-009999.zip"))
	if err != nil {
		t.Fatalf("create cover zip: %v", err)
	}
	zipWriter := zip.NewWriter(zipFile)
	if _, err := zipWriter.Create("77777"); err != nil {
		t.Fatalf("create zip entry: %v", err)
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	_ = zipFile.Close()

	source := &fakeSourceStore{source: catalog.CoverSource{
		RootPath:     libraryRoot,
		CoversPath:   "covers",
		ArchivePath:  "fb2-000000-009999.7z",
		InnerPath:    "12345.fb2",
		Format:       "fb2",
		Availability: "available",
	}}
	opener := &fakeFileOpener{file: fb2File(t)}
	service := newTestService(t, source, opener)

	cover, err := service.Cover(context.Background(), uuid.Must(uuid.NewV7()))
	if err != nil {
		t.Fatalf("Cover() error = %v", err)
	}
	if cover.ContentType != "image/jpeg" {
		t.Errorf("content type = %q, want embedded image/jpeg fallback", cover.ContentType)
	}
}

func TestServiceReturnsNotFoundWithoutCover(t *testing.T) {
	t.Parallel()

	plainFB2 := content.File{
		Reader:  io.NopCloser(bytes.NewReader([]byte(`<FictionBook><description><title-info><book-title>X</book-title></title-info></description><body/></FictionBook>`))),
		Name:    "plain.fb2",
		Format:  "fb2",
		Size:    120,
		ModTime: time.Now(),
	}
	source := &fakeSourceStore{source: catalog.CoverSource{
		Format: "fb2", Availability: "available",
	}}
	opener := &fakeFileOpener{file: plainFB2}
	service := newTestService(t, source, opener)

	fileID := uuid.Must(uuid.NewV7())
	_, err := service.Cover(context.Background(), fileID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Cover() error = %v, want %v", err, ErrNotFound)
	}

	// Повторный запрос обслуживается негативным кэшем: книга не открывается
	// заново (браузер перезапрашивает 204 волнами — каждая должна быть дешёвой).
	_, err = service.Cover(context.Background(), fileID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("second Cover() error = %v, want %v", err, ErrNotFound)
	}
	if opener.openCalls.Load() != 1 {
		t.Errorf("OpenFile calls = %d, want 1 (negative cache hit)", opener.openCalls.Load())
	}
}

func TestServiceMapsMissingFileAndUnavailable(t *testing.T) {
	t.Parallel()

	missingStore := &fakeSourceStore{err: catalog.ErrMediaFileNotFound}
	service := newTestService(t, missingStore, &fakeFileOpener{})
	if _, err := service.Cover(context.Background(), uuid.Must(uuid.NewV7())); !errors.Is(err, catalog.ErrMediaFileNotFound) {
		t.Errorf("Cover() error = %v, want %v", err, catalog.ErrMediaFileNotFound)
	}

	unavailable := &fakeSourceStore{source: catalog.CoverSource{
		Format: "fb2", Availability: "missing", SourceItemKey: "inpx:x",
	}}
	service = newTestService(t, unavailable, &fakeFileOpener{})
	if _, err := service.Cover(context.Background(), uuid.Must(uuid.NewV7())); !errors.Is(err, content.ErrFileUnavailable) {
		t.Errorf("Cover() error = %v, want %v", err, content.ErrFileUnavailable)
	}
}

func TestServiceRejectsTraversalInCoversPath(t *testing.T) {
	t.Parallel()

	source := &fakeSourceStore{source: catalog.CoverSource{
		RootPath:     t.TempDir(),
		CoversPath:   `..\evil`,
		LibID:        "1",
		ArchivePath:  "books/fb2-000000-009999.7z",
		InnerPath:    "1.fb2",
		Format:       "fb2",
		Availability: "available",
	}}
	opener := &fakeFileOpener{file: fb2File(t)}
	service := newTestService(t, source, opener)

	_, err := service.Cover(context.Background(), uuid.Must(uuid.NewV7()))
	var validationErr catalog.ValidationError
	if !errors.As(err, &validationErr) {
		t.Errorf("Cover() error = %v, want ValidationError", err)
	}
}
