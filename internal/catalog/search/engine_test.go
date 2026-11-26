package search

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

func TestEngineIndexesAndSearchesByMetadataLanguage(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "search.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	russianPublication := testPublication(libraryID, "Возвышение Хоруса", "Дэн Абнетт", "ru", "fb2", now)
	englishPublication := testPublication(libraryID, "Horus Rising", "Dan Abnett", "en", "epub", now.Add(time.Second))
	unknownLanguagePublication := testPublication(libraryID, "Café noir", "Unknown Author", "", "fb2", now.Add(2*time.Second))
	publications := []catalog.Publication{russianPublication, englishPublication, unknownLanguagePublication}

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range publications {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	queries := []struct {
		name    string
		query   catalog.PublicationQuery
		wantIDs []uuid.UUID
	}{
		{
			name:    "Russian title",
			query:   catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "Хоруса", Sort: catalog.PublicationSortID, PageSize: 10},
			wantIDs: []uuid.UUID{russianPublication.ID},
		},
		{
			name:    "Russian author",
			query:   catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "Абнетт", Sort: catalog.PublicationSortID, PageSize: 10},
			wantIDs: []uuid.UUID{russianPublication.ID},
		},
		{
			name:    "English title",
			query:   catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "Horus", Sort: catalog.PublicationSortID, PageSize: 10},
			wantIDs: []uuid.UUID{englishPublication.ID},
		},
		{
			name:    "unknown language uses generic fields",
			query:   catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "noir", Sort: catalog.PublicationSortID, PageSize: 10},
			wantIDs: []uuid.UUID{unknownLanguagePublication.ID},
		},
		{
			name:    "format filter",
			query:   catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Formats: []string{"fb2"}, Sort: catalog.PublicationSortID, PageSize: 10},
			wantIDs: []uuid.UUID{russianPublication.ID, unknownLanguagePublication.ID},
		},
		{
			name:    "language filter",
			query:   catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Languages: []string{"en"}, Sort: catalog.PublicationSortID, PageSize: 10},
			wantIDs: []uuid.UUID{englishPublication.ID},
		},
	}

	for _, test := range queries {
		t.Run(test.name, func(t *testing.T) {
			query := test.query
			if err := catalog.NormalizePublicationQuery(&query); err != nil {
				t.Fatalf("NormalizePublicationQuery() error = %v", err)
			}
			ids, _, err := engine.Search(ctx, query)
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			assertUUIDSet(t, ids, test.wantIDs)
		})
	}
}

func TestEngineAppliesPublicationMetadataFilters(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "filters.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	russian := catalog.Publication{
		ID:           uuid.Must(uuid.NewV7()),
		LibraryID:    libraryID,
		Title:        "Возвышение Хоруса",
		SortTitle:    "возвышение хоруса",
		Language:     "ru",
		Year:         2006,
		Rating:       8,
		ISBN:         "978-5-17-012345-6",
		SeriesName:   "Ересь Хоруса",
		SeriesNumber: "1",
		Genres:       []string{"sf_action"},
		Keywords:     []string{"heresy"},
		CreatedAt:    now,
		UpdatedAt:    now,
		Authors:      []catalog.Contributor{{Name: "Дэн Абнетт", Role: "author"}},
		File:         &catalog.MediaFile{ID: uuid.Must(uuid.NewV7()), Format: "fb2", Availability: "available"},
	}
	english := russian
	english.ID = uuid.Must(uuid.NewV7())
	english.Title = "Horus Rising"
	english.SortTitle = "horus rising"
	english.Language = "en"
	english.Rating = 4
	english.ISBN = "9781234567890"
	english.SeriesName = "Horus Heresy"
	english.Keywords = []string{"imperium"}
	english.Authors = []catalog.Contributor{{Name: "Dan Abnett", Role: "author"}}
	english.File = &catalog.MediaFile{ID: uuid.Must(uuid.NewV7()), Format: "epub", Availability: "missing"}

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range []catalog.Publication{russian, english} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	queries := []struct {
		name    string
		query   catalog.PublicationQuery
		wantIDs []uuid.UUID
	}{
		{name: "author", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Authors: []string{"Дэн Абнетт"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "author lower", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Authors: []string{"dan abnett"}, PageSize: 10}, wantIDs: []uuid.UUID{english.ID}},
		{name: "author prefix", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Authors: []string{"дэн"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "author single letter", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Authors: []string{"д"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "author surname substring", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Authors: []string{"abnett"}, PageSize: 10}, wantIDs: []uuid.UUID{english.ID}},
		{name: "series", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Series: []string{"ересь хоруса"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "series prefix", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Series: []string{"ересь"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "genre", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Genres: []string{"sf_action"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID, english.ID}},
		{name: "genre prefix", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Genres: []string{"sf"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID, english.ID}},
		{name: "keyword", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Keywords: []string{"heresy"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "keyword prefix", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Keywords: []string{"her"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "isbn", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, ISBNs: []string{"978-5-17-012345-6"}, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "year", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Year: 2006, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID, english.ID}},
		{name: "rating", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Rating: 8, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "ratingMin", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, RatingMin: 4, PageSize: 10}, wantIDs: []uuid.UUID{russian.ID, english.ID}},
		{name: "availability available", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Availability: "available", PageSize: 10}, wantIDs: []uuid.UUID{russian.ID}},
		{name: "availability missing", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Availability: "missing", PageSize: 10}, wantIDs: []uuid.UUID{english.ID}},
	}

	for _, test := range queries {
		t.Run(test.name, func(t *testing.T) {
			query := test.query
			query.Sort = catalog.PublicationSortID
			query.Order = catalog.SortOrderAscending
			if err := catalog.NormalizePublicationQuery(&query); err != nil {
				t.Fatalf("NormalizePublicationQuery() error = %v", err)
			}
			ids, _, err := engine.Search(ctx, query)
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			assertUUIDSet(t, ids, test.wantIDs)
		})
	}

	filterQueries := []struct {
		name      string
		query     catalog.FilterValueQuery
		wantItems []string
	}{
		{
			name:      "authors",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueAuthors, LibraryID: libraryID, Search: "дэн", Limit: 10},
			wantItems: []string{"Дэн Абнетт"},
		},
		{
			name:      "authors by surname substring",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueAuthors, LibraryID: libraryID, Search: "абнетт", Limit: 10},
			wantItems: []string{"Дэн Абнетт"},
		},
		{
			name:      "authors by prefix",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueAuthors, LibraryID: libraryID, Search: "дэн", Match: catalog.FilterValueMatchPrefix, Limit: 10},
			wantItems: []string{"Дэн Абнетт"},
		},
		{
			name:      "authors prefix matches inner word start",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueAuthors, LibraryID: libraryID, Search: "абнетт", Match: catalog.FilterValueMatchPrefix, Limit: 10},
			wantItems: []string{"Дэн Абнетт"},
		},
		{
			name:      "authors prefix rejects word middle",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueAuthors, LibraryID: libraryID, Search: "бнетт", Match: catalog.FilterValueMatchPrefix, Limit: 10},
			wantItems: []string{},
		},
		{
			name:      "series",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueSeries, LibraryID: libraryID, Search: "horus", Limit: 10},
			wantItems: []string{"Horus Heresy"},
		},
		{
			name:      "genres",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueGenres, LibraryID: libraryID, Search: "sf", Limit: 10},
			wantItems: []string{"sf_action"},
		},
		{
			name:      "keywords",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueKeywords, LibraryID: libraryID, Search: "her", Limit: 10},
			wantItems: []string{"heresy"},
		},
		{
			name:      "formats",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueFormats, LibraryID: libraryID, Limit: 10},
			wantItems: []string{"epub", "fb2"},
		},
		{
			name:      "languages",
			query:     catalog.FilterValueQuery{Field: catalog.FilterValueLanguages, LibraryID: libraryID, Limit: 10},
			wantItems: []string{"en", "ru"},
		},
	}
	for _, filterTest := range filterQueries {
		t.Run(filterTest.name+" filter values", func(t *testing.T) {
			query := filterTest.query
			if err := catalog.NormalizeFilterValueQuery(&query); err != nil {
				t.Fatalf("NormalizeFilterValueQuery() error = %v", err)
			}
			values, err := engine.FilterValues(ctx, query)
			if err != nil {
				t.Fatalf("FilterValues() error = %v", err)
			}
			assertStringSet(t, values.Items, filterTest.wantItems)
		})
	}
}

func TestEngineSupportsRequestedLanguages(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "languages.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	ukrainian := testPublication(libraryID, "Тіні забутих предків", "Український Автор", "uk", "fb2", now)
	belarusian := testPublication(libraryID, "Каласы пад сярпом тваім", "Беларускі Аўтар", "be", "fb2", now.Add(time.Second))
	kazakh := testPublication(libraryID, "Абай жолы", "Қазақ Авторы", "kk", "fb2", now.Add(2*time.Second))
	german := testPublication(libraryID, "Der Zauberberg", "Deutscher Autor", "de", "epub", now.Add(3*time.Second))
	spanish := testPublication(libraryID, "La sombra del viento", "Autor Español", "es", "epub", now.Add(4*time.Second))
	chinese := testPublication(libraryID, "三体", "刘慈欣", "zh", "epub", now.Add(5*time.Second))
	korean := testPublication(libraryID, "채식주의자", "한강", "ko", "epub", now.Add(6*time.Second))
	japanese := testPublication(libraryID, "コンビニ人間", "村田沙耶香", "ja", "epub", now.Add(7*time.Second))
	publications := []catalog.Publication{ukrainian, belarusian, kazakh, german, spanish, chinese, korean, japanese}

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range publications {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	queries := []struct {
		name    string
		query   catalog.PublicationQuery
		wantIDs []uuid.UUID
	}{
		{name: "Ukrainian", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "забутих", PageSize: 10}, wantIDs: []uuid.UUID{ukrainian.ID}},
		{name: "Belarusian", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "Каласы", PageSize: 10}, wantIDs: []uuid.UUID{belarusian.ID}},
		{name: "Kazakh", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "Абай", PageSize: 10}, wantIDs: []uuid.UUID{kazakh.ID}},
		{name: "German", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "Zauberberg", PageSize: 10}, wantIDs: []uuid.UUID{german.ID}},
		{name: "Spanish", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "viento", PageSize: 10}, wantIDs: []uuid.UUID{spanish.ID}},
		{name: "Chinese", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "三体", PageSize: 10}, wantIDs: []uuid.UUID{chinese.ID}},
		{name: "Korean", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "채식주의자", PageSize: 10}, wantIDs: []uuid.UUID{korean.ID}},
		{name: "Japanese", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "コンビニ", PageSize: 10}, wantIDs: []uuid.UUID{japanese.ID}},
		{name: "Ukrainian language filter", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Languages: []string{"uk"}, PageSize: 10}, wantIDs: []uuid.UUID{ukrainian.ID}},
		{name: "Chinese language filter", query: catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Languages: []string{"zh"}, PageSize: 10}, wantIDs: []uuid.UUID{chinese.ID}},
	}

	for _, test := range queries {
		t.Run(test.name, func(t *testing.T) {
			query := test.query
			query.Sort = catalog.PublicationSortID
			query.Order = catalog.SortOrderAscending
			if err := catalog.NormalizePublicationQuery(&query); err != nil {
				t.Fatalf("NormalizePublicationQuery() error = %v", err)
			}
			ids, _, err := engine.Search(ctx, query)
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			assertUUIDSet(t, ids, test.wantIDs)
		})
	}
}

// TestEngineFilterValuesPrefixAndCoAuthors проверяет оба пути подсказок
// значений: глобальный (перебор словаря термов) и по библиотеке (фасет),
// включая отсечение соавторов, попадающих в фасет из-за мультиавторских книг.
func TestEngineFilterValuesPrefixAndCoAuthors(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "filter-values.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	book := testPublication(libraryID, "Возвышение Хоруса", "Дэн Абнетт", "ru", "fb2", now)
	anthology := testPublication(libraryID, "Антология фантастики", "Роберт Блох", "ru", "fb2", now.Add(time.Second))
	anthology.Authors = append(anthology.Authors, catalog.Contributor{Name: "Айзек Азимов", Role: "author"})

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range []catalog.Publication{book, anthology} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	tests := []struct {
		name      string
		query     catalog.FilterValueQuery
		wantItems []string
	}{
		{
			name: "scoped prefix drops co-author",
			query: catalog.FilterValueQuery{
				Field: catalog.FilterValueAuthors, LibraryID: libraryID,
				Search: "блох", Match: catalog.FilterValueMatchPrefix, Limit: 10,
			},
			wantItems: []string{"Роберт Блох"},
		},
		{
			name: "scoped contains drops co-author",
			query: catalog.FilterValueQuery{
				Field: catalog.FilterValueAuthors, LibraryID: libraryID,
				Search: "блох", Limit: 10,
			},
			wantItems: []string{"Роберт Блох"},
		},
		{
			name: "global prefix",
			query: catalog.FilterValueQuery{
				Field: catalog.FilterValueAuthors,
				Search: "дэн", Match: catalog.FilterValueMatchPrefix, Limit: 10,
			},
			wantItems: []string{"Дэн Абнетт"},
		},
		{
			name: "global prefix matches inner word",
			query: catalog.FilterValueQuery{
				Field: catalog.FilterValueAuthors,
				Search: "абнетт", Match: catalog.FilterValueMatchPrefix, Limit: 10,
			},
			wantItems: []string{"Дэн Абнетт"},
		},
		{
			name: "global prefix rejects word middle",
			query: catalog.FilterValueQuery{
				Field: catalog.FilterValueAuthors,
				Search: "бнетт", Match: catalog.FilterValueMatchPrefix, Limit: 10,
			},
			wantItems: []string{},
		},
		{
			name: "global contains",
			query: catalog.FilterValueQuery{
				Field: catalog.FilterValueAuthors,
				Search: "азимов", Limit: 10,
			},
			wantItems: []string{"Айзек Азимов"},
		},
		{
			name: "global prefix letter matches both authors",
			query: catalog.FilterValueQuery{
				Field: catalog.FilterValueAuthors,
				Search: "а", Match: catalog.FilterValueMatchPrefix, Limit: 10,
			},
			wantItems: []string{"Айзек Азимов", "Дэн Абнетт"},
		},
		{
			name: "global without search returns all",
			query: catalog.FilterValueQuery{
				Field: catalog.FilterValueAuthors, Limit: 10,
			},
			wantItems: []string{"Айзек Азимов", "Дэн Абнетт", "Роберт Блох"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			query := test.query
			if err := catalog.NormalizeFilterValueQuery(&query); err != nil {
				t.Fatalf("NormalizeFilterValueQuery() error = %v", err)
			}
			values, err := engine.FilterValues(ctx, query)
			if err != nil {
				t.Fatalf("FilterValues() error = %v", err)
			}
			assertStringSet(t, values.Items, test.wantItems)
		})
	}
}

func TestEngineAppliesListFilters(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "list-filters.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	otherLibraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	newBook := func(library uuid.UUID, title string, authors []string, genres []string, keywords []string, language string, format string, year int) catalog.Publication {
		contributors := make([]catalog.Contributor, 0, len(authors))
		for _, author := range authors {
			contributors = append(contributors, catalog.Contributor{Name: author, Role: "author"})
		}
		return catalog.Publication{
			ID:        uuid.Must(uuid.NewV7()),
			LibraryID: library,
			Title:     title,
			SortTitle: title,
			Language:  language,
			Year:      year,
			Genres:    genres,
			Keywords:  keywords,
			CreatedAt: now,
			UpdatedAt: now,
			Authors:   contributors,
			File:      &catalog.MediaFile{ID: uuid.Must(uuid.NewV7()), Format: format, Availability: "available"},
		}
	}
	first := newBook(libraryID, "Книга первая", []string{"Дэн Абнетт"}, []string{"sf_action"}, []string{"heresy"}, "ru", "fb2", 2006)
	second := newBook(libraryID, "Книга вторая", []string{"Грэм Макнилл"}, []string{"sf_action", "fantasy"}, []string{"imperium"}, "en", "epub", 2015)
	third := newBook(otherLibraryID, "Книга третья", []string{"Дэн Абнетт", "Грэм Макнилл"}, []string{"detective"}, nil, "ru", "fb2", 0)

	ctx := context.Background()
	for _, library := range []uuid.UUID{libraryID, otherLibraryID} {
		if err := engine.BeginLibrarySync(ctx, library); err != nil {
			t.Fatalf("BeginLibrarySync() error = %v", err)
		}
	}
	for _, publication := range []catalog.Publication{first, second, third} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	queries := []struct {
		name    string
		query   catalog.PublicationQuery
		wantIDs []uuid.UUID
	}{
		{
			name:    "formats OR",
			query:   catalog.PublicationQuery{Formats: []string{"fb2", "epub"}, PageSize: 10},
			wantIDs: []uuid.UUID{first.ID, second.ID, third.ID},
		},
		{
			name:    "languages OR",
			query:   catalog.PublicationQuery{Languages: []string{"ru", "en"}, PageSize: 10},
			wantIDs: []uuid.UUID{first.ID, second.ID, third.ID},
		},
		{
			name:    "libraries OR",
			query:   catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Formats: []string{"epub"}, PageSize: 10},
			wantIDs: []uuid.UUID{second.ID},
		},
		{
			name:    "authors OR",
			query:   catalog.PublicationQuery{Authors: []string{"абнетт", "макнилл"}, PageSize: 10},
			wantIDs: []uuid.UUID{first.ID, second.ID, third.ID},
		},
		{
			name:    "authors AND",
			query:   catalog.PublicationQuery{Authors: []string{"абнетт", "макнилл"}, AuthorOperation: catalog.FilterOperationAnd, PageSize: 10},
			wantIDs: []uuid.UUID{third.ID},
		},
		{
			name:    "genres AND",
			query:   catalog.PublicationQuery{Genres: []string{"sf", "fantasy"}, GenreOperation: catalog.FilterOperationAnd, PageSize: 10},
			wantIDs: []uuid.UUID{second.ID},
		},
		{
			name:    "keywords OR",
			query:   catalog.PublicationQuery{Keywords: []string{"heresy", "imperium"}, PageSize: 10},
			wantIDs: []uuid.UUID{first.ID, second.ID},
		},
		{
			name:    "year range",
			query:   catalog.PublicationQuery{YearMin: 2000, YearMax: 2010, PageSize: 10},
			wantIDs: []uuid.UUID{first.ID},
		},
		{
			name:    "yearMin only",
			query:   catalog.PublicationQuery{YearMin: 2010, PageSize: 10},
			wantIDs: []uuid.UUID{second.ID},
		},
		{
			// Диапазон подразумевает известный год: книга без года (0)
			// не должна попадать в выдачу с одним yearMax.
			name:    "yearMax excludes unknown year",
			query:   catalog.PublicationQuery{YearMax: 2020, PageSize: 10},
			wantIDs: []uuid.UUID{first.ID, second.ID},
		},
	}
	for _, test := range queries {
		t.Run(test.name, func(t *testing.T) {
			query := test.query
			query.Sort = catalog.PublicationSortID
			query.Order = catalog.SortOrderAscending
			if err := catalog.NormalizePublicationQuery(&query); err != nil {
				t.Fatalf("NormalizePublicationQuery() error = %v", err)
			}
			ids, _, err := engine.Search(ctx, query)
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			assertUUIDSet(t, ids, test.wantIDs)
		})
	}
}

func assertStringSet(t *testing.T, got []string, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("string set = %v, want %v", got, want)
	}
	remaining := make(map[string]int, len(got))
	for _, value := range got {
		remaining[value]++
	}
	for _, value := range want {
		if remaining[value] == 0 {
			t.Fatalf("string set = %v, want %v", got, want)
		}
		remaining[value]--
	}
}

func assertUUIDSet(t *testing.T, got []uuid.UUID, want []uuid.UUID) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("UUID set = %v, want %v", got, want)
	}
	remaining := make(map[uuid.UUID]int, len(got))
	for _, id := range got {
		remaining[id]++
	}
	for _, id := range want {
		if remaining[id] == 0 {
			t.Fatalf("UUID set = %v, want %v", got, want)
		}
		remaining[id]--
	}
}

func TestEngineCursorPaginationMatchesOffsetPages(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "cursor.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	publications := make([]catalog.Publication, 0, 30)
	for index := 0; index < 30; index++ {
		publications = append(publications, testPublication(
			libraryID, fmt.Sprintf("Книга %02d", index), "Автор Тестов", "ru", "fb2",
			now.Add(time.Duration(index)*time.Second),
		))
	}

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range publications {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	base := catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{libraryID},
		Search:    "Книга",
		Sort:      catalog.PublicationSortTitle,
		Order:     catalog.SortOrderAscending,
		PageSize:  7,
	}

	// OFFSET-страницы — эталонный порядок.
	var offsetIDs []uuid.UUID
	for page := 1; page <= 5; page++ {
		query := base
		query.Page = page
		if err := catalog.NormalizePublicationQuery(&query); err != nil {
			t.Fatalf("NormalizePublicationQuery() error = %v", err)
		}
		ids, _, err := engine.Search(ctx, query)
		if err != nil {
			t.Fatalf("Search(offset page %d) error = %v", page, err)
		}
		offsetIDs = append(offsetIDs, ids...)
	}

	// Cursor-обход: каждая следующая страница продолжается через nextCursor.
	var cursorIDs []uuid.UUID
	cursor := ""
	for step := 0; step < 5; step++ {
		query := base
		query.Cursor = cursor
		if err := catalog.NormalizePublicationQuery(&query); err != nil {
			t.Fatalf("NormalizePublicationQuery() error = %v", err)
		}
		ids, next, err := engine.Search(ctx, query)
		if err != nil {
			t.Fatalf("Search(cursor step %d) error = %v", step, err)
		}
		cursorIDs = append(cursorIDs, ids...)
		if !queryMatchesRemaining(cursorIDs, offsetIDs) {
			t.Fatalf("cursor step %d diverged: got %d ids", step, len(cursorIDs))
		}
		if len(ids) < base.PageSize {
			break
		}
		cursor = next
		if cursor == "" {
			break
		}
	}

	if len(cursorIDs) != len(offsetIDs) {
		t.Fatalf("cursor walk collected %d ids, offset pages %d", len(cursorIDs), len(offsetIDs))
	}
	for index := range offsetIDs {
		if cursorIDs[index] != offsetIDs[index] {
			t.Fatalf("position %d: cursor = %s, offset = %s", index, cursorIDs[index], offsetIDs[index])
		}
	}
}

// queryMatchesRemaining — курсорная выдача является префиксом эталонной:
// обе читают один индекс с одной сортировкой.
func queryMatchesRemaining(got, want []uuid.UUID) bool {
	if len(got) > len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func TestEngineRejectsMismatchedCursor(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "cursor-mismatch.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	publication := testPublication(libraryID, "Одинокая книга", "Автор", "ru", "fb2", time.Now().UTC())
	second := testPublication(libraryID, "Вторая книга", "Автор", "ru", "fb2", time.Now().UTC().Add(time.Second))
	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, item := range []catalog.Publication{publication, second} {
		if err := engine.IndexPublication(item); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	query := catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{libraryID}, Search: "книга", Sort: catalog.PublicationSortID,
		Order: catalog.SortOrderAscending, PageSize: 1, Page: 1,
	}
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	_, nextCursor, err := engine.Search(ctx, query)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}

	// Тот же курсор под другим поисковым текстом — отказ.
	mismatched := query
	mismatched.Search = "другой"
	mismatched.Cursor = nextCursor
	if err := catalog.NormalizePublicationQuery(&mismatched); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	if _, _, err := engine.Search(ctx, mismatched); err == nil {
		t.Error("Search() with mismatched cursor error = nil, want rejection")
	}
}

func TestEngineSearchMatchesWordPrefix(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "prefix.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	english := testPublication(libraryID, "Wizards of Odd", "Isaac Asimov", "en", "epub", now)
	russian := testPublication(libraryID, "Волшебник страны Оз", "Лаймен Фрэнк Баум", "ru", "fb2", now.Add(time.Second))

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range []catalog.Publication{english, russian} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	queries := []struct {
		name    string
		search  string
		wantIDs []uuid.UUID
	}{
		// Недопечатанное слово добирается prefix-match'ем последнего терма.
		{name: "english word prefix", search: "wizar", wantIDs: []uuid.UUID{english.ID}},
		{name: "russian word prefix", search: "волшеб", wantIDs: []uuid.UUID{russian.ID}},
		{name: "uppercase prefix", search: "WIZAR", wantIDs: []uuid.UUID{english.ID}},
		// Многсловный запрос: голова матчится полностью, префикс — последнее слово.
		{name: "multi-word with last prefix", search: "wizards of od", wantIDs: []uuid.UUID{english.ID}},
		// Полное слово продолжает работать через обычный match.
		{name: "full word", search: "wizards", wantIDs: []uuid.UUID{english.ID}},
		// Однобуквенный префикс не включается: совпадений нет.
		{name: "single letter is not a prefix", search: "w", wantIDs: nil},
		// Префикс последнего слова без совпадения головы не матчит.
		{name: "prefix without head match", search: "поттер wiz", wantIDs: nil},
	}

	for _, test := range queries {
		t.Run(test.name, func(t *testing.T) {
			query := catalog.PublicationQuery{
				LibraryIDs: []uuid.UUID{libraryID},
				Search:    test.search,
				Sort:      catalog.PublicationSortID,
				PageSize:  10,
			}
			if err := catalog.NormalizePublicationQuery(&query); err != nil {
				t.Fatalf("NormalizePublicationQuery() error = %v", err)
			}
			ids, _, err := engine.Search(ctx, query)
			if err != nil {
				t.Fatalf("Search() error = %v", err)
			}
			assertUUIDSet(t, ids, test.wantIDs)
		})
	}
}

func TestEngineSearchRelevanceSort(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "relevance.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	// Все три документа матчатся по «wizard», но с разной «плотностью»
	// совпадения: у короткого названия скор выше (field norms BM25).
	exact := testPublication(libraryID, "Wizard", "Автор Один", "en", "epub", now)
	longer := testPublication(libraryID, "The Wizard Dilemma Chronicles", "Автор Два", "en", "epub", now.Add(time.Second))
	keywordOnly := testPublication(libraryID, "Совершенно другая книга", "Автор Три", "ru", "fb2", now.Add(2*time.Second))
	keywordOnly.Keywords = []string{"wizard"}

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range []catalog.Publication{exact, longer, keywordOnly} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	base := catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{libraryID},
		Search:    "wizard",
		Sort:      catalog.PublicationSortRelevance,
		PageSize:  10,
	}
	if err := catalog.NormalizePublicationQuery(&base); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	ids, _, err := engine.Search(ctx, base)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	assertUUIDSet(t, ids, []uuid.UUID{exact.ID, longer.ID, keywordOnly.ID})
	// Оба названия матчатся в одном поле, поэтому короткое (плотнее
	// совпадение) ранжируется выше длинного. Позицию keywordOnly не
	// фиксируем: IDF терма в его поле отличается, и это честный BM25.
	position := func(id uuid.UUID) int {
		for index, got := range ids {
			if got == id {
				return index
			}
		}
		return -1
	}
	if position(exact.ID) > position(longer.ID) {
		t.Errorf("ids = %v, want %s раньше %s", ids, exact.ID, longer.ID)
	}

	// Курсорная пагинация по скору: постраничный обход собирает все
	// документы без потерь и повторов.
	collected := make([]uuid.UUID, 0, 3)
	paged := base
	paged.PageSize = 1
	paged.Cursor = ""
	for {
		ids, nextCursor, err := engine.Search(ctx, paged)
		if err != nil {
			t.Fatalf("Search() page error = %v", err)
		}
		collected = append(collected, ids...)
		if nextCursor == "" {
			break
		}
		paged.Cursor = nextCursor
	}
	assertUUIDSet(t, collected, []uuid.UUID{exact.ID, longer.ID, keywordOnly.ID})
}

func testPublication(
	libraryID uuid.UUID,
	title string,
	author string,
	language string,
	format string,
	createdAt time.Time,
) catalog.Publication {
	id := uuid.Must(uuid.NewV7())
	return catalog.Publication{
		ID:        id,
		LibraryID: libraryID,
		Title:     title,
		SortTitle: title,
		Language:  language,
		CreatedAt: createdAt,
		UpdatedAt: createdAt,
		Authors: []catalog.Contributor{{
			Name: author,
			Role: "author",
		}},
		File: &catalog.MediaFile{
			ID:            uuid.Must(uuid.NewV7()),
			PublicationID: id,
			Format:        format,
		},
	}
}
