package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/content"
	"bookcatalog/internal/users"
)

type fakeComicService struct {
	seriesPage       catalog.ComicSeriesPage
	detail           catalog.ComicSeriesDetail
	manifest         catalog.ComicManifest
	lastSeriesQuery  *catalog.ComicSeriesQuery
	listSeriesByIDs  func(ids []uuid.UUID) ([]catalog.ComicSeries, error)
	listSeriesIssues func(seriesID uuid.UUID) ([]catalog.Publication, error)
}

func (f fakeComicService) ListSeries(_ context.Context, q catalog.ComicSeriesQuery) (catalog.ComicSeriesPage, error) {
	if f.lastSeriesQuery != nil {
		*f.lastSeriesQuery = q
	}
	return f.seriesPage, nil
}
func (f fakeComicService) GetSeries(_ context.Context, _, _ uuid.UUID) (catalog.ComicSeriesDetail, error) {
	return f.detail, nil
}
func (f fakeComicService) GetManifest(_ context.Context, _, _ uuid.UUID) (catalog.ComicManifest, error) {
	return f.manifest, nil
}
func (f fakeComicService) ListPublishers(_ context.Context, _ uuid.UUID) ([]catalog.ComicPublisherFacet, error) {
	return []catalog.ComicPublisherFacet{{Name: "Marvel", SeriesCount: 1, IssuesCount: 1}}, nil
}
func (f fakeComicService) ListFolders(_ context.Context, q catalog.ComicFolderQuery) (catalog.ComicFolderPage, error) {
	return catalog.ComicFolderPage{
		Parent:  q.Parent,
		Folders: []catalog.ComicFolderItem{},
		Series:  f.seriesPage,
	}, nil
}
func (f fakeComicService) ListFilterValues(_ context.Context, _ catalog.FilterValueQuery) (catalog.FilterValuePage, error) {
	return catalog.FilterValuePage{}, nil
}
func (f fakeComicService) SearchIssues(_ context.Context, _ catalog.PublicationQuery) (catalog.PublicationPage, error) {
	return catalog.PublicationPage{}, nil
}
func (f fakeComicService) ListSeriesByIDs(_ context.Context, ids []uuid.UUID) ([]catalog.ComicSeries, error) {
	if f.listSeriesByIDs != nil {
		return f.listSeriesByIDs(ids)
	}
	return []catalog.ComicSeries{}, nil
}
func (f fakeComicService) ListSeriesIssues(_ context.Context, seriesID uuid.UUID) ([]catalog.Publication, error) {
	if f.listSeriesIssues != nil {
		return f.listSeriesIssues(seriesID)
	}
	return []catalog.Publication{}, nil
}

type fakeComicPages struct {
	data []byte
}

func (f fakeComicPages) ReadComicPage(_ context.Context, _ uuid.UUID, page int) ([]byte, string, catalog.ComicPage, error) {
	return f.data, "image/jpeg", catalog.ComicPage{Index: page, Name: "1.jpg"}, nil
}

func TestComicHTTPEndpoints(t *testing.T) {
	seriesID := uuid.Must(uuid.NewV7())
	fileID := uuid.Must(uuid.NewV7())
	service := fakeComicService{
		seriesPage: catalog.ComicSeriesPage{
			Items:    []catalog.ComicSeries{{ID: seriesID, Name: "Punisher"}},
			Page:     1,
			PageSize: 50,
			Total:    1,
		},
		detail: catalog.ComicSeriesDetail{
			Series:  catalog.ComicSeries{ID: seriesID, Name: "Punisher"},
			Issues:  []catalog.ComicSeriesIssue{},
			Volumes: []string{"2"},
		},
		manifest: catalog.ComicManifest{
			FileID:    fileID,
			Title:     "Punisher #1",
			Pages:     []catalog.ComicPage{{Index: 0, Name: "1.jpg", Width: 100, Height: 200}},
			IssueKind: catalog.ComicIssueRegular,
		},
	}
	handler := New(testLogger(), Dependencies{
		Comics:     service,
		ComicPages: fakeComicPages{data: []byte("jpeg-bytes")},
		Users:      &users.Service{},
	}).Handler()

	for _, url := range []string{
		"/api/v1/comics/series",
		"/api/v1/comics/series/detail?seriesId=" + seriesID.String(),
		"/api/v1/comics/manifest?fileId=" + fileID.String(),
		"/api/v1/comics/publishers",
		"/api/v1/comics/folders?libraryId=" + uuid.NewString() + "&parent=DC",
	} {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, body = %s", url, rec.Code, rec.Body.String())
		}
		var decoded map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/comics/page?fileId="+fileID.String()+"&page=0", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Body.String() != "jpeg-bytes" {
		t.Fatalf("page response: status=%d type=%s body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	badReq := httptest.NewRequest(http.MethodGet, "/api/v1/comics/page?fileId="+fileID.String()+"&page=-1", nil)
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("negative page status = %d, want 400", badRec.Code)
	}
}

type stubComicFileRepo struct {
	file      catalog.MediaFile
	libraryID uuid.UUID
}

func (s stubComicFileRepo) GetMediaFile(_ context.Context, _ uuid.UUID) (catalog.MediaFile, uuid.UUID, error) {
	return s.file, s.libraryID, nil
}
func (s stubComicFileRepo) GetFileOrigin(_ context.Context, _ uuid.UUID) (catalog.FileOrigin, error) {
	return catalog.FileOrigin{}, nil
}

type stubComicLibRepo struct{ library catalog.Library }

func (s stubComicLibRepo) Get(_ context.Context, _ uuid.UUID) (catalog.Library, error) {
	return s.library, nil
}

func TestDownloadComicAsCBZ(t *testing.T) {
	root := t.TempDir()
	fixture, err := os.ReadFile("../catalog/comics/testdata/sample.cb7")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Issue.cb7"), fixture, 0o644); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(filepath.Join(root, "Issue.cb7"))
	fileID := uuid.Must(uuid.NewV7())
	libID := uuid.Must(uuid.NewV7())
	contentSvc := content.NewService(
		stubComicFileRepo{file: catalog.MediaFile{
			ID: fileID, RelativePath: "Issue.cb7", Format: "cb7", Size: info.Size(), Mtime: info.ModTime().UTC(),
		}, libraryID: libID},
		stubComicLibRepo{library: catalog.Library{ID: libID, RootPath: root}},
	)
	t.Cleanup(func() { _ = contentSvc.Close() })
	contentSvc.SetComicPreparer(content.NewComicPreparer(t.TempDir(), 0, comics.DefaultLimits(), nil))

	handler := New(testLogger(), Dependencies{Content: contentSvc}).Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/publications/file?fileId="+fileID.String()+"&convert=cbz", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/vnd.comicbook+zip" {
		t.Fatalf("Content-Type = %s", rec.Header().Get("Content-Type"))
	}
	if rec.Header().Get("X-Content-Hash") != "" {
		t.Fatal("converted CBZ must not carry original X-Content-Hash")
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("response is not ZIP: %v", err)
	}
	if len(zr.File) != 4 {
		t.Fatalf("CBZ entries = %d, want 4", len(zr.File))
	}
}
