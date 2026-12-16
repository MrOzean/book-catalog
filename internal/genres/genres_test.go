package genres_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	catalogsqlite "bookcatalog/internal/catalog/sqlite"
	"bookcatalog/internal/genres"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

type testEnv struct {
	ctx      context.Context
	catalog  *sqlite.DB
	genresDB *sqlite.DB
	service  *genres.Service
	library  catalog.Library
	pubs     *catalogsqlite.PublicationStore
}

func setupGenresTest(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	tempDir := t.TempDir()
	catalogDB, err := sqlite.Open(filepath.Join(tempDir, "catalog.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open(catalog) error = %v", err)
	}
	t.Cleanup(func() { _ = catalogDB.Close() })
	if err := storage.MigrateCatalog(ctx, catalogDB); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}
	genresDB, err := sqlite.Open(filepath.Join(tempDir, "genres.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open(genres) error = %v", err)
	}
	t.Cleanup(func() { _ = genresDB.Close() })
	if err := storage.MigrateGenres(ctx, genresDB); err != nil {
		t.Fatalf("MigrateGenres() error = %v", err)
	}
	if err := genres.Seed(ctx, genresDB); err != nil {
		t.Fatalf("Seed() error = %v", err)
	}
	service, err := genres.NewService(genresDB, catalogDB)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	libraryStore := catalogsqlite.NewLibraryStore(catalogDB)
	library := catalog.Library{
		ID:         uuid.Must(uuid.NewV7()),
		Name:       "Genres",
		Kind:       catalog.LibraryKindBooks,
		SourceType: catalog.SourceTypeFolder,
		RootPath:   filepath.Join(tempDir, "library"),
		Enabled:    true,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	if err := libraryStore.Create(ctx, library); err != nil {
		t.Fatalf("Create(library) error = %v", err)
	}
	pubs := catalogsqlite.NewPublicationStore(catalogDB)
	pubs.SetGenreResolver(service)
	return &testEnv{ctx: ctx, catalog: catalogDB, genresDB: genresDB, service: service, library: library, pubs: pubs}
}

func (env *testEnv) importPublication(t *testing.T, key string, values []string) catalog.Publication {
	t.Helper()
	session, err := env.pubs.BeginImport(env.ctx, env.library.ID)
	if err != nil {
		t.Fatalf("BeginImport() error = %v", err)
	}
	publication := catalog.Publication{
		LibraryID:     env.library.ID,
		SourceItemKey: key,
		Title:         "Book " + key,
		Genres:        values,
	}
	if err := session.AddPublication(env.ctx, publication); err != nil {
		t.Fatalf("AddPublication() error = %v", err)
	}
	if err := session.Commit(env.ctx); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}
	page, err := env.pubs.ListPublications(env.ctx, catalog.PublicationQuery{LibraryIDs: []uuid.UUID{env.library.ID}, PageSize: 10})
	if err != nil {
		t.Fatalf("ListPublications() error = %v", err)
	}
	for _, item := range page.Items {
		if item.SourceItemKey == key {
			return item
		}
	}
	t.Fatalf("publication %q not found after import", key)
	return catalog.Publication{}
}

func TestSeedDictionaryAndResolve(t *testing.T) {
	env := setupGenresTest(t)
	dictionary, err := env.service.GetDictionary(env.ctx)
	if err != nil {
		t.Fatalf("GetDictionary() error = %v", err)
	}
	if len(dictionary.Groups) != 24 {
		t.Fatalf("groups = %d, want 24", len(dictionary.Groups))
	}
	total := 0
	for _, group := range dictionary.Groups {
		total += len(group.Genres)
	}
	if total != 275 {
		t.Fatalf("genres = %d, want 275", total)
	}
	if len(dictionary.Languages) < 2 || dictionary.Languages[0] != "ru" || dictionary.Languages[1] != "en" {
		t.Errorf("languages = %v, want ru/en first", dictionary.Languages)
	}
	cases := map[string]string{
		"sf_action": "sf_action",
		"SF_ACTION": "sf_action",
		"Боевая фантастика и фэнтези":      "sf_action",
		"  боевая   фантастика и фэнтези ": "sf_action",
		"Action SF & fantasy": "sf_action",
		"popadanec":           "popadancy",
		"adv_western":         "adv_indian",
		"sci_physchem":        "sci_chem",
		"Биографии и мемуары": "nonf_biography",
	}
	for input, want := range cases {
		got, ok := env.service.Resolve(input)
		if !ok || got != want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", input, got, ok, want)
		}
	}
	if _, ok := env.service.Resolve("фанфик имени меня"); ok {
		t.Error("unknown raw value unexpectedly resolved")
	}
}

func TestImportResolvesAliasesAndKeepsRawSearchable(t *testing.T) {
	env := setupGenresTest(t)
	pub := env.importPublication(t, "a.fb2", []string{"Боевая фантастика и фэнтези", "Фанфик имени меня", "sf"})
	if len(pub.Genres) != 3 || pub.Genres[0] != "sf" && pub.Genres[1] != "sf" {
		// Ожидаем канонические ID и сырьё; порядок канонических — по genre_id.
	}
	has := func(values []string, want string) bool {
		for _, value := range values {
			if value == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"sf_action", "sf", "Фанфик имени меня"} {
		if !has(pub.Genres, want) {
			t.Errorf("Genres = %v, want %q", pub.Genres, want)
		}
	}

	query := catalog.PublicationQuery{LibraryIDs: []uuid.UUID{env.library.ID}, Genres: []string{genres.Normalize("фанфик имени меня")}, PageSize: 10}
	page, err := env.pubs.ListPublications(env.ctx, query)
	if err != nil {
		t.Fatalf("ListPublications(raw filter) error = %v", err)
	}
	if len(page.Items) != 1 {
		t.Errorf("raw genre filter items = %d, want 1", len(page.Items))
	}
	canonicalQuery := catalog.PublicationQuery{LibraryIDs: []uuid.UUID{env.library.ID}, Genres: []string{"sf_action"}, PageSize: 10}
	page, err = env.pubs.ListPublications(env.ctx, canonicalQuery)
	if err != nil {
		t.Fatalf("ListPublications(canonical filter) error = %v", err)
	}
	if len(page.Items) != 1 {
		t.Errorf("canonical genre filter items = %d, want 1", len(page.Items))
	}

	stats, err := env.pubs.LibraryStats(env.ctx, env.library.ID)
	if err != nil {
		t.Fatalf("LibraryStats() error = %v", err)
	}
	foundRaw := false
	for _, stat := range stats.Genres {
		if stat.Name == "Фанфик имени меня" && stat.Count == 1 {
			foundRaw = true
		}
	}
	if !foundRaw {
		t.Errorf("stats.Genres = %+v, want raw genre", stats.Genres)
	}

	rawPage, err := env.service.ListRawGenres(env.ctx, genres.RawGenreQuery{Search: "фанфик"})
	if err != nil {
		t.Fatalf("ListRawGenres() error = %v", err)
	}
	if rawPage.Total != 1 || len(rawPage.Items) != 1 || rawPage.Items[0].Publications != 1 {
		t.Fatalf("ListRawGenres() = %+v, want one raw with one publication", rawPage)
	}

	rawID := rawPage.Items[0].ID
	alias, norms, err := env.service.AssignRawGenre(env.ctx, rawID, "prose")
	if err != nil {
		t.Fatalf("AssignRawGenre() error = %v", err)
	}
	if alias.GenreID != "prose" || alias.Origin != "custom" {
		t.Errorf("alias = %+v", alias)
	}
	if _, err := env.service.RemapValues(env.ctx, norms, nil); err != nil {
		t.Fatalf("RemapValues() error = %v", err)
	}
	reloaded, err := env.pubs.ListPublicationsByIDs(env.ctx, []uuid.UUID{pub.ID})
	if err != nil || len(reloaded) != 1 {
		t.Fatalf("ListPublicationsByIDs() = %v, %v", reloaded, err)
	}
	if !has(reloaded[0].Genres, "prose") || has(reloaded[0].Genres, "Фанфик имени меня") {
		t.Errorf("Genres after assign = %v, want prose instead of raw", reloaded[0].Genres)
	}
	rawAfter, err := env.service.ListRawGenres(env.ctx, genres.RawGenreQuery{})
	if err != nil {
		t.Fatalf("ListRawGenres() after assign error = %v", err)
	}
	if rawAfter.Total != 0 {
		t.Errorf("raw genres after assign = %+v, want none", rawAfter)
	}

	// Отключение/удаление алиаса возвращает значение в сырьё.
	if _, err := env.service.DeleteAlias(env.ctx, alias.ID); err != nil {
		t.Fatalf("DeleteAlias() error = %v", err)
	}
	if _, err := env.service.RemapValues(env.ctx, norms, nil); err != nil {
		t.Fatalf("RemapValues() after delete error = %v", err)
	}
	reloaded, _ = env.pubs.ListPublicationsByIDs(env.ctx, []uuid.UUID{pub.ID})
	if len(reloaded) != 1 || !has(reloaded[0].Genres, "Фанфик имени меня") || has(reloaded[0].Genres, "prose") {
		t.Errorf("Genres after alias delete = %+v, want raw back", reloaded)
	}
}

func TestBackfillLegacyGenres(t *testing.T) {
	env := setupGenresTest(t)
	pub := env.importPublication(t, "legacy.fb2", nil)
	if _, err := env.catalog.Writer().ExecContext(env.ctx, `
		UPDATE publications SET genres = ? WHERE id = ?
	`, `["sf_action","Неведомый жанр"]`, encodeUUIDForTest(pub.ID)); err != nil {
		t.Fatalf("set legacy genres error = %v", err)
	}
	count, err := env.service.BackfillCatalog(env.ctx, nil)
	if err != nil {
		t.Fatalf("BackfillCatalog() error = %v", err)
	}
	if count != 1 {
		t.Errorf("BackfillCatalog() count = %d, want 1", count)
	}
	reloaded, err := env.pubs.ListPublicationsByIDs(env.ctx, []uuid.UUID{pub.ID})
	if err != nil || len(reloaded) != 1 {
		t.Fatalf("ListPublicationsByIDs() = %v, %v", reloaded, err)
	}
	genresList := reloaded[0].Genres
	if len(genresList) != 2 || genresList[0] != "sf_action" || genresList[1] != "Неведомый жанр" {
		t.Errorf("Genres after backfill = %v, want [sf_action Неведомый жанр]", genresList)
	}
	var legacy string
	if err := env.catalog.Reader().QueryRowContext(env.ctx, `SELECT genres FROM publications WHERE id = ?`, encodeUUIDForTest(pub.ID)).Scan(&legacy); err != nil {
		t.Fatalf("query legacy genres error = %v", err)
	}
	if legacy != "[]" {
		t.Errorf("legacy genres = %q, want []", legacy)
	}
	// Повторный запуск идемпотентен.
	count, err = env.service.BackfillCatalog(env.ctx, nil)
	if err != nil || count != 0 {
		t.Errorf("second BackfillCatalog() = %d, %v; want 0, nil", count, err)
	}
}

func TestSeedPreservesEditedBuiltinAlias(t *testing.T) {
	env := setupGenresTest(t)
	page, err := env.service.ListAliases(env.ctx, genres.AliasQuery{Search: "боевая фантастика и фэнтези"})
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("ListAliases() = %+v, %v", page, err)
	}
	builtin := page.Items[0]
	if builtin.Origin != "builtin" {
		t.Fatalf("alias origin = %q, want builtin", builtin.Origin)
	}
	newAlias := "Особый алиас"
	if _, _, err := env.service.UpdateAlias(env.ctx, genres.UpdateAliasInput{ID: builtin.ID, Alias: &newAlias}); err != nil {
		t.Fatalf("UpdateAlias(builtin) error = %v", err)
	}
	if err := genres.Seed(env.ctx, env.genresDB); err != nil {
		t.Fatalf("re-Seed() error = %v", err)
	}
	if err := env.service.ReloadCache(env.ctx); err != nil {
		t.Fatalf("ReloadCache() error = %v", err)
	}
	page, err = env.service.ListAliases(env.ctx, genres.AliasQuery{Search: newAlias})
	if err != nil || len(page.Items) != 1 || page.Items[0].AliasNorm != genres.Normalize(newAlias) {
		t.Errorf("edited builtin alias after reseed = %+v, %v", page, err)
	}
	if id, ok := env.service.Resolve(newAlias); !ok || id != "sf_action" {
		t.Errorf("Resolve(edited alias) = %q, %v", id, ok)
	}
	// Старый алиас встроенным не воскресает: он остался заменённым строкой.
	page, err = env.service.ListAliases(env.ctx, genres.AliasQuery{Search: "боевая фантастика и фэнтези"})
	if err != nil {
		t.Fatalf("ListAliases(old) error = %v", err)
	}
	if page.Total != 0 {
		t.Errorf("old builtin alias unexpectedly resurrected: %+v", page)
	}
}

func TestCustomGenreCRUDAndUniqueAlias(t *testing.T) {
	env := setupGenresTest(t)
	record, err := env.service.CreateGenre(env.ctx, genres.CreateGenreInput{
		ID: "webnovel", GroupID: "group:prose", Order: 999,
		Names: map[string]string{"ru": "Веб-роман", "en": "Web novel"},
	})
	if err != nil {
		t.Fatalf("CreateGenre() error = %v", err)
	}
	if record.Origin != "custom" || record.Names["ru"] != "Веб-роман" {
		t.Errorf("CreateGenre() = %+v", record)
	}
	record, err = env.service.UpdateGenre(env.ctx, genres.UpdateGenreInput{
		ID: "webnovel", RemoveNames: []string{"en"},
	})
	if err != nil {
		t.Fatalf("UpdateGenre(remove en) error = %v", err)
	}
	if _, exists := record.Names["en"]; exists {
		t.Errorf("UpdateGenre(remove en) left en name: %+v", record)
	}
	if _, ok := env.service.Resolve("Веб-роман"); ok {
		t.Error("custom genre name must not become an alias automatically")
	}
	alias, _, err := env.service.CreateAlias(env.ctx, "Веб-роман", "webnovel")
	if err != nil {
		t.Fatalf("CreateAlias() error = %v", err)
	}
	if id, ok := env.service.Resolve("веб-роман"); !ok || id != "webnovel" {
		t.Errorf("Resolve(alias) = %q, %v; want webnovel", id, ok)
	}
	if _, _, err := env.service.CreateAlias(env.ctx, "Web Novel", "webnovel"); err != nil {
		t.Fatalf("CreateAlias(second) error = %v", err)
	}
	if _, _, err := env.service.CreateAlias(env.ctx, "web novel", "prose"); err == nil {
		t.Error("duplicate alias creation unexpectedly succeeded")
	}
	if _, err := env.service.DeleteGenre(env.ctx, "webnovel"); err != nil {
		t.Errorf("DeleteGenre(custom) error = %v", err)
	}
	if _, err := env.service.DeleteGenre(env.ctx, "sf_action"); err == nil {
		t.Error("builtin genre deletion unexpectedly succeeded")
	}
	_ = alias
}

func TestGroupCRUDAndAdminCatalog(t *testing.T) {
	env := setupGenresTest(t)
	group, err := env.service.CreateGroup(env.ctx, genres.CreateGroupInput{
		ID: "group:web", Order: 999,
		Names: map[string]string{"ru": "Сеть", "en": "Web"},
	})
	if err != nil {
		t.Fatalf("CreateGroup() error = %v", err)
	}
	if group.Origin != "custom" || group.Names["ru"] != "Сеть" {
		t.Errorf("CreateGroup() = %+v", group)
	}
	if _, err := env.service.CreateGroup(env.ctx, genres.CreateGroupInput{
		ID: "group:web", Names: map[string]string{"ru": "Дубль"},
	}); err == nil {
		t.Error("duplicate group creation unexpectedly succeeded")
	}
	order := 1
	updated, err := env.service.UpdateGroup(env.ctx, genres.UpdateGroupInput{
		ID: "group:web", Order: &order, Names: map[string]string{"ru": "Паутина"},
	})
	if err != nil {
		t.Fatalf("UpdateGroup() error = %v", err)
	}
	if updated.Order != 1 || updated.Names["ru"] != "Паутина" {
		t.Errorf("UpdateGroup() = %+v", updated)
	}
	updated, err = env.service.UpdateGroup(env.ctx, genres.UpdateGroupInput{
		ID: "group:web", RemoveNames: []string{"en"},
	})
	if err != nil {
		t.Fatalf("UpdateGroup(remove en) error = %v", err)
	}
	if _, exists := updated.Names["en"]; exists {
		t.Errorf("UpdateGroup(remove en) left en name: %+v", updated)
	}
	if _, err := env.service.UpdateGroup(env.ctx, genres.UpdateGroupInput{
		ID: "group:web", RemoveNames: []string{"ru"},
	}); err == nil {
		t.Error("removing last group name unexpectedly succeeded")
	}
	if _, err := env.service.CreateGenre(env.ctx, genres.CreateGenreInput{
		ID: "web_lit", GroupID: "group:web", Names: map[string]string{"ru": "Веб-литература"},
	}); err != nil {
		t.Fatalf("CreateGenre() in custom group error = %v", err)
	}
	if err := env.service.DeleteGroup(env.ctx, "group:web"); err == nil {
		t.Error("deleting non-empty group unexpectedly succeeded")
	}
	if _, err := env.service.DeleteGenre(env.ctx, "web_lit"); err != nil {
		t.Fatalf("DeleteGenre() error = %v", err)
	}
	if err := env.service.DeleteGroup(env.ctx, "group:web"); err != nil {
		t.Fatalf("DeleteGroup() error = %v", err)
	}
	if err := env.service.DeleteGroup(env.ctx, "group:prose"); err == nil {
		t.Error("deleting builtin group unexpectedly succeeded")
	}
	catalog, err := env.service.GetAdminCatalog(env.ctx)
	if err != nil {
		t.Fatalf("GetAdminCatalog() error = %v", err)
	}
	if len(catalog.Groups) != 24 {
		t.Fatalf("admin catalog groups = %d, want 24", len(catalog.Groups))
	}
}

func TestAssignRawGenresValidatesAllBeforeMutation(t *testing.T) {
	env := setupGenresTest(t)
	env.importPublication(t, "a.fb2", []string{"Фанфик имени меня"})
	rawPage, err := env.service.ListRawGenres(env.ctx, genres.RawGenreQuery{})
	if err != nil || len(rawPage.Items) != 1 {
		t.Fatalf("ListRawGenres() = %+v, %v", rawPage, err)
	}
	if _, _, err := env.service.AssignRawGenres(env.ctx, []int64{rawPage.Items[0].ID, 99999}, "prose"); err == nil {
		t.Fatal("AssignRawGenres() with missing raw unexpectedly succeeded")
	}
	aliases, err := env.service.ListAliases(env.ctx, genres.AliasQuery{Search: "фанфик имени меня"})
	if err != nil {
		t.Fatalf("ListAliases() error = %v", err)
	}
	if aliases.Total != 0 {
		t.Errorf("partial assignment happened: %+v", aliases)
	}
	count, _, err := env.service.AssignRawGenres(env.ctx, []int64{rawPage.Items[0].ID}, "prose")
	if err != nil || count != 1 {
		t.Fatalf("AssignRawGenres() = %d, %v", count, err)
	}
}

func TestSeedPreservesEditedBuiltinNamesAndOrder(t *testing.T) {
	env := setupGenresTest(t)
	order := 77
	updated, err := env.service.UpdateGenre(env.ctx, genres.UpdateGenreInput{
		ID: "sf_action", Order: &order, Names: map[string]string{"ru": "Правленый жанр"},
	})
	if err != nil {
		t.Fatalf("UpdateGenre() error = %v", err)
	}
	if updated.Names["ru"] != "Правленый жанр" {
		t.Fatalf("UpdateGenre() = %+v", updated)
	}
	groupOrder := 88
	if _, err := env.service.UpdateGroup(env.ctx, genres.UpdateGroupInput{
		ID: "group:prose", Order: &groupOrder, Names: map[string]string{"ru": "Правленая группа"},
	}); err != nil {
		t.Fatalf("UpdateGroup() error = %v", err)
	}
	if err := genres.Seed(env.ctx, env.genresDB); err != nil {
		t.Fatalf("re-Seed() error = %v", err)
	}
	catalog, err := env.service.GetAdminCatalog(env.ctx)
	if err != nil {
		t.Fatalf("GetAdminCatalog() error = %v", err)
	}
	for _, group := range catalog.Groups {
		if group.ID == "group:prose" && (group.Names["ru"] != "Правленая группа" || group.Order != 88) {
			t.Errorf("edited group reset after reseed: %+v", group)
		}
		for _, genre := range group.Genres {
			if genre.ID == "sf_action" && (genre.Names["ru"] != "Правленый жанр" || genre.Order != 77) {
				t.Errorf("edited genre reset after reseed: %+v", genre)
			}
		}
	}
}

func encodeUUIDForTest(id uuid.UUID) []byte {
	return id[:]
}

var _ = sql.ErrNoRows
