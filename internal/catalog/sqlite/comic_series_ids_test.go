package catalogsqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

func TestListComicSeriesByQueryIDs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "catalog.sqlite"), 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := storage.MigrateCatalog(ctx, db); err != nil {
		t.Fatal(err)
	}
	libraryStore := NewLibraryStore(db)
	pubStore := NewPublicationStore(db)
	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	lib := catalog.Library{
		ID: libraryID, Name: "Comics", Kind: catalog.LibraryKindComics,
		SourceType: catalog.SourceTypeFolder, RootPath: t.TempDir(),
		ParserProfile: catalog.ParserProfileComic, Enabled: true,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := libraryStore.Create(ctx, lib); err != nil {
		t.Fatal(err)
	}

	ids := []uuid.UUID{uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())}
	for i, id := range ids {
		deleted := 0
		if i == 2 {
			deleted = 1
		}
		if _, err := db.Writer().ExecContext(ctx, `
			INSERT INTO comic_series (
				id, library_id, source_key, name, sort_name, deleted, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, encodeUUID(id), encodeUUID(libraryID), "src-"+id.String(), id.String()[:8], id.String()[:8], deleted,
			now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)); err != nil {
			t.Fatalf("insert comic_series %d: %v", i, err)
		}
	}

	// nil IDs — фильтр выключен (только активные, удалённая скрыта).
	page, err := pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{libraryID}})
	if err != nil || page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("IDs=nil page = total=%d len=%d err=%v, want 2", page.Total, len(page.Items), err)
	}
	// Пустой не-nil IDs — пустой результат с сохранением пагинации.
	emptyIDs := make([]uuid.UUID, 0)
	page, err = pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libraryID}, IDs: emptyIDs, Page: 2, PageSize: 7,
	})
	if err != nil || page.Total != 0 || len(page.Items) != 0 || page.Items == nil || page.HasMore || page.Page != 2 || page.PageSize != 7 {
		t.Fatalf("IDs=[] page = %+v err=%v, want empty total 0 with page 2 size 7", page, err)
	}
	// Подмножество активных ID + несуществующий ID.
	missingID := uuid.Must(uuid.NewV7())
	page, err = pubStore.ListComicSeries(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libraryID}, IDs: []uuid.UUID{ids[1], missingID},
	})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != ids[1] {
		t.Fatalf("IDs subset page = %+v err=%v, want only ids[1]", page, err)
	}
}
