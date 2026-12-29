package webui

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandlerSupportsGeneratedAndSourceOnlyBuilds(t *testing.T) {
	t.Parallel()

	handler, err := Handler()
	if err != nil {
		t.Fatalf("create embedded UI handler: %v", err)
	}
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	switch response.Code {
	case http.StatusOK:
		if !strings.Contains(string(body), "<bc-root>") {
			t.Error("embedded index.html does not contain Angular root element")
		}
	case http.StatusServiceUnavailable:
		if !strings.Contains(string(body), "npm run build") {
			t.Error("source-only response does not explain how to build the UI")
		}
	default:
		t.Fatalf("status = %d, want 200 with generated UI or 503 without it", response.Code)
	}
}

func TestSourceOnlyHandler(t *testing.T) {
	t.Parallel()

	response := httptest.NewRecorder()
	sourceOnlyHandler{}.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	if !strings.Contains(response.Body.String(), "npm run build") {
		t.Errorf("body = %q, want build instructions", response.Body.String())
	}

	apiResponse := httptest.NewRecorder()
	sourceOnlyHandler{}.ServeHTTP(apiResponse, httptest.NewRequest(http.MethodGet, "/api/v1/unknown", nil))
	if apiResponse.Code != http.StatusNotFound {
		t.Errorf("API status = %d, want %d", apiResponse.Code, http.StatusNotFound)
	}
}

func TestSPAHandler(t *testing.T) {
	t.Parallel()

	handler, err := NewHandler(fstest.MapFS{
		"index.html":                      {Data: []byte("<!doctype html><app-root></app-root>")},
		"main-PHGFGEOF.js":                {Data: []byte("console.log('ok')")},
		"genres.json":                     {Data: []byte(`{"sf":"Science fiction"}`)},
		"manifest.webmanifest":            {Data: []byte(`{"name":"Book Catalog"}`)},
		"assets/pdfjs/pdf.worker.min.mjs": {Data: []byte(`export const ok = 1;`)},
		"ngsw-worker.js":                  {Data: []byte("self.addEventListener('fetch', () => {})")},
		"reader/worker.js":                {Data: []byte("postMessage('ready')")},
		"reader/nested/file":              {Data: []byte("asset without extension")},
		"reader/nested/dir/x":             {Data: []byte("nested asset")},
	})
	if err != nil {
		t.Fatalf("create UI handler: %v", err)
	}

	tests := []struct {
		name                string
		method              string
		requestPath         string
		wantStatus          int
		wantBody            string
		wantContentType     string
		wantContentTypePart string
		wantCacheControl    string
	}{
		{
			name:             "root serves index",
			requestPath:      "/",
			wantStatus:       http.StatusOK,
			wantBody:         "<!doctype html><app-root></app-root>",
			wantContentType:  "text/html; charset=utf-8",
			wantCacheControl: "no-cache",
		},
		{
			name:             "Angular route serves index",
			requestPath:      "/catalog/authors/author-id",
			wantStatus:       http.StatusOK,
			wantBody:         "<!doctype html><app-root></app-root>",
			wantContentType:  "text/html; charset=utf-8",
			wantCacheControl: "no-cache",
		},
		{
			name:             "index path serves index directly",
			requestPath:      "/index.html",
			wantStatus:       http.StatusOK,
			wantBody:         "<!doctype html><app-root></app-root>",
			wantCacheControl: "no-cache",
		},
		{
			name:                "hashed asset is immutable",
			requestPath:         "/main-PHGFGEOF.js",
			wantStatus:          http.StatusOK,
			wantBody:            "console.log('ok')",
			wantContentTypePart: "javascript",
			wantCacheControl:    "public, max-age=31536000, immutable",
		},
		{
			name:             "unhashed asset is revalidated",
			requestPath:      "/genres.json",
			wantStatus:       http.StatusOK,
			wantBody:         `{"sf":"Science fiction"}`,
			wantContentType:  "application/json",
			wantCacheControl: "no-cache",
		},
		{
			name:             "web app manifest has manifest MIME type",
			requestPath:      "/manifest.webmanifest",
			wantStatus:       http.StatusOK,
			wantContentType:  "application/manifest+json; charset=utf-8",
			wantCacheControl: "no-cache",
		},
		{
			name:             "mjs worker module is served as javascript not windows text/plain",
			requestPath:      "/assets/pdfjs/pdf.worker.min.mjs",
			wantStatus:       http.StatusOK,
			wantContentType:  "text/javascript; charset=utf-8",
			wantCacheControl: "no-cache",
		},
		{
			name:             "service worker is not cached immutably",
			requestPath:      "/ngsw-worker.js",
			wantStatus:       http.StatusOK,
			wantCacheControl: "no-cache",
		},
		{
			name:        "nested reader asset",
			requestPath: "/reader/worker.js",
			wantStatus:  http.StatusOK,
			wantBody:    "postMessage('ready')",
		},
		{
			name:        "HEAD static asset",
			method:      http.MethodHead,
			requestPath: "/main-PHGFGEOF.js",
			wantStatus:  http.StatusOK,
		},
		{
			name:        "missing asset does not return HTML",
			requestPath: "/missing.js",
			wantStatus:  http.StatusNotFound,
		},
		{
			name:        "unknown API route does not return HTML",
			requestPath: "/api/v1/unknown",
			wantStatus:  http.StatusNotFound,
		},
		{
			name:        "unknown Swagger route does not return HTML",
			requestPath: "/swagger/unknown",
			wantStatus:  http.StatusNotFound,
		},
		{
			name:        "health path with slash does not return HTML",
			requestPath: "/healthz/",
			wantStatus:  http.StatusNotFound,
		},
		{
			name:        "readiness subpath does not return HTML",
			requestPath: "/readyz/unknown",
			wantStatus:  http.StatusNotFound,
		},
		{
			name:        "OPDS routes never fall back to Angular shell",
			requestPath: "/opds/new",
			wantStatus:  http.StatusNotFound,
		},
		{
			name:        "unsupported method",
			method:      http.MethodPost,
			requestPath: "/catalog",
			wantStatus:  http.StatusMethodNotAllowed,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			method := test.method
			if method == "" {
				method = http.MethodGet
			}
			request := httptest.NewRequest(method, test.requestPath, nil)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
			if test.wantBody != "" && response.Body.String() != test.wantBody {
				t.Errorf("body = %q, want %q", response.Body.String(), test.wantBody)
			}
			if test.wantContentType != "" && response.Header().Get("Content-Type") != test.wantContentType {
				t.Errorf("Content-Type = %q, want %q", response.Header().Get("Content-Type"), test.wantContentType)
			}
			if test.wantContentTypePart != "" && !strings.Contains(response.Header().Get("Content-Type"), test.wantContentTypePart) {
				t.Errorf("Content-Type = %q, want it to contain %q", response.Header().Get("Content-Type"), test.wantContentTypePart)
			}
			if test.wantCacheControl != "" && response.Header().Get("Cache-Control") != test.wantCacheControl {
				t.Errorf("Cache-Control = %q, want %q", response.Header().Get("Cache-Control"), test.wantCacheControl)
			}
			if method == http.MethodHead && response.Body.Len() != 0 {
				t.Errorf("HEAD body = %q, want empty", response.Body.String())
			}
		})
	}
}

func TestNewHandlerRequiresIndex(t *testing.T) {
	t.Parallel()

	_, err := NewHandler(fstest.MapFS{"main.js": {Data: []byte("missing index")}})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("error = %v, want fs.ErrNotExist", err)
	}
}
