package opds

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

type kindTestStore struct {
	lastQuery     catalog.PublicationQuery
	lastFacetKind catalog.LibraryKind
	author        catalog.AuthorFacet
	series        catalog.SeriesFacet
	libraries     map[uuid.UUID]catalog.Library
}

func (s *kindTestStore) GetPublication(context.Context, uuid.UUID) (catalog.Publication, error) {
	return catalog.Publication{}, catalog.ErrPublicationNotFound
}

func (s *kindTestStore) ListPublications(_ context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	s.lastQuery = query
	return catalog.PublicationPage{Items: []catalog.Publication{}, PageSize: query.PageSize}, nil
}

func (s *kindTestStore) ListPublicationsByIDs(context.Context, []uuid.UUID) ([]catalog.Publication, error) {
	return nil, nil
}

func (s *kindTestStore) ListAuthorFacets(_ context.Context, _ uuid.UUID, kind catalog.LibraryKind, _, _ int) ([]catalog.AuthorFacet, bool, error) {
	s.lastFacetKind = kind
	return nil, false, nil
}

func (s *kindTestStore) GetAuthorFacet(context.Context, uuid.UUID) (catalog.AuthorFacet, error) {
	return s.author, nil
}

func (s *kindTestStore) ListSeriesFacets(_ context.Context, _ uuid.UUID, kind catalog.LibraryKind, _, _ int) ([]catalog.SeriesFacet, bool, error) {
	s.lastFacetKind = kind
	return nil, false, nil
}

func (s *kindTestStore) GetSeriesFacet(context.Context, string) (catalog.SeriesFacet, error) {
	return s.series, nil
}

func (s *kindTestStore) ListGenreFacets(_ context.Context, _ uuid.UUID, kind catalog.LibraryKind, _, _ int) ([]catalog.GenreFacet, bool, error) {
	s.lastFacetKind = kind
	return nil, false, nil
}

type kindTestLibraries struct {
	libraries map[uuid.UUID]catalog.Library
}

func (l kindTestLibraries) List(context.Context) ([]catalog.Library, error) { return nil, nil }

func (l kindTestLibraries) Get(_ context.Context, id uuid.UUID) (catalog.Library, error) {
	return l.libraries[id], nil
}

type kindTestSearch struct {
	store *kindTestStore
}

func (s kindTestSearch) Search(ctx context.Context, query catalog.PublicationQuery) (catalog.PublicationPage, error) {
	return s.store.ListPublications(ctx, query)
}

func TestOPDSBookFeedsDefaultKindAndComicBranch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	comicLibID := uuid.Must(uuid.NewV7())
	bookLibID := uuid.Must(uuid.NewV7())
	store := &kindTestStore{
		author: catalog.AuthorFacet{ID: uuid.Must(uuid.NewV7()), SortName: "абнетт"},
		series: catalog.SeriesFacet{SortName: "ересь"},
	}
	libraries := map[uuid.UUID]catalog.Library{
		bookLibID:  {ID: bookLibID, Kind: catalog.LibraryKindBooks},
		comicLibID: {ID: comicLibID, Kind: catalog.LibraryKindComics},
	}
	service := NewService(kindTestLibraries{libraries: libraries}, store, kindTestSearch{store}, nil, Options{})

	bookRequest := Request{BaseURL: "http://example.test"}
	bookChecks := []struct {
		name string
		run  func() error
	}{
		{"new", func() error { _, err := service.NewFeed(ctx, bookRequest); return err }},
		{"titles", func() error { _, err := service.TitlesFeed(ctx, bookRequest); return err }},
		{"author", func() error { _, err := service.AuthorFeed(ctx, store.author.ID, bookRequest); return err }},
		{"series", func() error {
			_, err := service.SeriesFeed(ctx, EncodeSeriesKey(store.series.SortName), bookRequest)
			return err
		}},
		{"genre", func() error { _, err := service.GenreFeed(ctx, "sf_action", bookRequest); return err }},
		{"search", func() error {
			_, err := service.Search(ctx, SearchQuery{Q: "хорус"}, bookRequest)
			return err
		}},
	}
	for _, check := range bookChecks {
		store.lastQuery = catalog.PublicationQuery{}
		if err := check.run(); err != nil {
			t.Fatalf("%s: error = %v", check.name, err)
		}
		if store.lastQuery.Kind != catalog.LibraryKindBooks {
			t.Errorf("%s: query.Kind = %q, want books", check.name, store.lastQuery.Kind)
		}
	}

	// Навигационные фасеты авторов/серий/жанров тоже ограничены kind=books.
	if _, err := service.Authors(ctx, bookRequest); err != nil || store.lastFacetKind != catalog.LibraryKindBooks {
		t.Errorf("Authors kind = %q (err=%v), want books", store.lastFacetKind, err)
	}
	if _, err := service.Series(ctx, bookRequest); err != nil || store.lastFacetKind != catalog.LibraryKindBooks {
		t.Errorf("Series kind = %q (err=%v), want books", store.lastFacetKind, err)
	}
	if _, err := service.Genres(ctx, bookRequest); err != nil || store.lastFacetKind != catalog.LibraryKindBooks {
		t.Errorf("Genres kind = %q (err=%v), want books", store.lastFacetKind, err)
	}

	// Комиксная ветка передаёт kind=comics (и фасетам, и в выдачу).
	comicRequest := Request{BaseURL: "http://example.test", Kind: catalog.LibraryKindComics}
	if _, err := service.NewFeed(ctx, comicRequest); err != nil || store.lastQuery.Kind != catalog.LibraryKindComics {
		t.Errorf("comic NewFeed Kind = %q (err=%v), want comics", store.lastQuery.Kind, err)
	}
	if _, err := service.TitlesFeed(ctx, comicRequest); err != nil || store.lastQuery.Kind != catalog.LibraryKindComics {
		t.Errorf("comic TitlesFeed Kind = %q (err=%v), want comics", store.lastQuery.Kind, err)
	}

	// Фид конкретной библиотеки берёт тип самой библиотеки.
	if _, err := service.LibraryFeed(ctx, comicLibID, bookRequest); err != nil || store.lastQuery.Kind != catalog.LibraryKindComics {
		t.Errorf("comic LibraryFeed Kind = %q (err=%v), want comics", store.lastQuery.Kind, err)
	}
	if _, err := service.LibraryFeed(ctx, bookLibID, bookRequest); err != nil || store.lastQuery.Kind != catalog.LibraryKindBooks {
		t.Errorf("book LibraryFeed Kind = %q (err=%v), want books", store.lastQuery.Kind, err)
	}
}
