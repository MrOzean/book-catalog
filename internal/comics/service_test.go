package comics

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	catalogcomics "bookcatalog/internal/catalog/comics"
	"bookcatalog/internal/reading"
)

type fakeComicRepo struct {
	series catalog.ComicSeries
	issues []catalog.Publication
}

func (f fakeComicRepo) ListPublicationsByIDs(_ context.Context, ids []uuid.UUID) ([]catalog.Publication, error) {
	for _, issue := range f.issues {
		if issue.ID == ids[0] {
			return []catalog.Publication{issue}, nil
		}
	}
	return nil, nil
}
func (f fakeComicRepo) ListComicSeries(_ context.Context, _ catalog.ComicSeriesQuery) (catalog.ComicSeriesPage, error) {
	return catalog.ComicSeriesPage{Items: []catalog.ComicSeries{f.series}, Total: 1}, nil
}
func (f fakeComicRepo) ListComicSeriesByIDs(_ context.Context, ids []uuid.UUID) ([]catalog.ComicSeries, error) {
	if len(ids) == 0 || f.series.ID == uuid.Nil {
		return nil, nil
	}
	return []catalog.ComicSeries{f.series}, nil
}
func (f fakeComicRepo) GetComicSeries(_ context.Context, _ uuid.UUID) (catalog.ComicSeries, error) {
	return f.series, nil
}
func (f fakeComicRepo) ListComicSeriesIssues(_ context.Context, _ uuid.UUID) ([]catalog.Publication, error) {
	return f.issues, nil
}
func (f fakeComicRepo) ListComicPublishers(_ context.Context, _ uuid.UUID) ([]catalog.ComicPublisherFacet, error) {
	return []catalog.ComicPublisherFacet{{Name: "Marvel", SeriesCount: 1, IssuesCount: 4}}, nil
}
func (f fakeComicRepo) ListComicLibraryFolderSummaries(_ context.Context) ([]catalog.ComicLibraryFolderSummary, error) {
	return []catalog.ComicLibraryFolderSummary{{
		LibraryID: f.series.LibraryID, Name: "Comics", SeriesCount: 1, FolderCount: 1,
	}}, nil
}
func (f fakeComicRepo) ListComicFolders(_ context.Context, _ uuid.UUID, parent string) ([]catalog.ComicFolderItem, error) {
	return []catalog.ComicFolderItem{{Path: parent + "/DC", Name: "DC", SeriesCount: 1, IssuesCount: 1}}, nil
}

type fakePageIndex struct {
	index *catalogcomics.PageIndex
	pubID uuid.UUID
}

func (f fakePageIndex) GetComicIndex(_ context.Context, _ uuid.UUID) (*catalogcomics.PageIndex, catalog.MediaFile, uuid.UUID, error) {
	return f.index, catalog.MediaFile{PublicationID: f.pubID}, uuid.Nil, nil
}

type fakeProgress struct {
	read     map[uuid.UUID]struct{}
	fraction map[uuid.UUID]reading.Progress
}

func (f fakeProgress) LastProgressByPublications(_ context.Context, _ uuid.UUID, _ []uuid.UUID) (map[uuid.UUID]reading.Progress, error) {
	return f.fraction, nil
}
func (f fakeProgress) ReadSet(_ context.Context, _ uuid.UUID) (map[uuid.UUID]struct{}, error) {
	return f.read, nil
}

func TestServiceSeriesDetailAndManifest(t *testing.T) {
	seriesID := uuid.Must(uuid.NewV7())
	libID := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())
	mkIssue := func(num string, sortVal float64, special bool) catalog.Publication {
		fileID := uuid.Must(uuid.NewV7())
		return catalog.Publication{
			ID:    uuid.Must(uuid.NewV7()),
			Title: "Series #" + num,
			File:  &catalog.MediaFile{ID: fileID, Format: "cbz"},
			Comic: &catalog.ComicMetadata{SeriesID: &seriesID, Number: num, NumberSort: &sortVal, IsSpecial: special, PageCount: 10, ComicInfoJSON: `{}`},
		}
	}
	i1 := mkIssue("21", 21, false)
	i1.File.Format = "cbr"
	i2 := mkIssue("22", 22, false)
	i4 := mkIssue("24", 24, false)
	i4.File.Size = 500 * 1024 * 1024
	i5 := mkIssue("SP1", 0, true)

	progress := fakeProgress{
		read: map[uuid.UUID]struct{}{i1.ID: {}, i2.ID: {}},
		fraction: map[uuid.UUID]reading.Progress{
			i4.ID: {Fraction: 0.4},
		},
	}
	service := NewService(
		fakeComicRepo{series: catalog.ComicSeries{ID: seriesID, LibraryID: libID, Name: "Series"}, issues: []catalog.Publication{i1, i2, i4, i5}},
		fakePageIndex{
			index: &catalogcomics.PageIndex{Pages: []catalog.ComicPage{{Index: 0, Name: "1.jpg"}, {Index: 1, Name: "2.jpg"}}},
			pubID: i2.ID,
		},
		progress,
	)

	detail, err := service.GetSeries(context.Background(), seriesID, userID)
	if err != nil {
		t.Fatal(err)
	}
	// Open mode: userID == uuid.Nil — прогресс серии и следующий непрочитанный
	// выпуск обязаны читаться под Nil UUID (статусы/прогресс пишутся под ним же).
	openDetail, err := service.GetSeries(context.Background(), seriesID, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	if openDetail.ReadPages != detail.ReadPages || openDetail.NextUnreadID == nil ||
		detail.NextUnreadID == nil || *openDetail.NextUnreadID != *detail.NextUnreadID {
		t.Fatalf("open mode detail progress mismatch: got %d/%v, want %d/%v",
			openDetail.ReadPages, openDetail.NextUnreadID, detail.ReadPages, detail.NextUnreadID)
	}
	if len(detail.MissingIssues) != 1 || detail.MissingIssues[0] != "23" {
		t.Fatalf("MissingIssues = %v, want [23]", detail.MissingIssues)
	}
	// Два прочитанных выпуска по 10 страниц + частичные 40% десятистраничного выпуска.
	if detail.ReadPages != 24 || detail.TotalPages != 40 {
		t.Fatalf("pages = %d/%d, want 24/40", detail.ReadPages, detail.TotalPages)
	}
	if detail.NextUnreadID == nil || *detail.NextUnreadID != i4.File.ID {
		t.Fatalf("NextUnreadID = %v, want %v", detail.NextUnreadID, i4.File.ID)
	}

	manifest, err := service.GetManifest(context.Background(), i2.File.ID, userID)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.PreviousFileID == nil || *manifest.PreviousFileID != i1.File.ID ||
		manifest.NextFileID == nil || *manifest.NextFileID != i4.File.ID ||
		manifest.NextUnreadFileID == nil || *manifest.NextUnreadFileID != i4.File.ID {
		t.Fatalf("unexpected neighbours: %+v", manifest)
	}
	if manifest.PreviousFileFormat != "cbr" || manifest.NextFileFormat != "cbz" {
		t.Fatalf("neighbour formats = %q/%q, want cbr/cbz", manifest.PreviousFileFormat, manifest.NextFileFormat)
	}
	if manifest.NextFileSize == nil || *manifest.NextFileSize != i4.File.Size {
		t.Fatalf("NextFileSize = %v, want %d", manifest.NextFileSize, i4.File.Size)
	}
	if manifest.NextUnreadFileSize == nil || *manifest.NextUnreadFileSize != i4.File.Size {
		t.Fatalf("NextUnreadFileSize = %v, want %d", manifest.NextUnreadFileSize, i4.File.Size)
	}
	if len(manifest.Pages) != 2 {
		t.Fatalf("pages = %d, want 2", len(manifest.Pages))
	}
}

type fakeSeriesSearch struct {
	ids   []uuid.UUID
	total int
}

func (f fakeSeriesSearch) Search(_ context.Context, _ catalog.ComicSeriesQuery) ([]uuid.UUID, int, bool, error) {
	return f.ids, f.total, false, nil
}

func (f fakeSeriesSearch) ListFilterValues(_ context.Context, _ catalog.FilterValueQuery) (catalog.FilterValuePage, error) {
	return catalog.FilterValuePage{}, nil
}

func TestListSeriesUsesBleveForTextSearch(t *testing.T) {
	seriesID := uuid.Must(uuid.NewV7())
	coverID := uuid.Must(uuid.NewV7())
	repo := fakeComicRepo{series: catalog.ComicSeries{
		ID: seriesID, Name: "Berserk", CoverFileID: &coverID,
	}}
	service := NewService(repo, nil, nil)
	service.SetSeriesSearch(fakeSeriesSearch{ids: []uuid.UUID{seriesID}, total: 1})

	page, err := service.ListSeries(context.Background(), catalog.ComicSeriesQuery{Search: "bers", PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != seriesID || page.Total != 1 {
		t.Fatalf("unexpected Bleve series page: %+v", page)
	}
}

func TestListFolders(t *testing.T) {
	libID := uuid.Must(uuid.NewV7())
	service := NewService(fakeComicRepo{
		series: catalog.ComicSeries{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Batman", FolderPath: "DC/Batman"},
	}, nil, nil)

	root, err := service.ListFolders(context.Background(), catalog.ComicFolderQuery{})
	if err != nil || len(root.Libraries) != 1 || root.Libraries[0].LibraryID != libID {
		t.Fatalf("ListFolders(root) = %+v, %v", root, err)
	}
	page, err := service.ListFolders(context.Background(), catalog.ComicFolderQuery{
		LibraryID: libID,
		Parent:    "DC\\",
	})
	if err != nil {
		t.Fatal(err)
	}
	if page.Parent != "DC" || len(page.Folders) != 1 || page.Folders[0].Name != "DC" {
		t.Fatalf("ListFolders(DC) = %+v", page)
	}
	if _, err := service.ListFolders(context.Background(), catalog.ComicFolderQuery{
		LibraryID: libID, Parent: "../outside",
	}); err == nil {
		t.Fatal("ListFolders(../outside) should fail validation")
	}
}

func TestFindMissingIssues(t *testing.T) {
	if got := findMissingIssues([]float64{21, 22, 24}, 0); len(got) != 1 || got[0] != "23" {
		t.Fatalf("internal gaps = %v, want [23]", got)
	}
	if got := findMissingIssues([]float64{2, 4}, 4); len(got) != 2 || got[0] != "1" || got[1] != "3" {
		t.Fatalf("count-based gaps = %v, want [1 3]", got)
	}
	if got := findMissingIssues([]float64{25.5, 26}, 0); len(got) != 0 {
		t.Fatalf("fractional issues = %v, want []", got)
	}
}
