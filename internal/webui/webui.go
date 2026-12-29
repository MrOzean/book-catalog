// Package webui serves the production Angular build embedded in the Go binary.
package webui

import (
	"bytes"
	"embed"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// embeddedFiles contains the Angular browser build copied from web/dist by
// the web postbuild script. Keeping the copy below this package allows
// go:embed to work for standalone and cross-platform Go builds.
//
//go:embed all:dist
var embeddedFiles embed.FS

// hashedAsset matches Angular output names such as main-PHGFGEOF.js.
var hashedAsset = regexp.MustCompile(`-[A-Za-z0-9_-]{8,}\.[^/]+$`)

// Handler returns an HTTP handler for the embedded Angular application.
func Handler() (http.Handler, error) {
	files, err := fs.Sub(embeddedFiles, "dist")
	if err != nil {
		return nil, err
	}
	handler, err := NewHandler(files)
	if errors.Is(err, fs.ErrNotExist) {
		// Generated UI files are intentionally not committed. A source-only
		// checkout still runs the backend and Angular dev server normally.
		return sourceOnlyHandler{}, nil
	}
	return handler, err
}

// sourceOnlyHandler explains how to add the generated UI without preventing
// backend development from a clean checkout.
type sourceOnlyHandler struct{}

func (sourceOnlyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if isServerRoute(path.Clean("/" + r.URL.Path)) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, "Angular UI is not built; run `npm run build` in web or use the Angular dev server", http.StatusServiceUnavailable)
}

// NewHandler creates a static file and SPA fallback handler rooted at files.
// The filesystem must contain index.html.
func NewHandler(files fs.FS) (http.Handler, error) {
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		return nil, err
	}
	return &spaHandler{
		files:      files,
		index:      index,
		fileServer: http.FileServer(http.FS(files)),
	}, nil
}

type spaHandler struct {
	files      fs.FS
	index      []byte
	fileServer http.Handler
}

func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}

	cleanPath := path.Clean("/" + r.URL.Path)
	if isServerRoute(cleanPath) {
		http.NotFound(w, r)
		return
	}

	name := strings.TrimPrefix(cleanPath, "/")
	if name == "" || name == "index.html" {
		h.serveIndex(w, r)
		return
	}

	if info, err := fs.Stat(h.files, name); err == nil && info.Mode().IsRegular() {
		if hashedAsset.MatchString(name) {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		// Расширение .webmanifest не зарегистрировано в MIME-реестре Windows,
		// поэтому без явного типа manifest уходил бы как text/plain.
		if strings.HasSuffix(name, ".webmanifest") {
			w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
		}
		// На Windows .mjs в реестре ОС ассоциирован с text/plain: module worker
		// PDF.js (pdf.worker.min.mjs) браузер отклонит из-за MIME-типа.
		if strings.HasSuffix(name, ".mjs") {
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		h.fileServer.ServeHTTP(w, r)
		return
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		http.NotFound(w, r)
		return
	}

	// A missing file with an extension is an asset error, not an Angular
	// navigation. Extensionless paths are client-side routes and use index.html.
	if path.Ext(name) != "" {
		http.NotFound(w, r)
		return
	}
	h.serveIndex(w, r)
}

func (h *spaHandler) serveIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeContent(w, r, "index.html", time.Time{}, bytes.NewReader(h.index))
}

func isServerRoute(requestPath string) bool {
	for _, prefix := range []string{"/api", "/swagger", "/healthz", "/readyz", "/opds"} {
		if requestPath == prefix || strings.HasPrefix(requestPath, prefix+"/") {
			return true
		}
	}
	return false
}
