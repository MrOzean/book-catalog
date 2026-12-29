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

func TestOPDSFacetsFilterByLibraryKind(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	database, err := sqlite.Open(filepath.Join(t.TempDir(), "facets.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer database.Close()
	if err := storage.MigrateCatalog(ctx, database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}

	libraryStore := NewLibraryStore(database)
	nowTime := time.Now().UTC()
	now := nowTime.Format(time.RFC3339Nano)
	for _, lib := range []catalog.Library{
		{ID: uuid.Must(uuid.NewV7()), Name: "Books", Kind: catalog.LibraryKindBooks, SourceType: catalog.SourceTypeFolder, RootPath: "/books", CreatedAt: nowTime, UpdatedAt: nowTime},
		{ID: uuid.Must(uuid.NewV7()), Name: "Comics", Kind: catalog.LibraryKindComics, SourceType: catalog.SourceTypeFolder, RootPath: "/comics", CreatedAt: nowTime, UpdatedAt: nowTime},
	} {
		if err := libraryStore.Create(ctx, lib); err != nil {
			t.Fatalf("Create(%s) error = %v", lib.Kind, err)
		}
	}

	store := NewPublicationStore(database)
	bookLib, comicLib := libIDByKind(t, store, "books"), libIDByKind(t, store, "comics")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := database.Writer().ExecContext(ctx, query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}

	seedPub := func(libID []byte, key, title, series, format string, authorID uuid.UUID, genre string) {
		pubID := uuid.Must(uuid.NewV7())
		exec(`INSERT INTO publications
			(id, library_id, source_item_key, title, sort_title, series_name, sort_series_name, available_format, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			encodeUUID(pubID), libID, key, title, title, series, series, format, now, now)
		exec(`INSERT INTO contributors (id, canonical_name, sort_name) VALUES (?, ?, ?)`,
			encodeUUID(authorID), title+" author", title+" author")
		exec(`INSERT INTO publication_contributors (publication_id, contributor_id, role) VALUES (?, ?, 'author')`,
			encodeUUID(pubID), encodeUUID(authorID))
		exec(`INSERT INTO publication_genres (publication_id, genre_id) VALUES (?, ?)`, encodeUUID(pubID), genre)
	}

	seedPub(encodeUUID(bookLib), "book-1", "Alpha", "Alpha Series", "fb2", uuid.Must(uuid.NewV7()), "sf_action")
	seedPub(encodeUUID(comicLib), "comic-1", "Batman", "Batman Series", "cbz", uuid.Must(uuid.NewV7()), "comics_genre")

	for _, kind := range []catalog.LibraryKind{"", catalog.LibraryKindBooks, catalog.LibraryKindComics} {
		authors, _, err := store.ListAuthorFacets(ctx, uuid.Nil, kind, 0, 10)
		if err != nil {
			t.Fatalf("ListAuthorFacets(%q) error = %v", kind, err)
		}
		series, _, err := store.ListSeriesFacets(ctx, uuid.Nil, kind, 0, 10)
		if err != nil {
			t.Fatalf("ListSeriesFacets(%q) error = %v", kind, err)
		}
		genres, _, err := store.ListGenreFacets(ctx, uuid.Nil, kind, 0, 10)
		if err != nil {
			t.Fatalf("ListGenreFacets(%q) error = %v", kind, err)
		}

		wantAuthors, wantSeries, wantGenres := 1, 1, 1
		if kind == "" {
			wantAuthors, wantSeries, wantGenres = 2, 2, 2
		} else {
			for _, a := range authors {
				if kind == catalog.LibraryKindBooks && a.Name == "Batman author" {
					t.Errorf("books authors содержат Batman author: %+v", authors)
				}
				if kind == catalog.LibraryKindComics && a.Name == "Alpha author" {
					t.Errorf("comics authors содержат Alpha author: %+v", authors)
				}
			}
		}
		if len(authors) != wantAuthors || len(series) != wantSeries || len(genres) != wantGenres {
			t.Errorf("kind=%q: authors=%d series=%d genres=%d, want %d/%d/%d",
				kind, len(authors), len(series), len(genres), wantAuthors, wantSeries, wantGenres)
		}
	}
}

func libIDByKind(t *testing.T, store *PublicationStore, kind string) uuid.UUID {
	t.Helper()
	var raw []byte
	if err := store.db.Reader().QueryRowContext(context.Background(),
		`SELECT id FROM libraries WHERE kind = ?`, kind).Scan(&raw); err != nil {
		t.Fatalf("query library id for %s: %v", kind, err)
	}
	id, err := decodeUUID(raw)
	if err != nil {
		t.Fatalf("decodeUUID: %v", err)
	}
	return id
}
