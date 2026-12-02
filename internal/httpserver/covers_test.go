package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/content"
	"bookcatalog/internal/covers"
)

type fakeCovers struct {
	cover content.Cover
	err   error
	// hasDeadline фиксирует наличие дедлайна у контекста запроса: у
	// потоковых endpoint'ов API-таймаут не выставляется.
	hasDeadline bool
}

func (fake *fakeCovers) Cover(ctx context.Context, _ uuid.UUID) (content.Cover, error) {
	_, fake.hasDeadline = ctx.Deadline()
	return fake.cover, fake.err
}

func TestDownloadCoverReturnsImage(t *testing.T) {
	t.Parallel()

	service := &fakeCovers{cover: content.Cover{Data: []byte{0xff, 0xd8}, ContentType: "image/jpeg"}}
	handler := New(testLogger(), Dependencies{Covers: service}).Handler()
	fileID := uuid.Must(uuid.NewV7())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/publications/cover?fileId="+fileID.String(), nil))

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if response.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("Content-Type = %q", response.Header().Get("Content-Type"))
	}
}

func TestDownloadCoverMissingReturnsNoContent(t *testing.T) {
	t.Parallel()

	// Отсутствие обложки — штатная ситуация: 204 вместо 404, чтобы <img>
	// в браузере не логировал ошибки, и с кэшированием ответа.
	service := &fakeCovers{err: covers.ErrNotFound}
	handler := New(testLogger(), Dependencies{Covers: service}).Handler()
	fileID := uuid.Must(uuid.NewV7())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/publications/cover?fileId="+fileID.String(), nil))

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", response.Code)
	}
	if response.Body.Len() != 0 {
		t.Errorf("body = %q, want empty", response.Body.String())
	}
	if response.Header().Get("Cache-Control") == "" {
		t.Error("Cache-Control is empty, want caching for missing covers")
	}
}

func TestDownloadCoverIsExemptFromAPITimeout(t *testing.T) {
	t.Parallel()

	// Обложки ограничиваются собственным extract-таймаутом сервиса:
	// общий API-дедлайн на потоковые endpoint'ы не распространяется.
	service := &fakeCovers{cover: content.Cover{Data: []byte{0xff, 0xd8}, ContentType: "image/jpeg"}}
	handler := New(testLogger(), Dependencies{Covers: service, APITimeout: time.Minute}).Handler()
	fileID := uuid.Must(uuid.NewV7())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/publications/cover?fileId="+fileID.String(), nil))

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if service.hasDeadline {
		t.Error("cover request context has a deadline, want no API timeout on streaming endpoints")
	}
}
