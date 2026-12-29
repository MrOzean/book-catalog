package catalog_test

import (
	"encoding/json"
	"testing"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

func TestSmartListRuleComicsRoundTrip(t *testing.T) {
	t.Parallel()

	rule := catalog.SmartListRule{
		Query: "batman",
		Kind:  catalog.LibraryKindComics,
		Comic: &catalog.ComicIssueFilter{
			Mediums:           []catalog.ComicMedium{catalog.ComicMediumManga},
			Publishers:        []string{"DC"},
			Writers:           []string{"Grant Morrison"},
			Characters:        []string{"Batman"},
			IssueKinds:        []catalog.ComicIssueKind{catalog.ComicIssueRegular},
			ReadingDirections: []catalog.ComicReadingDirection{catalog.ComicReadingRTL},
			SpecialOnly:       true,
		},
		Sort:  "title",
		Order: "desc",
	}

	raw, err := json.Marshal(rule)
	if err != nil {
		t.Fatalf("marshal rule: %v", err)
	}
	query, err := catalog.ParseSmartListRule(raw)
	if err != nil {
		t.Fatalf("ParseSmartListRule() error = %v", err)
	}
	if query.Kind != catalog.LibraryKindComics {
		t.Fatalf("Kind = %q, want comics", query.Kind)
	}
	if !query.Comic.SpecialOnly || len(query.Comic.Mediums) != 1 ||
		query.Comic.Mediums[0] != catalog.ComicMediumManga ||
		len(query.Comic.Writers) != 1 || query.Comic.Writers[0] != "grant morrison" {
		t.Fatalf("Comic filter = %+v", query.Comic)
	}

	// Мутирование результата не должно портить исходное правило (глубокая копия).
	query.Comic.Mediums[0] = catalog.ComicMediumComic
	if rule.Comic.Mediums[0] != catalog.ComicMediumManga {
		t.Fatal("ToPublicationQuery() did not deep-copy Comic.Mediums")
	}

	canonical := catalog.SmartListRuleFromQuery(query)
	canonicalRaw, err := json.Marshal(canonical)
	if err != nil {
		t.Fatalf("marshal canonical rule: %v", err)
	}
	if len(canonicalRaw) > reading.MaxSmartListRuleSize {
		t.Fatalf("canonical rule size = %d, want <= %d", len(canonicalRaw), reading.MaxSmartListRuleSize)
	}
	reparsed, err := catalog.ParseSmartListRule(canonicalRaw)
	if err != nil {
		t.Fatalf("ParseSmartListRule(canonical) error = %v", err)
	}
	if reparsed.Kind != query.Kind || !reparsed.Comic.Equal(query.Comic) ||
		reparsed.Sort != query.Sort || reparsed.Order != query.Order {
		t.Fatalf("round-trip query = %+v, want %+v", reparsed, query)
	}
}

func TestSmartListRuleComicFilterDefaultsKind(t *testing.T) {
	t.Parallel()

	// Без явного kind непустой фильтр comic включает kind=comics.
	query, err := catalog.ParseSmartListRule(json.RawMessage(`{"comic":{"specialOnly":true}}`))
	if err != nil {
		t.Fatalf("ParseSmartListRule() error = %v", err)
	}
	if query.Kind != catalog.LibraryKindComics {
		t.Fatalf("Kind = %q, want default comics", query.Kind)
	}
	rule := catalog.SmartListRuleFromQuery(query)
	if rule.Kind != catalog.LibraryKindComics || rule.Comic == nil || !rule.Comic.SpecialOnly {
		t.Fatalf("SmartListRuleFromQuery() = %+v", rule)
	}

	// Явный kind=books сохраняется, если вызывающий задал его сам.
	explicitBooks, err := catalog.ParseSmartListRule(json.RawMessage(`{"kind":"books"}`))
	if err != nil {
		t.Fatalf("ParseSmartListRule(books) error = %v", err)
	}
	if explicitBooks.Kind != catalog.LibraryKindBooks {
		t.Fatalf("Kind = %q, want books", explicitBooks.Kind)
	}
	if explicitBooks.Comic.Empty() {
		// Пустой фильтр не сериализуется обратно в правило.
		if back := catalog.SmartListRuleFromQuery(explicitBooks); back.Comic != nil {
			t.Fatalf("expected nil Comic for empty filter, got %+v", back.Comic)
		}
	}
}

func TestSmartListRuleDefaultsToBooksKind(t *testing.T) {
	t.Parallel()

	// Правило без kind и без ComicInfo-фильтров ограничивается книжными библиотеками.
	query, err := catalog.ParseSmartListRule(json.RawMessage(`{"query":"космос","format":["fb2"]}`))
	if err != nil {
		t.Fatalf("ParseSmartListRule() error = %v", err)
	}
	if query.Kind != catalog.LibraryKindBooks {
		t.Fatalf("Kind = %q, want default books", query.Kind)
	}
	// Канонизация фиксирует kind=books явно, чтобы старые правила не расползались.
	if canonical := catalog.SmartListRuleFromQuery(query); canonical.Kind != catalog.LibraryKindBooks {
		t.Fatalf("canonical Kind = %q, want books", canonical.Kind)
	}

	// Явный kind=comics без фильтров ComicInfo сохраняется.
	comics, err := catalog.ParseSmartListRule(json.RawMessage(`{"kind":"comics","format":["cbz"]}`))
	if err != nil || comics.Kind != catalog.LibraryKindComics {
		t.Fatalf("Kind = %q (err=%v), want comics", comics.Kind, err)
	}
}

func TestSmartListRuleRejectsInvalidKindAndMedium(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{
		`{"kind":"magazines"}`,
		`{"kind":"comics","comic":{"mediums":["paper"]}}`,
		`{"sort":"name"}`,
		`{"sort":"name","comic":{"specialOnly":true}}`,
	} {
		if _, err := catalog.ParseSmartListRule(json.RawMessage(raw)); err == nil {
			t.Errorf("ParseSmartListRule(%s) expected error, got nil", raw)
		}
	}
}
