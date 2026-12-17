package search

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// indexTestPublications индексирует публикации в отдельную библиотеку и
// возвращает движок с завершённой синхронизацией.
func indexTestPublications(t *testing.T, publications ...catalog.Publication) (*Engine, uuid.UUID) {
	t.Helper()
	engine, err := Open(filepath.Join(t.TempDir(), "relevance.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	libraryID := publications[0].LibraryID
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
	return engine, libraryID
}

func searchIDs(t *testing.T, engine *Engine, libraryID uuid.UUID, search string) []uuid.UUID {
	t.Helper()
	query := catalog.PublicationQuery{
		LibraryIDs: []uuid.UUID{libraryID},
		Search:     search,
		Sort:       catalog.PublicationSortRelevance,
		Order:      catalog.SortOrderDescending,
		PageSize:   50,
	}
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	ids, _, err := engine.Search(context.Background(), query)
	if err != nil {
		t.Fatalf("Search(%q) error = %v", search, err)
	}
	return ids
}

func positionOf(ids []uuid.UUID, id uuid.UUID) int {
	for index, got := range ids {
		if got == id {
			return index
		}
	}
	return -1
}

func TestEngineSearchExactTitleRanksAboveStemMatches(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	target := testPublication(libraryID, "Волки Кальи", "Стивен Кинг", "ru", "fb2", now)
	authorNoise := testPublication(libraryID, "Обычная книга", "Кали Автор", "ru", "fb2", now.Add(time.Second))
	titleNoise := testPublication(libraryID, "Кали", "Другой Автор", "ru", "fb2", now.Add(2*time.Second))
	kalym := testPublication(libraryID, "Калым", "Третий Автор", "ru", "fb2", now.Add(3*time.Second))
	keywordNoise := testPublication(libraryID, "Совсем другое название", "Четвёртый Автор", "ru", "fb2", now.Add(4*time.Second))
	keywordNoise.Keywords = []string{"кали"}

	engine, libraryID := indexTestPublications(t, target, authorNoise, titleNoise, kalym, keywordNoise)

	ids := searchIDs(t, engine, libraryID, "кальи")
	position := positionOf(ids, target.ID)
	if position != 0 {
		t.Fatalf("Search(кальи) target position = %d, want 0; ids = %v", position, ids)
	}
	for _, noise := range []catalog.Publication{authorNoise, titleNoise, kalym, keywordNoise} {
		if noisePosition := positionOf(ids, noise.ID); noisePosition != -1 && noisePosition < position {
			t.Errorf("noise %q outranks target: position = %d, target = %d", noise.Title, noisePosition, position)
		}
	}
}

func TestEngineSearchRequiresAllWords(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	king1 := testPublication(libraryID, "Волки Кальи", "Стивен Кинг", "ru", "fb2", now)
	king2 := testPublication(libraryID, "Волки Кальи. Том 2", "Стивен Кинг", "ru", "fb2", now.Add(time.Second))
	king3 := testPublication(libraryID, "Волки Кальи (другое издание)", "Кинг Стивен", "ru", "fb2", now.Add(2*time.Second))
	wolvesOnly := testPublication(libraryID, "Волки", "Другой Автор", "ru", "fb2", now.Add(3*time.Second))
	kaliOnly := testPublication(libraryID, "Кали", "Кали Автор", "ru", "fb2", now.Add(4*time.Second))
	bronzeHorseman := testPublication(libraryID, "Медный всадник", "Александр Пушкин", "ru", "fb2", now.Add(5*time.Second))
	bronzeOnly := testPublication(libraryID, "Медный", "Другой Автор", "ru", "fb2", now.Add(6*time.Second))
	horsemanOnly := testPublication(libraryID, "Всадник без головы", "Майн Рид", "ru", "fb2", now.Add(7*time.Second))

	engine, libraryID := indexTestPublications(t,
		king1, king2, king3, wolvesOnly, kaliOnly, bronzeHorseman, bronzeOnly, horsemanOnly,
	)

	wolvesIDs := searchIDs(t, engine, libraryID, "волки кальи")
	assertUUIDSet(t, wolvesIDs, []uuid.UUID{king1.ID, king2.ID, king3.ID})
	if position := positionOf(wolvesIDs, king1.ID); position != 0 {
		t.Errorf("Search(волки кальи) exact title position = %d, want 0; ids = %v", position, wolvesIDs)
	}

	fullIDs := searchIDs(t, engine, libraryID, "волки кальи стивен кинг")
	assertUUIDSet(t, fullIDs, []uuid.UUID{king1.ID, king2.ID, king3.ID})
	shortIDs := searchIDs(t, engine, libraryID, "волки кальи стивен")
	assertUUIDSet(t, shortIDs, []uuid.UUID{king1.ID, king2.ID, king3.ID})

	horsemanIDs := searchIDs(t, engine, libraryID, "медный всадник")
	assertUUIDSet(t, horsemanIDs, []uuid.UUID{bronzeHorseman.ID})
	if position := positionOf(horsemanIDs, bronzeHorseman.ID); position != 0 {
		t.Errorf("Search(медный всадник) position = %d, want 0", position)
	}
}

func TestEngineSearchIgnoresStopWordsInAndQuery(t *testing.T) {
	t.Parallel()

	libraryID := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	withConjunction := testPublication(libraryID, "Война и мир", "Лев Толстой", "ru", "fb2", now)
	withoutConjunction := testPublication(libraryID, "Война, мир", "Лев Толстой", "ru", "fb2", now.Add(time.Second))

	engine, libraryID := indexTestPublications(t, withConjunction, withoutConjunction)

	ids := searchIDs(t, engine, libraryID, "война и мир")
	assertUUIDSet(t, ids, []uuid.UUID{withConjunction.ID, withoutConjunction.ID})
}
