package search

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

func TestComicSeriesIndexSearchIDsFilter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	libID := uuid.Must(uuid.NewV7())
	repo := &fakeComicSeriesRepo{series: []catalog.ComicSeries{
		{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Punisher One", SortName: "punisher one"},
		{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Punisher Two", SortName: "punisher two"},
		{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Spider-Man", SortName: "spider-man"},
	}}
	index, _, err := OpenComicSeriesIndex(filepath.Join(t.TempDir(), "comics.bleve"), repo)
	if err != nil {
		t.Fatal(err)
	}
	defer index.Close()
	if err := index.SyncLibrary(ctx, libID); err != nil {
		t.Fatal(err)
	}

	// Подмножество ID: total и hasMore учитывают фильтр ID.
	subset := []uuid.UUID{repo.series[0].ID, repo.series[1].ID, uuid.New()}
	ids, total, hasMore, err := index.Search(ctx, catalog.ComicSeriesQuery{IDs: subset, Page: 1, PageSize: 1})
	if err != nil || total != 2 || !hasMore || len(ids) != 1 {
		t.Fatalf("Search IDs subset page1 = ids=%v total=%d hasMore=%v err=%v", ids, total, hasMore, err)
	}
	ids2, total2, hasMore2, err := index.Search(ctx, catalog.ComicSeriesQuery{IDs: subset, Page: 2, PageSize: 1})
	if err != nil || total2 != 2 || hasMore2 || len(ids2) != 1 {
		t.Fatalf("Search IDs subset page2 = ids=%v total=%d hasMore=%v err=%v", ids2, total2, hasMore2, err)
	}
	if ids[0] == ids2[0] {
		t.Fatalf("pages returned same ID %s", ids[0])
	}

	// IDs + полнотекстовый запрос пересекаются (AND).
	ids, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{IDs: subset, Search: "Two"})
	if err != nil || total != 1 || len(ids) != 1 || ids[0] != repo.series[1].ID {
		t.Fatalf("Search IDs + text = ids=%v total=%d err=%v", ids, total, err)
	}

	// Пустой не-nil IDs — пустой результат без обращения к индексу.
	ids, total, hasMore, err = index.Search(ctx, catalog.ComicSeriesQuery{IDs: []uuid.UUID{}, Page: 3, PageSize: 10})
	if err != nil || total != 0 || hasMore || len(ids) != 0 {
		t.Fatalf("Search empty non-nil IDs = ids=%v total=%d hasMore=%v err=%v", ids, total, hasMore, err)
	}
}
