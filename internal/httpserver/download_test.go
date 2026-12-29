package httpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/content"
	"bookcatalog/internal/maintenance"
)

func TestHandleImportStatuses(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	otherLibraryID := uuid.Must(uuid.NewV7())
	finishedAt := time.Now().UTC()
	importer := &fakeImporter{importStatuses: []catalog.ImportStatus{
		{
			LibraryID:     libraryID,
			GenerationID:  uuid.Must(uuid.NewV7()),
			Status:        catalog.GenerationStatusPublished,
			StartedAt:     finishedAt.Add(-2 * time.Minute),
			FinishedAt:    &finishedAt,
			ImportedCount: 100,
			SkippedCount:  5,
			IssueCount:    2,
		},
		{
			LibraryID:     otherLibraryID,
			GenerationID:  uuid.Must(uuid.NewV7()),
			Status:        catalog.GenerationStatusStaging,
			StartedAt:     finishedAt.Add(-time.Minute),
			ImportedCount: 42,
		},
	}}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()

	t.Run("all statuses", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries/import/status", nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", response.Code)
		}
		var page catalog.ImportStatusPage
		if err := json.NewDecoder(response.Body).Decode(&page); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(page.Items) != 2 {
			t.Fatalf("items = %d, want 2", len(page.Items))
		}
	})

	t.Run("filter by libraryId", func(t *testing.T) {
		target := "/api/v1/libraries/import/status?libraryId=" + libraryID.String()
		request := httptest.NewRequest(http.MethodGet, target, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", response.Code)
		}
		var page catalog.ImportStatusPage
		if err := json.NewDecoder(response.Body).Decode(&page); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(page.Items) != 1 || page.Items[0].LibraryID != libraryID {
			t.Fatalf("items = %+v, want one status for the library", page.Items)
		}
		if page.Items[0].ImportedCount != 100 || page.Items[0].SkippedCount != 5 || page.Items[0].IssueCount != 2 {
			t.Errorf("counters = %+v", page.Items[0])
		}
	})

	t.Run("invalid libraryId", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries/import/status?libraryId=nope", nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", response.Code)
		}
	})
}

type fakeContentService struct {
	file content.File
	err  error
}

func (fake fakeContentService) OpenFile(_ context.Context, _ uuid.UUID, _ string) (content.File, error) {
	return fake.file, fake.err
}

func okTestFile() content.File {
	reader := strings.NewReader("book body")
	return content.File{
		Reader:  io.NopCloser(reader),
		Seeker:  reader,
		Name:    "book.fb2",
		Format:  "fb2",
		Size:    int64(len("book body")),
		ModTime: time.Now().UTC(),
	}
}

func TestHandleDownloadPublicationFileStreamsContent(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{
		Content: fakeContentService{file: okTestFile()},
	}).Handler()

	request := httptest.NewRequest(http.MethodGet, "/api/v1/publications/file?fileId="+uuid.Must(uuid.NewV7()).String(), nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if body := response.Body.String(); body != "book body" {
		t.Errorf("body = %q", body)
	}
	if contentType := response.Header().Get("Content-Type"); contentType != "application/xml" {
		t.Errorf("Content-Type = %q", contentType)
	}
}

func TestHandleDownloadPublicationFileServesPDF(t *testing.T) {
	t.Parallel()

	pdfBody := "%PDF-1.4\n" + strings.Repeat("0123456789abcdef\n", 8) + "%%EOF\n"
	newHandler := func() http.Handler {
		return New(testLogger(), Dependencies{
			Content: fakeContentService{file: content.File{
				Reader:  io.NopCloser(strings.NewReader(pdfBody)),
				Seeker:  strings.NewReader(pdfBody),
				Name:    "document.pdf",
				Format:  "pdf",
				Size:    int64(len(pdfBody)),
				ModTime: time.Now().UTC(),
			}},
		}).Handler()
	}

	t.Run("full download", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/publications/file?fileId="+uuid.Must(uuid.NewV7()).String(), nil)
		response := httptest.NewRecorder()
		newHandler().ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
		}
		if contentType := response.Header().Get("Content-Type"); contentType != "application/pdf" {
			t.Errorf("Content-Type = %q, want application/pdf", contentType)
		}
		if response.Body.String() != pdfBody {
			t.Errorf("body length/content mismatch: got %d bytes, want %d", response.Body.Len(), len(pdfBody))
		}
	})

	t.Run("range request", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/publications/file?fileId="+uuid.Must(uuid.NewV7()).String(), nil)
		request.Header.Set("Range", "bytes=0-7")
		response := httptest.NewRecorder()
		newHandler().ServeHTTP(response, request)

		if response.Code != http.StatusPartialContent {
			t.Fatalf("status = %d, want 206: %s", response.Code, response.Body.String())
		}
		if contentType := response.Header().Get("Content-Type"); contentType != "application/pdf" {
			t.Errorf("Content-Type = %q, want application/pdf", contentType)
		}
		if response.Body.String() != pdfBody[:8] {
			t.Errorf("range body = %q, want %q", response.Body.String(), pdfBody[:8])
		}
	})
}

func TestHandleDownloadPublicationFileValidatesQuery(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{
		Content: fakeContentService{file: okTestFile()},
	}).Handler()

	for _, target := range []string{
		"/api/v1/publications/file",
		"/api/v1/publications/file?fileId=not-a-uuid",
	} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("GET %s status = %d, want 400", target, response.Code)
		}
	}
}

func TestHandleDownloadPublicationFileMapsErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want int
	}{
		{name: "not found", err: catalog.ErrMediaFileNotFound, want: http.StatusNotFound},
		{name: "unavailable", err: content.ErrFileUnavailable, want: http.StatusGone},
		{name: "validation", err: catalog.ValidationError("bad format"), want: http.StatusBadRequest},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := New(testLogger(), Dependencies{
				Content: fakeContentService{err: test.err},
			}).Handler()
			request := httptest.NewRequest(http.MethodGet, "/api/v1/publications/file?fileId="+uuid.Must(uuid.NewV7()).String(), nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Errorf("status = %d, want %d", response.Code, test.want)
			}
		})
	}
}

func TestHandleDownloadPublicationFileStreamedArchiveEntry(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{
		Content: fakeContentService{file: content.File{
			Reader:  io.NopCloser(strings.NewReader("archived body")),
			Name:    "1019.fb2",
			Format:  "fb2",
			Size:    int64(len("archived body")),
			ModTime: time.Now().UTC(),
		}},
	}).Handler()

	request := httptest.NewRequest(http.MethodGet, "/api/v1/publications/file?fileId="+uuid.Must(uuid.NewV7()).String(), nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if body := response.Body.String(); body != "archived body" {
		t.Errorf("body = %q", body)
	}
	if length := response.Header().Get("Content-Length"); length != "13" {
		t.Errorf("Content-Length = %q, want 13", length)
	}
}

func txtTestFile() content.File {
	reader := strings.NewReader("Глава 1\r\n\r\nТекст & <книги>.")
	return content.File{
		Reader:  io.NopCloser(reader),
		Seeker:  reader,
		Name:    "war_and_peace.txt",
		Format:  "txt",
		Size:    int64(reader.Len()),
		ModTime: time.Now().UTC(),
	}
}

func TestHandleDownloadPublicationFileConvertsTXTToFB2(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{
		Content: fakeContentService{file: txtTestFile()},
	}).Handler()

	target := "/api/v1/publications/file?fileId=" + uuid.Must(uuid.NewV7()).String() + "&format=txt&convert=fb2"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
	}
	if contentType := response.Header().Get("Content-Type"); contentType != "application/xml" {
		t.Errorf("Content-Type = %q", contentType)
	}
	if disposition := response.Header().Get("Content-Disposition"); !strings.Contains(disposition, "war_and_peace.fb2") {
		t.Errorf("Content-Disposition = %q", disposition)
	}
	body := response.Body.String()
	if length := response.Header().Get("Content-Length"); length != strconv.Itoa(len(body)) {
		t.Errorf("Content-Length = %q, want %d", length, len(body))
	}
	for _, want := range []string{
		"<FictionBook",
		"<book-title>war and peace</book-title>",
		"<title><p>Глава 1</p></title>",
		"<p>Текст &amp; &lt;книги&gt;.</p>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("converted body has no %q:\n%s", want, body)
		}
	}
}

func TestHandleDownloadPublicationFileConvertsMarkdownToFB2(t *testing.T) {
	t.Parallel()

	reader := strings.NewReader("# Глава 1\n\nТекст с **жирным**.")
	handler := New(testLogger(), Dependencies{
		Content: fakeContentService{file: content.File{
			Reader:  io.NopCloser(reader),
			Seeker:  reader,
			Name:    "notes.md",
			Format:  "md",
			Size:    int64(reader.Len()),
			ModTime: time.Now().UTC(),
		}},
	}).Handler()

	target := "/api/v1/publications/file?fileId=" + uuid.Must(uuid.NewV7()).String() + "&format=md&convert=fb2"
	request := httptest.NewRequest(http.MethodGet, target, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	for _, want := range []string{
		"<book-title>notes</book-title>",
		"<title><p>Глава 1</p></title>",
		"<p>Текст с <strong>жирным</strong>.</p>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("converted body has no %q:\n%s", want, body)
		}
	}
}

func TestHandleDownloadPublicationFileValidatesConvert(t *testing.T) {
	t.Parallel()

	t.Run("unknown target format", func(t *testing.T) {
		t.Parallel()
		handler := New(testLogger(), Dependencies{
			Content: fakeContentService{file: txtTestFile()},
		}).Handler()
		target := "/api/v1/publications/file?fileId=" + uuid.Must(uuid.NewV7()).String() + "&format=txt&convert=pdf"
		request := httptest.NewRequest(http.MethodGet, target, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", response.Code)
		}
	})

	t.Run("unsupported source format", func(t *testing.T) {
		t.Parallel()
		handler := New(testLogger(), Dependencies{
			Content: fakeContentService{file: okTestFile()},
		}).Handler()
		target := "/api/v1/publications/file?fileId=" + uuid.Must(uuid.NewV7()).String() + "&format=fb2&convert=fb2"
		request := httptest.NewRequest(http.MethodGet, target, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", response.Code)
		}
	})
}

type fakeMaintenance struct {
	status maintenance.Status
}

func (fake fakeMaintenance) Status() maintenance.Status {
	return fake.status
}

func TestHandleLibraryStats(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	importer := &fakeImporter{libraryStats: catalog.LibraryStats{
		LibraryID:      libraryID,
		Publications:   185820,
		AvailableFiles: 185800,
		MissingFiles:   20,
		Authors:        49508,
		Series:         12000,
		Issues:         52,
		Formats:        []catalog.StatCount{{Name: "fb2", Count: 185820}},
		Languages:      []catalog.StatCount{{Name: "ru", Count: 180000}, {Name: "en", Count: 5820}},
		Genres:         []catalog.StatCount{{Name: "sf", Count: 90000}},
	}}
	handler := New(testLogger(), Dependencies{Importer: importer}).Handler()

	t.Run("stats for library", func(t *testing.T) {
		target := "/api/v1/libraries/stats?libraryId=" + libraryID.String()
		request := httptest.NewRequest(http.MethodGet, target, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", response.Code)
		}
		var stats catalog.LibraryStats
		if err := json.NewDecoder(response.Body).Decode(&stats); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if stats.Publications != 185820 || stats.MissingFiles != 20 || stats.Authors != 49508 {
			t.Errorf("stats = %+v", stats)
		}
		if len(stats.Languages) != 2 {
			t.Errorf("Languages = %+v", stats.Languages)
		}
	})

	t.Run("missing libraryId", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries/stats", nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", response.Code)
		}
	})

	t.Run("exempt from API timeout", func(t *testing.T) {
		// Тяжёлые аналитические endpoint'ы (статистика, список публикаций)
		// не ограничиваются API-дедлайном: их медлительность свойственна
		// по устройству, а не признак зависания.
		importer := &fakeImporter{}
		handler := New(testLogger(), Dependencies{Importer: importer, APITimeout: time.Minute}).Handler()
		for _, target := range []string{
			"/api/v1/libraries/stats?libraryId=" + libraryID.String(),
			"/api/v1/libraries/publications?libraryId=" + libraryID.String(),
		} {
			request := httptest.NewRequest(http.MethodGet, target, nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Errorf("%s: status = %d, want 200", target, response.Code)
			}
		}
		if importer.statsHasDeadline {
			t.Error("stats request context has a deadline, want no API timeout")
		}
		if importer.listHasDeadline {
			t.Error("publications request context has a deadline, want no API timeout")
		}
	})

	t.Run("invalid libraryId", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/api/v1/libraries/stats?libraryId=nope", nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want 400", response.Code)
		}
	})
}

func TestHandleMaintenanceStatus(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{
		Maintenance: fakeMaintenance{status: maintenance.Status{
			Enabled:      true,
			Interval:     "1h0m0s",
			StartedAt:    time.Now().UTC().Format(time.RFC3339),
			RunCount:     7,
			LastRunAt:    time.Now().UTC().Format(time.RFC3339),
			LastDuration: 42,
			NextRunAt:    time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		}},
	}).Handler()

	request := httptest.NewRequest(http.MethodGet, "/api/v1/maintenance/status", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	var status maintenance.Status
	if err := json.NewDecoder(response.Body).Decode(&status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !status.Enabled || status.RunCount != 7 || status.LastDuration != 42 {
		t.Errorf("status = %+v", status)
	}
}
