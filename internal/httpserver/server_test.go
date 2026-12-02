package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestHealthEndpoints(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{Readiness: healthChecker{}}).Handler()
	for _, path := range []string{"/healthz", "/readyz", "/api/v1/health"} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
			}
			if contentType := response.Header().Get("Content-Type"); contentType != "application/json; charset=utf-8" {
				t.Errorf("Content-Type = %q", contentType)
			}

			var body map[string]string
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if body["status"] != "ok" {
				t.Errorf("status body = %q, want %q", body["status"], "ok")
			}
		})
	}
}

func TestReadinessReportsUnavailableDatabase(t *testing.T) {
	t.Parallel()

	handler := New(testLogger(), Dependencies{
		Readiness: healthChecker{err: errors.New("catalog is locked")},
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	var body map[string]string
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["error"] != "database unavailable" {
		t.Errorf("error = %q, want %q", body["error"], "database unavailable")
	}
}

func TestOpenAPIDocumentEndpoint(t *testing.T) {
	t.Parallel()

	document := `{"swagger":"2.0","paths":{}}`
	handler := New(testLogger(), Dependencies{
		OpenAPIDocument: func() string { return document },
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/openapi.json", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if contentType := response.Header().Get("Content-Type"); contentType != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", contentType)
	}
	if body := response.Body.String(); body != document {
		t.Errorf("body = %q, want %q", body, document)
	}
}

func TestUIRouteDoesNotOverrideServerRoutes(t *testing.T) {
	t.Parallel()

	ui := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "angular")
	})
	handler := New(testLogger(), Dependencies{Readiness: healthChecker{}, UI: ui}).Handler()

	rootResponse := httptest.NewRecorder()
	handler.ServeHTTP(rootResponse, httptest.NewRequest(http.MethodGet, "/catalog", nil))
	if rootResponse.Code != http.StatusOK || rootResponse.Body.String() != "angular" {
		t.Fatalf("UI response = (%d, %q), want (200, %q)", rootResponse.Code, rootResponse.Body.String(), "angular")
	}

	for _, requestPath := range []string{"/api/v1/health", "/healthz", "/readyz"} {
		t.Run(requestPath, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, requestPath, nil))
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
			}
			if contentType := response.Header().Get("Content-Type"); contentType != "application/json; charset=utf-8" {
				t.Errorf("Content-Type = %q, want JSON", contentType)
			}
		})
	}

	wrongMethodResponse := httptest.NewRecorder()
	handler.ServeHTTP(wrongMethodResponse, httptest.NewRequest(http.MethodPost, "/api/v1/health", nil))
	if wrongMethodResponse.Code != http.StatusMethodNotAllowed {
		t.Errorf("API wrong-method status = %d, want %d", wrongMethodResponse.Code, http.StatusMethodNotAllowed)
	}
}

func TestUnknownRouteReturnsNotFound(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequest(http.MethodGet, "/api/v1/unknown", nil)
	response := httptest.NewRecorder()
	New(testLogger(), Dependencies{}).Handler().ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

func TestReadinessRejectsUnsupportedMethod(t *testing.T) {
	t.Parallel()

	request := httptest.NewRequest(http.MethodPost, "/api/v1/health", nil)
	response := httptest.NewRecorder()
	New(testLogger(), Dependencies{}).Handler().ServeHTTP(response, request)

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
	if allow := response.Header().Get("Allow"); allow != "GET, HEAD" {
		t.Errorf("Allow = %q, want %q", allow, "GET, HEAD")
	}
}

type healthChecker struct {
	err error
}

func (checker healthChecker) PingContext(context.Context) error {
	return checker.err
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// capturingLogHandler собирает сообщения логов для проверки уровней
// логирования middleware.
type capturingLogHandler struct {
	mu       sync.Mutex
	messages []string
}

func (handler *capturingLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (handler *capturingLogHandler) Handle(_ context.Context, record slog.Record) error {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	handler.messages = append(handler.messages, record.Level.String()+" "+record.Message)
	return nil
}

func (handler *capturingLogHandler) WithAttrs([]slog.Attr) slog.Handler { return handler }
func (handler *capturingLogHandler) WithGroup(string) slog.Handler      { return handler }

func (handler *capturingLogHandler) contains(message string) bool {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	return slices.Contains(handler.messages, message)
}

func TestSlowRequestLoggedAsWarning(t *testing.T) {
	t.Parallel()

	logs := &capturingLogHandler{}
	searcher := &fakePublicationSearcher{searchDelay: 50 * time.Millisecond}
	handler := New(slog.New(logs), Dependencies{
		Search:               searcher,
		SlowRequestThreshold: 10 * time.Millisecond,
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/search/publications", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if !logs.contains("WARN slow HTTP request") {
		t.Errorf("logs = %v, want %q", logs.messages, "WARN slow HTTP request")
	}
}

func TestFastRequestNotLoggedAsSlow(t *testing.T) {
	t.Parallel()

	logs := &capturingLogHandler{}
	searcher := &fakePublicationSearcher{}
	handler := New(slog.New(logs), Dependencies{
		Search:               searcher,
		SlowRequestThreshold: time.Minute,
	}).Handler()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/search/publications", nil)
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if logs.contains("WARN slow HTTP request") {
		t.Errorf("logs = %v, fast request must not be logged as slow", logs.messages)
	}
}
