package httpserver

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/content"
	"bookcatalog/internal/kosync"
)

func timeAfter2s() <-chan time.Time { return time.After(2 * time.Second) }

type fakeDownloadContent struct {
	fileID uuid.UUID
	data   []byte
}

func (f fakeDownloadContent) OpenFile(_ context.Context, _ uuid.UUID, _ string) (content.File, error) {
	r := bytes.NewReader(f.data)
	return content.File{Reader: io.NopCloser(r), Seeker: r, ReaderAt: r, Size: int64(len(f.data)), Name: "note.txt", Format: "txt"}, nil
}

func TestFileDigestCaptureGuards(t *testing.T) {
	t.Parallel()

	// Полный ответ 200 OK — дайджест считается.
	full := bytes.Repeat([]byte("x"), 5000)
	rec := httptest.NewRecorder()
	capW := wrapFileDigestCapture(rec, httptest.NewRequest(http.MethodGet, "/f", nil))
	capW.Header().Set("Content-Length", strconv.Itoa(len(full)))
	_, _ = capW.Write(full[:1000])
	_, _ = capW.Write(full[1000:])
	if d, ok := capW.digest(); !ok || d != mustPartialMD5(t, full) {
		t.Errorf("full response digest = %s, %v", d, ok)
	}

	// Range / HEAD / не-200 / усечённое тело — не сохраняются.
	for name, fn := range map[string]func() *fileDigestCapture{
		"range header": func() *fileDigestCapture {
			r := httptest.NewRequest(http.MethodGet, "/f", nil)
			r.Header.Set("Range", "bytes=0-100")
			c := wrapFileDigestCapture(httptest.NewRecorder(), r)
			_, _ = c.Write(full)
			return c
		},
		"HEAD": func() *fileDigestCapture {
			c := wrapFileDigestCapture(httptest.NewRecorder(), httptest.NewRequest(http.MethodHead, "/f", nil))
			_, _ = c.Write(full)
			return c
		},
		"206 status": func() *fileDigestCapture {
			c := wrapFileDigestCapture(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/f", nil))
			c.Header().Set("Content-Length", "100")
			c.WriteHeader(206)
			_, _ = c.Write(full[:100])
			return c
		},
		"short body vs content-length": func() *fileDigestCapture {
			c := wrapFileDigestCapture(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/f", nil))
			c.Header().Set("Content-Length", "5000")
			_, _ = c.Write(full[:100])
			return c
		},
	} {
		if _, ok := fn().digest(); ok {
			t.Errorf("%s: digest captured but must be skipped", name)
		}
	}
}

func mustPartialMD5(t *testing.T, data []byte) string {
	t.Helper()
	d, err := kosync.PartialMD5(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDownloadHotIndexesServedDigestAndFeedsBridge(t *testing.T) {
	t.Parallel()

	data := bytes.Repeat([]byte("abcdefgh"), 1000)
	fileID := uuid.Must(uuid.NewV7())

	// Bridge с индексируемым каталогом: проверяем связку RecordServedFileAsync → lookup.
	indexed := newIndexableHotCatalog(fileID)
	bridge := kosync.NewBridge(indexed, nil, nil)

	handler := New(testLogger(), Dependencies{
		Content:       fakeDownloadContent{fileID: fileID, data: data},
		Users:         nil, // open mode
		KOSync:        bridge,
		KOSyncEnabled: true,
	}).Handler()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/publications/file?fileId="+fileID.String(), nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), data) {
		t.Fatalf("download status=%d, body len=%d", rec.Code, rec.Body.Len())
	}

	wantDigest := mustPartialMD5(t, data)
	// Ждём фоновую запись дайджеста (без sleep — канал с таймаутом).
	select {
	case got := <-indexed.ch:
		if got != wantDigest {
			t.Fatalf("indexed digest = %s, want %s (от реально скачанных байтов)", got, wantDigest)
		}
	case <-timeAfter2s():
		t.Fatal("hot digest was not recorded asynchronously")
	}

	// И теперь резолв через мост находит этот файл по дайджесту скачанного.
	found, _, err := indexed.FindMediaFileByDigest(context.Background(), wantDigest)
	if err != nil || found.ID != fileID {
		t.Errorf("post-download lookup by served digest failed: %+v, %v", found, err)
	}
}

func newIndexableHotCatalog(fileID uuid.UUID) *indexableHotCatalog {
	return &indexableHotCatalog{fileID: fileID, digests: map[string]bool{}, ch: make(chan string, 8)}
}

type indexableHotCatalog struct {
	mu      sync.Mutex
	fileID  uuid.UUID
	digests map[string]bool
	ch      chan string
}

func (c *indexableHotCatalog) FindMediaFileByDigest(_ context.Context, digest string) (catalog.MediaFile, uuid.UUID, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.digests[digest] {
		return catalog.MediaFile{}, uuid.Nil, catalog.ErrMediaFileNotFound
	}
	return catalog.MediaFile{ID: c.fileID, Format: "txt"}, uuid.Nil, nil
}

func (c *indexableHotCatalog) MediaFileDigestValues(_ context.Context, _ uuid.UUID) ([]string, error) {
	return nil, nil
}

func (c *indexableHotCatalog) RecordMediaFileDigests(_ context.Context, _ uuid.UUID, items []catalog.MediaFileDigestItem) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, item := range items {
		c.digests[item.Digest] = true
		select {
		case c.ch <- item.Digest:
		default:
		}
	}
	return nil
}
