package search

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

func TestEngineIndexesAndFiltersComicInfo(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	libID := uuid.Must(uuid.NewV7())
	mangaID := uuid.Must(uuid.NewV7())
	comicID := uuid.Must(uuid.NewV7())
	oneShotID := uuid.Must(uuid.NewV7())

	mangaJSON, err := json.Marshal(map[string]any{
		"publisher":  "Shueisha",
		"writer":     "Eiichiro Oda, Oda Eiichiro",
		"penciller":  "Eiichiro Oda",
		"colorist":   "Shueisha Color",
		"characters": "Monkey D. Luffy, Roronoa Zoro",
		"teams":      "Straw Hat Pirates",
		"locations":  "Grand Line",
		"storyArc":   "East Blue",
		"ageRating":  "Teen",
		"format":     "manga",
		"manga":      "YesAndRightToLeft",
		"summary":    "Pirate adventure",
	})
	if err != nil {
		t.Fatal(err)
	}
	comicJSON, err := json.Marshal(map[string]any{
		"publisher":   "Marvel",
		"writer":      "Garth Ennis",
		"penciller":   "Darick Robertson",
		"coverArtist": "Darick Robertson",
		"characters":  "Billy Butcher",
		"storyArc":    "The Name of the Game",
		"ageRating":   "Mature 17+",
		"manga":       "No",
	})
	if err != nil {
		t.Fatal(err)
	}

	engine, err := Open(filepath.Join(t.TempDir(), "publications.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()
	if engine.NeedsReindex() {
		t.Fatal("fresh index should not need reindex")
	}

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	docs := []catalog.Publication{
		{
			ID: mangaID, LibraryID: libID, Title: "One Piece #1", SortTitle: "one piece #1",
			SeriesName: "One Piece", CreatedAt: now,
			File: &catalog.MediaFile{Format: "cbz", Availability: "available"},
			Comic: &catalog.ComicMetadata{
				IssueKind: catalog.ComicIssueRegular, ReadingDirection: catalog.ComicReadingRTL,
				Medium: catalog.ComicMediumManga, ComicInfoJSON: string(mangaJSON),
			},
		},
		{
			ID: comicID, LibraryID: libID, Title: "The Boys #1", SortTitle: "the boys #1",
			SeriesName: "The Boys", CreatedAt: now,
			File: &catalog.MediaFile{Format: "cbr", Availability: "available"},
			Comic: &catalog.ComicMetadata{
				IssueKind: catalog.ComicIssueSpecial, IsSpecial: true,
				ReadingDirection: catalog.ComicReadingLTR, Medium: catalog.ComicMediumComic,
				ComicInfoJSON: string(comicJSON),
			},
		},
		{
			ID: oneShotID, LibraryID: libID, Title: "Afar", SortTitle: "afar",
			SeriesName: "Afar", CreatedAt: now,
			File: &catalog.MediaFile{Format: "cbz", Availability: "available"},
			Comic: &catalog.ComicMetadata{
				IssueKind: catalog.ComicIssueOneShot, IsSpecial: false,
				ReadingDirection: catalog.ComicReadingLTR, Medium: catalog.ComicMediumComic,
				ComicInfoJSON: `{"publisher":"Oni Press","writer":"Bryan Lee O'Malley"}`,
			},
		},
	}
	if err := engine.BeginLibrarySync(ctx, libID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, doc := range docs {
		if err := engine.IndexPublication(doc); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	cases := []struct {
		name  string
		query catalog.PublicationQuery
		want  []uuid.UUID
	}{
		{"манга по medium", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{Mediums: []catalog.ComicMedium{catalog.ComicMediumManga}}}, []uuid.UUID{mangaID}},
		{"западный комикс по medium", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{Mediums: []catalog.ComicMedium{catalog.ComicMediumComic}}}, []uuid.UUID{comicID, oneShotID}},
		{"по персонажу без учёта регистра", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{Characters: []string{"luffy"}}}, []uuid.UUID{mangaID}},
		{"по сценаристу", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{Writers: []string{"ennis"}}}, []uuid.UUID{comicID}},
		{"по художнику из Penciller", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{Artists: []string{"oda"}}}, []uuid.UUID{mangaID}},
		{"по художнику из CoverArtist", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{Artists: []string{"robertson"}}}, []uuid.UUID{comicID}},
		{"по команде", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{Teams: []string{"straw hat"}}}, []uuid.UUID{mangaID}},
		{"по сюжетной арке", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{StoryArcs: []string{"east blue"}}}, []uuid.UUID{mangaID}},
		{"по издателю и формату", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{Publishers: []string{"shueisha"}, Formats: []string{"manga"}}}, []uuid.UUID{mangaID}},
		{"по направлению чтения", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{ReadingDirections: []catalog.ComicReadingDirection{catalog.ComicReadingRTL}}}, []uuid.UUID{mangaID}},
		{"только спешлы", catalog.PublicationQuery{Comic: catalog.ComicIssueFilter{SpecialOnly: true}}, []uuid.UUID{comicID, oneShotID}},
		{"полнотекстовый поиск по персонажу", catalog.PublicationQuery{Search: "Zoro"}, []uuid.UUID{mangaID}},
		{"полнотекстовый поиск по сценаристу", catalog.PublicationQuery{Search: "Ennis"}, []uuid.UUID{comicID}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.query.LibraryIDs = []uuid.UUID{libID}
			tc.query.PageSize = 10
			ids, _, _, err := engine.SearchWithTotal(ctx, tc.query)
			if err != nil {
				t.Fatalf("SearchWithTotal() error = %v", err)
			}
			if len(ids) != len(tc.want) || (len(ids) > 0 && ids[0] != tc.want[0]) {
				t.Fatalf("SearchWithTotal() ids = %v, want %v", ids, tc.want)
			}
		})
	}

	values, err := engine.FilterValues(ctx, catalog.FilterValueQuery{
		Field: catalog.FilterValueComicCharacters, LibraryID: libID, Limit: 10,
	})
	if err != nil {
		t.Fatalf("FilterValues(comicCharacters) error = %v", err)
	}
	if len(values.Items) != 3 {
		t.Fatalf("FilterValues(comicCharacters) = %v, want 3 персонажа", values.Items)
	}
}

func TestEngineOldSchemaRejectsComicFilters(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "publications.bleve")
	mapping := bleve.NewIndexMapping()
	doc := bleve.NewDocumentMapping()
	doc.AddFieldMappingsAt("id", keywordField(true))
	mapping.DefaultMapping = doc
	legacy, err := bleve.New(path, mapping)
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	engine, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()
	if !engine.NeedsReindex() {
		t.Fatal("legacy index must require reindex")
	}
	_, _, _, err = engine.SearchWithTotal(ctx, catalog.PublicationQuery{
		Comic: catalog.ComicIssueFilter{Mediums: []catalog.ComicMedium{catalog.ComicMediumManga}},
	})
	if err != ErrIndexSchemaMismatchComic {
		t.Fatalf("SearchWithTotal() error = %v, want ErrIndexSchemaMismatchComic", err)
	}
	if _, err := engine.FilterValues(ctx, catalog.FilterValueQuery{Field: catalog.FilterValueComicCharacters}); err != ErrIndexSchemaMismatchComic {
		t.Fatalf("FilterValues() error = %v, want ErrIndexSchemaMismatchComic", err)
	}
}
