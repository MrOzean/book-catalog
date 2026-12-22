package catalogsqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/catalog/importing"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

// seriesFixture публикация одной серии для прямой записи через сессию импорта.
func seriesFixture(libraryID uuid.UUID, key, title, series, number string) catalog.Publication {
	return catalog.Publication{
		LibraryID:     libraryID,
		SourceItemKey: key,
		Title:         title,
		SeriesName:    series,
		SeriesNumber:  number,
		File: &catalog.MediaFile{
			Format: "fb2",
			Size:   1,
			Mtime:  time.Now().UTC(),
		},
	}
}

func setupSeriesTest(t *testing.T) (context.Context, *PublicationStore, *LibraryStore, catalog.Library) {
	t.Helper()

	ctx := context.Background()
	database, err := sqlite.Open(t.TempDir()+"/catalog.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}
	libraryStore := NewLibraryStore(database)
	publicationStore := NewPublicationStore(database)
	library := catalog.Library{
		ID:         uuid.Must(uuid.NewV7()),
		Name:       "Series",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   t.TempDir(),
		Enabled:    true,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}
	return ctx, publicationStore, libraryStore, library
}

func importSeriesFixtures(t *testing.T, ctx context.Context, store *PublicationStore, libraryID uuid.UUID, fixtures ...catalog.Publication) {
	t.Helper()

	session, err := store.BeginImport(ctx, libraryID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	for _, fixture := range fixtures {
		if err := session.AddPublication(ctx, fixture); err != nil {
			t.Fatalf("AddPublication(%s) error = %v", fixture.SourceItemKey, err)
		}
	}
	if err := session.Commit(ctx); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
}

// findPublicationByKey загружает публикацию библиотеки по SourceItemKey.
func findPublicationByKey(t *testing.T, ctx context.Context, importer *importing.Service, libraryID uuid.UUID, key string) catalog.Publication {
	t.Helper()

	publication, ok := publicationsByKey(listAllPublications(t, importer, libraryID))[key]
	if !ok {
		t.Fatalf("publication %q not found", key)
	}
	return publication
}

// newImportingServiceForTest собирает importing.Service поверх реальных сторов.
func newImportingServiceForTest(libraryStore *LibraryStore, publicationStore *PublicationStore) *importing.Service {
	return importing.NewService(libraryStore, publicationStore, importing.OSFolderScanner{}, nil, importing.OSINPXScanner{})
}

func TestNextInSeriesPicksClosestGreaterNumber(t *testing.T) {
	t.Parallel()

	ctx, publicationStore, libraryStore, library := setupSeriesTest(t)
	libraryID := library.ID
	importSeriesFixtures(t, ctx, publicationStore, libraryID,
		seriesFixture(libraryID, "vol1.fb2", "Том 1", "Манга", "1"),
		seriesFixture(libraryID, "vol3.fb2", "Том 3", "Манга", "3"),
		seriesFixture(libraryID, "vol10.fb2", "Том 10", "Манга", "10"),
		seriesFixture(libraryID, "vol25.fb2", "Том 2.5", "Манга", "2.5"),
		seriesFixture(libraryID, "volOther.fb2", "Чужая серия", "Другое", "2"),
	)
	importer := newImportingServiceForTest(libraryStore, publicationStore)

	first := findPublicationByKey(t, ctx, importer, libraryID, "vol1.fb2")
	next, err := importer.NextInSeries(ctx, first.ID)
	if err != nil {
		t.Fatalf("NextInSeries() error = %v", err)
	}
	if next.SeriesNumber != "2.5" {
		t.Errorf("next series number = %q, want %q (ближайший больший, не 3)", next.SeriesNumber, "2.5")
	}

	second := next
	next, err = importer.NextInSeries(ctx, second.ID)
	if err != nil {
		t.Fatalf("NextInSeries(2.5) error = %v", err)
	}
	if next.SeriesNumber != "3" {
		t.Errorf("next after 2.5 = %q, want %q", next.SeriesNumber, "3")
	}

	last, err := importer.NextInSeries(ctx, next.ID)
	if err != nil {
		t.Fatalf("NextInSeries(3) error = %v", err)
	}
	if last.SeriesNumber != "10" {
		t.Errorf("next after 3 = %q, want %q", last.SeriesNumber, "10")
	}
	if _, err := importer.NextInSeries(ctx, last.ID); !errors.Is(err, catalog.ErrNoNextInSeries) {
		t.Errorf("NextInSeries(10) error = %v, want ErrNoNextInSeries", err)
	}
}

func TestNextInSeriesWithoutNumberOrSeries(t *testing.T) {
	t.Parallel()

	ctx, publicationStore, libraryStore, library := setupSeriesTest(t)
	libraryID := library.ID
	importSeriesFixtures(t, ctx, publicationStore, libraryID,
		seriesFixture(libraryID, "nonum.fb2", "Без номера", "Манга", ""),
		seriesFixture(libraryID, "noseries.fb2", "Вне серии", "", ""),
	)
	importer := newImportingServiceForTest(libraryStore, publicationStore)

	withoutNumber := findPublicationByKey(t, ctx, importer, libraryID, "nonum.fb2")
	if _, err := importer.NextInSeries(ctx, withoutNumber.ID); !errors.Is(err, catalog.ErrNoNextInSeries) {
		t.Errorf("NextInSeries(без номера) error = %v, want ErrNoNextInSeries", err)
	}
	withoutSeries := findPublicationByKey(t, ctx, importer, libraryID, "noseries.fb2")
	if _, err := importer.NextInSeries(ctx, withoutSeries.ID); !errors.Is(err, catalog.ErrNoNextInSeries) {
		t.Errorf("NextInSeries(вне серии) error = %v, want ErrNoNextInSeries", err)
	}
	unknownID := uuid.Must(uuid.NewV7())
	if _, err := importer.NextInSeries(ctx, unknownID); !errors.Is(err, catalog.ErrPublicationNotFound) {
		t.Errorf("NextInSeries(неизвестный id) error = %v, want ErrPublicationNotFound", err)
	}
}
