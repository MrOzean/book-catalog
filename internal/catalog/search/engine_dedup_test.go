package search

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

func TestDuplicateKeyForPublication(t *testing.T) {
	t.Parallel()

	base := catalog.Publication{
		Title:    "Анджело",
		Language: "ru",
		Authors: []catalog.Contributor{
			{Name: "Александр Пушкин", Role: "author"},
		},
	}
	baseKey := duplicateKeyForPublication(base)

	equal := []catalog.Publication{
		// регистр и пробелы
		{Title: "  АНДЖЕЛО ", Language: "ru", Authors: base.Authors},
		// много пробелов и табуляция
		{Title: "Анджело", Language: "ru", Authors: []catalog.Contributor{{Name: "  Александр   Пушкин ", Role: "author"}}},
		// языковые алиасы
		{Title: "Анджело", Language: "rus", Authors: base.Authors},
		{Title: "Анджело", Language: "RUS", Authors: base.Authors},
	}
	for index, publication := range equal {
		if key := duplicateKeyForPublication(publication); key != baseKey {
			t.Errorf("publication %d: duplicate key = %s, want %s", index, key, baseKey)
		}
	}

	// Unicode NFKC: «café» с комбинирующим акцентом равен составному.
	composed := duplicateKeyForPublication(catalog.Publication{
		Title: "Café", Language: "fr", Authors: []catalog.Contributor{{Name: "Autor"}},
	})
	decomposed := duplicateKeyForPublication(catalog.Publication{
		Title: "Café", Language: "fr", Authors: []catalog.Contributor{{Name: "Autor"}},
	})
	if composed != decomposed {
		t.Errorf("NFKC: duplicate keys %s and %s must be equal", composed, decomposed)
	}

	different := []catalog.Publication{
		// порядок авторов не влияет, но состав авторов — влияет
		{
			Title:    "Анджело",
			Language: "ru",
			Authors: []catalog.Contributor{
				{Name: "Василий Жуковский", Role: "author"},
				{Name: "Александр Пушкин", Role: "author"},
			},
		},
		// другой язык
		{Title: "Анджело", Language: "en", Authors: base.Authors},
		// другое название
		{Title: "Анджело II", Language: "ru", Authors: base.Authors},
	}
	for index, publication := range different {
		if key := duplicateKeyForPublication(publication); key == baseKey {
			t.Errorf("publication %d: duplicate key must differ from base key", index)
		}
	}

	// Порядок авторов не влияет на ключ.
	ordered := duplicateKeyForPublication(catalog.Publication{
		Title:    "Книга",
		Language: "ru",
		Authors: []catalog.Contributor{
			{Name: "Автор Один", Role: "author"},
			{Name: "Автор Два", Role: "author"},
		},
	})
	reordered := duplicateKeyForPublication(catalog.Publication{
		Title:    "Книга",
		Language: "ru",
		Authors: []catalog.Contributor{
			{Name: "Автор Два", Role: "author"},
			{Name: "Автор Один", Role: "author"},
		},
	})
	if ordered != reordered {
		t.Errorf("author order must not affect the key: %s != %s", ordered, reordered)
	}
}

func TestEngineSearchDeduplicatedPicksRepresentative(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "dedup.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	otherLibraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()

	// Пять копий «Анджело» Пушкина в разных библиотеках и форматах.
	missingFB2 := dedupTestPublication(libraryID, "Анджело", "александр пушкин", "ru", "fb2", "missing", now)
	availableFB2 := dedupTestPublication(libraryID, "Анджело", "Александр Пушкин", "ru", "fb2", "available", now.Add(time.Second))
	missingEPUB := dedupTestPublication(libraryID, "Анджело", "Александр Пушкин", "ru", "epub", "missing", now.Add(2*time.Second))
	availableEPUB := dedupTestPublication(otherLibraryID, "Анджело", "Александр Пушкин", "ru", "epub", "available", now.Add(3*time.Second))
	missingOther := dedupTestPublication(otherLibraryID, " Анджело ", "Александр Пушкин", "ru", "fb2", "missing", now.Add(4*time.Second))
	// Другая книга того же автора — отдельная группа.
	otherBook := dedupTestPublication(libraryID, "Борис Годунов", "Александр Пушкин", "ru", "fb2", "available", now.Add(5*time.Second))

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range []catalog.Publication{missingFB2, availableFB2, missingEPUB, availableEPUB, missingOther, otherBook} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	t.Run("one record instead of five copies", func(t *testing.T) {
		ids, hasMore, err := searchDeduplicatedIDs(engine, catalog.PublicationQuery{
			Search:         "Анджело",
			Authors:        []string{"пушкин"},
			HideDuplicates: true,
			PageSize:       50,
		})
		if err != nil {
			t.Fatalf("SearchDeduplicated() error = %v", err)
		}
		if hasMore {
			t.Errorf("hasMore = true, want false")
		}
		// Сортировка id ASC: доступная копия с наименьшим ID.
		if len(ids) != 1 || ids[0] != availableFB2.ID {
			t.Errorf("ids = %v, want [%s]", ids, availableFB2.ID)
		}
	})

	t.Run("availability filter applies before grouping", func(t *testing.T) {
		// Только missing-копии проходят фильтр, поэтому представитель —
		// первая найденная missing-копия, а не доступная.
		ids, _, err := searchDeduplicatedIDs(engine, catalog.PublicationQuery{
			Search:         "Анджело",
			Availability:   "missing",
			HideDuplicates: true,
			PageSize:       50,
		})
		if err != nil {
			t.Fatalf("SearchDeduplicated() error = %v", err)
		}
		if len(ids) != 1 || ids[0] != missingFB2.ID {
			t.Errorf("ids = %v, want [%s]", ids, missingFB2.ID)
		}
	})

	t.Run("plain search keeps all copies", func(t *testing.T) {
		query := catalog.PublicationQuery{Search: "Анджело", PageSize: 50}
		if err := catalog.NormalizePublicationQuery(&query); err != nil {
			t.Fatalf("NormalizePublicationQuery() error = %v", err)
		}
		ids, _, err := engine.Search(ctx, query)
		if err != nil {
			t.Fatalf("Search() error = %v", err)
		}
		if len(ids) != 5 {
			t.Errorf("plain search ids = %d, want 5 copies", len(ids))
		}
	})

	t.Run("format filter drops group without matching copies", func(t *testing.T) {
		// Формат pdf ни у одной копии группы отсутствует — фильтр применяется
		// до группировки, группа не появляется вообще.
		ids, _, err := searchDeduplicatedIDs(engine, catalog.PublicationQuery{
			Search:         "Анджело",
			Formats:        []string{"pdf"},
			HideDuplicates: true,
			PageSize:       50,
		})
		if err != nil {
			t.Fatalf("SearchDeduplicated() error = %v", err)
		}
		if len(ids) != 0 {
			t.Errorf("ids = %v, want empty", ids)
		}
	})
}

func TestEngineSearchDeduplicatedResolvesAvailableCopyAfterMissing(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "dedup-resolve.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	// Доступная копия идёт после missing и даже после другой группы:
	// сканирование обязано продолжиться, чтобы найти её.
	missingFirst := dedupTestPublication(libraryID, "Анджело", "Пушкин", "ru", "fb2", "missing", now)
	otherGroup := dedupTestPublication(libraryID, "Борис Годунов", "Пушкин", "ru", "fb2", "available", now.Add(time.Second))
	availableLater := dedupTestPublication(libraryID, "Анджело", "Пушкин", "ru", "epub", "available", now.Add(2*time.Second))

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range []catalog.Publication{missingFirst, otherGroup, availableLater} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	ids, hasMore, err := searchDeduplicatedIDs(engine, catalog.PublicationQuery{
		LibraryIDs:     []uuid.UUID{libraryID},
		Search:         "пушкин",
		Sort:           catalog.PublicationSortID,
		HideDuplicates: true,
		PageSize:       10,
	})
	if err != nil {
		t.Fatalf("SearchDeduplicated() error = %v", err)
	}
	if hasMore {
		t.Errorf("hasMore = true, want false")
	}
	want := []uuid.UUID{availableLater.ID, otherGroup.ID}
	if len(ids) != len(want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
	// Порядок групп — по первому совпадению: «Анджело» до «Борис Годунов»,
	// хотя представитель «Анджело» — более поздняя доступная копия.
	if ids[0] != want[0] || ids[1] != want[1] {
		t.Errorf("ids = %v, want %v (group order follows first match)", ids, want)
	}
}

func TestEngineSearchDeduplicatedPagination(t *testing.T) {
	t.Parallel()

	previousScanSize := dedupScanSize
	t.Cleanup(func() { dedupScanSize = previousScanSize })

	engine, err := Open(filepath.Join(t.TempDir(), "dedup-pages.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()

	// 7 уникальных книг, у каждой 3 копии: первая missing, последняя
	// available. Индексация в обратном порядке, чтобы копии групп
	// чередовались и пересекали границы порций сканирования.
	var groups [][]catalog.Publication
	for group := 0; group < 7; group++ {
		var copies []catalog.Publication
		for copyIndex := 0; copyIndex < 3; copyIndex++ {
			availability := "missing"
			if copyIndex == 2 {
				availability = "available"
			}
			copies = append(copies, dedupTestPublication(
				libraryID,
				"Книга "+string(rune('А'+group)),
				"Автор",
				"ru",
				"fb2",
				availability,
				now.Add(time.Duration(group*3+copyIndex)*time.Second),
			))
		}
		groups = append(groups, copies)
	}
	var publications []catalog.Publication
	for group := len(groups) - 1; group >= 0; group-- {
		publications = append(publications, groups[group]...)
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

	// Порядок групп при сортировке id ASC определяется первой копией группы.
	firstIDs := make([]uuid.UUID, 0, len(groups))
	for _, copies := range groups {
		firstIDs = append(firstIDs, copies[0].ID)
	}
	wantGroupOrder := slices.Clone(firstIDs)
	slices.SortFunc(wantGroupOrder, func(left, right uuid.UUID) int {
		return compareUUID(left, right)
	})

	// Ожидаемый представитель группы: первая по id ASC доступная копия.
	wantRepresentative := func(copies []catalog.Publication) uuid.UUID {
		ids := make([]uuid.UUID, 0, len(copies))
		for _, copy := range copies {
			ids = append(ids, copy.ID)
		}
		slices.SortFunc(ids, func(left, right uuid.UUID) int {
			return compareUUID(left, right)
		})
		for _, id := range ids {
			for _, copy := range copies {
				if copy.ID == id && copy.File.Availability == "available" {
					return id
				}
			}
		}
		return copies[0].ID
	}
	representativeByGroup := make(map[uuid.UUID]uuid.UUID, len(groups))
	for index, copies := range groups {
		representativeByGroup[firstIDs[index]] = wantRepresentative(copies)
	}

	var pageOrder []uuid.UUID
	seen := make(map[uuid.UUID]struct{})
	for page := 1; page <= 4; page++ {
		ids, hasMore, err := searchDeduplicatedIDs(engine, catalog.PublicationQuery{
			LibraryIDs:     []uuid.UUID{libraryID},
			Search:         "книга",
			Sort:           catalog.PublicationSortID,
			HideDuplicates: true,
			Page:           page,
			PageSize:       3,
		})
		if err != nil {
			t.Fatalf("page %d: SearchDeduplicated() error = %v", page, err)
		}
		switch page {
		case 1, 2:
			if !hasMore {
				t.Errorf("page %d: hasMore = false, want true", page)
			}
			if len(ids) != 3 {
				t.Errorf("page %d: len(ids) = %d, want 3", page, len(ids))
			}
		case 3:
			if hasMore {
				t.Errorf("page 3: hasMore = true, want false")
			}
			if len(ids) != 1 {
				t.Errorf("page 3: len(ids) = %d, want 1", len(ids))
			}
		case 4:
			// Страница за пределами результата.
			if hasMore || len(ids) != 0 {
				t.Errorf("page 4: ids = %v, hasMore = %v, want empty page", ids, hasMore)
			}
		}
		for _, id := range ids {
			if _, duplicate := seen[id]; duplicate {
				t.Errorf("page %d: id %s repeats across pages", page, id)
			}
			seen[id] = struct{}{}
		}
		pageOrder = append(pageOrder, ids...)
	}

	if len(pageOrder) != 7 {
		t.Fatalf("collected %d groups across pages, want 7", len(pageOrder))
	}
	// Порядок страниц совпадает с порядком групп по первой копии.
	for index, id := range pageOrder {
		firstID := wantGroupOrder[index]
		if id != representativeByGroup[firstID] {
			t.Errorf("position %d: id = %s, want representative %s of group %s",
				index, id, representativeByGroup[firstID], firstID)
		}
	}
}

func TestEngineSearchDeduplicatedSortOrders(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "dedup-sort.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	// Две группы, у каждой по две копии (первая missing, вторая available),
	// чтобы проверить, что смена представителя не меняет порядок групп.
	groupAlphaFirst := dedupTestPublication(libraryID, "Альфа", "Автор", "ru", "fb2", "missing", now)
	groupAlphaAvailable := dedupTestPublication(libraryID, "Альфа", "Автор", "ru", "epub", "available", now.Add(time.Second))
	groupBetaFirst := dedupTestPublication(libraryID, "Бета", "Автор", "ru", "fb2", "missing", now.Add(2*time.Second))
	groupBetaAvailable := dedupTestPublication(libraryID, "Бета", "Автор", "ru", "epub", "available", now.Add(3*time.Second))

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, publication := range []catalog.Publication{groupAlphaFirst, groupAlphaAvailable, groupBetaFirst, groupBetaAvailable} {
		if err := engine.IndexPublication(publication); err != nil {
			t.Fatalf("IndexPublication() error = %v", err)
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	tests := []struct {
		name  string
		sort  catalog.PublicationSort
		order catalog.SortOrder
		want  []uuid.UUID
	}{
		{"id asc", catalog.PublicationSortID, catalog.SortOrderAscending, []uuid.UUID{groupAlphaAvailable.ID, groupBetaAvailable.ID}},
		{"id desc", catalog.PublicationSortID, catalog.SortOrderDescending, []uuid.UUID{groupBetaAvailable.ID, groupAlphaAvailable.ID}},
		{"title asc", catalog.PublicationSortTitle, catalog.SortOrderAscending, []uuid.UUID{groupAlphaAvailable.ID, groupBetaAvailable.ID}},
		{"title desc", catalog.PublicationSortTitle, catalog.SortOrderDescending, []uuid.UUID{groupBetaAvailable.ID, groupAlphaAvailable.ID}},
		{"createdAt asc", catalog.PublicationSortCreatedAt, catalog.SortOrderAscending, []uuid.UUID{groupAlphaAvailable.ID, groupBetaAvailable.ID}},
		{"createdAt desc", catalog.PublicationSortCreatedAt, catalog.SortOrderDescending, []uuid.UUID{groupBetaAvailable.ID, groupAlphaAvailable.ID}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ids, hasMore, err := searchDeduplicatedIDs(engine, catalog.PublicationQuery{
				LibraryIDs:     []uuid.UUID{libraryID},
				Search:         "автор",
				HideDuplicates: true,
				Sort:           test.sort,
				Order:          test.order,
				PageSize:       10,
			})
			if err != nil {
				t.Fatalf("SearchDeduplicated() error = %v", err)
			}
			if hasMore {
				t.Errorf("hasMore = true, want false")
			}
			if len(ids) != len(test.want) || ids[0] != test.want[0] || ids[1] != test.want[1] {
				t.Errorf("ids = %v, want %v", ids, test.want)
			}
		})
	}
}

func TestEngineSearchDeduplicatedRejectsLegacySchema(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "legacy.bleve")
	legacyIndex, err := bleve.New(path, legacyIndexMappingForTest())
	if err != nil {
		t.Fatalf("bleve.New() error = %v", err)
	}
	legacyDocID := uuid.Must(uuid.NewV7()).String()
	if err := legacyIndex.Index(legacyDocID, map[string]interface{}{
		"id":        legacyDocID,
		"libraryId": uuid.Must(uuid.NewV7()).String(),
		"language":  "ru",
		"format":    "fb2",
	}); err != nil {
		t.Fatalf("Index() error = %v", err)
	}
	if err := legacyIndex.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	engine, err := Open(path)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	query := catalog.PublicationQuery{PageSize: 10}
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	query.HideDuplicates = true
	if _, _, _, err := engine.SearchDeduplicated(context.Background(), query); !errors.Is(err, ErrIndexSchemaMismatch) {
		t.Fatalf("SearchDeduplicated() error = %v, want ErrIndexSchemaMismatch", err)
	}

	// Обычный поиск на старой схеме продолжает работать (пустой запрос —
	// MatchAll по единственному унаследованному документу).
	query.HideDuplicates = false
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	ids, _, err := engine.Search(context.Background(), query)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(ids) != 1 {
		t.Errorf("Search() ids = %v, want one legacy document", ids)
	}

	// Полное пересоздание переводит индекс на новую схему.
	if err := engine.Recreate(); err != nil {
		t.Fatalf("Recreate() error = %v", err)
	}
	if !engine.schemaHasDuplicateKey {
		t.Fatalf("schemaHasDuplicateKey = false after Recreate()")
	}
	libraryID := uuid.Must(uuid.NewV7())
	publication := dedupTestPublication(libraryID, "Анджело", "Пушкин", "ru", "fb2", "available", time.Now().UTC())
	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	if err := engine.IndexPublication(publication); err != nil {
		t.Fatalf("IndexPublication() error = %v", err)
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}
	ids, _, err = searchDeduplicatedIDs(engine, catalog.PublicationQuery{
		LibraryIDs:     []uuid.UUID{libraryID},
		Search:         "анджело",
		HideDuplicates: true,
		PageSize:       10,
	})
	if err != nil {
		t.Fatalf("SearchDeduplicated() after Recreate error = %v", err)
	}
	if len(ids) != 1 || ids[0] != publication.ID {
		t.Errorf("ids = %v, want [%s]", ids, publication.ID)
	}
}

func TestEngineRecreateWipesDocuments(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "recreate.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	publication := dedupTestPublication(libraryID, "Анджело", "Пушкин", "ru", "fb2", "available", time.Now().UTC())
	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	if err := engine.IndexPublication(publication); err != nil {
		t.Fatalf("IndexPublication() error = %v", err)
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	if err := engine.Recreate(); err != nil {
		t.Fatalf("Recreate() error = %v", err)
	}

	query := catalog.PublicationQuery{LibraryIDs: []uuid.UUID{libraryID}, Search: "анджело", PageSize: 10}
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	ids, _, err := engine.Search(ctx, query)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(ids) != 0 {
		t.Errorf("Search() ids = %v, want empty after Recreate()", ids)
	}
}

// legacyIndexMappingForTest воспроизводит схему индекса до появления
// duplicateKey и сохраняемого availability.
func legacyIndexMappingForTest() *mapping.IndexMappingImpl {
	indexMapping := bleve.NewIndexMapping()
	indexMapping.DefaultMapping.Dynamic = false
	documentMapping := bleve.NewDocumentMapping()
	documentMapping.AddFieldMappingsAt("id", keywordField(true))
	documentMapping.AddFieldMappingsAt("libraryId", keywordField(true))
	documentMapping.AddFieldMappingsAt("language", keywordField(true))
	documentMapping.AddFieldMappingsAt("format", keywordField(true))
	documentMapping.AddFieldMappingsAt("availability", keywordField(false))
	documentMapping.AddFieldMappingsAt("sortTitle", keywordField(true))
	documentMapping.AddFieldMappingsAt("createdAt", datetimeField(true))
	indexMapping.DefaultMapping = documentMapping
	return indexMapping
}

func dedupTestPublication(
	libraryID uuid.UUID,
	title string,
	author string,
	language string,
	format string,
	availability string,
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
		Authors:   []catalog.Contributor{{Name: author, Role: "author"}},
		File: &catalog.MediaFile{
			ID:            uuid.Must(uuid.NewV7()),
			PublicationID: id,
			Format:        format,
			Availability:  availability,
		},
	}
}

func TestEngineSearchDeduplicatedCursorPagination(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "dedup-cursor.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()

	// 7 групп по 3 копии: все совпадения помещаются в одну порцию
	// сканирования, поэтому курсор страницы обязан указывать на границу
	// страницы, а не на конец порции — иначе группы за границей теряются.
	var groups [][]catalog.Publication
	for group := 0; group < 7; group++ {
		var copies []catalog.Publication
		for copyIndex := 0; copyIndex < 3; copyIndex++ {
			availability := "missing"
			if copyIndex == 2 {
				availability = "available"
			}
			copies = append(copies, dedupTestPublication(
				libraryID,
				"Книга "+string(rune('А'+group)),
				"Автор",
				"ru",
				"fb2",
				availability,
				now.Add(time.Duration(group*3+copyIndex)*time.Second),
			))
		}
		groups = append(groups, copies)
	}

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	for _, copies := range groups {
		for _, publication := range copies {
			if err := engine.IndexPublication(publication); err != nil {
				t.Fatalf("IndexPublication() error = %v", err)
			}
		}
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	// Ожидаемый порядок: группы по первой копии (id ASC), представитель —
	// первая доступная копия.
	want := make([]uuid.UUID, 0, len(groups))
	for _, copies := range groups {
		want = append(want, copies[2].ID)
	}
	slices.SortFunc(want, func(left, right uuid.UUID) int {
		return compareUUID(left, right)
	})

	base := catalog.PublicationQuery{
		LibraryIDs:     []uuid.UUID{libraryID},
		Search:         "книга",
		Sort:           catalog.PublicationSortID,
		HideDuplicates: true,
		PageSize:       3,
	}
	var collected []uuid.UUID
	pages := 0
	for {
		query := base
		if err := catalog.NormalizePublicationQuery(&query); err != nil {
			t.Fatalf("NormalizePublicationQuery() error = %v", err)
		}
		ids, hasMore, nextCursor, err := engine.SearchDeduplicated(ctx, query)
		if err != nil {
			t.Fatalf("SearchDeduplicated() error = %v", err)
		}
		collected = append(collected, ids...)
		pages++
		if !hasMore {
			break
		}
		if nextCursor == "" {
			t.Fatal("hasMore = true, но курсор продолжения пуст")
		}
		if pages > 10 {
			t.Fatal("пагинация не завершается")
		}
		base.Cursor = nextCursor
	}

	if len(collected) != len(want) {
		t.Fatalf("собрано %d представителей за %d страниц, want %d: %v", len(collected), pages, len(want), collected)
	}
	for index, id := range want {
		if collected[index] != id {
			t.Errorf("позиция %d: id = %s, want %s", index, collected[index], id)
		}
	}
}

func searchDeduplicatedIDs(
	engine *Engine,
	query catalog.PublicationQuery,
) ([]uuid.UUID, bool, error) {
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		return nil, false, err
	}
	ids, hasMore, _, err := engine.SearchDeduplicated(context.Background(), query)
	return ids, hasMore, err
}

// compareUUID сравнивает UUID побайтово — тот же порядок, что у сортировки
// Bleve по keyword-полю id.
func compareUUID(left, right uuid.UUID) int {
	return bytes.Compare(left[:], right[:])
}
