package search

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

type fakeComicSeriesRepo struct {
	series    []catalog.ComicSeries
	summaries map[uuid.UUID][]catalog.ComicSeriesIssueSummary
}

func (f *fakeComicSeriesRepo) ListComicSeriesForIndex(
	_ context.Context,
	libraryID uuid.UUID,
	afterID uuid.UUID,
	limit int,
) ([]catalog.ComicSeries, error) {
	var out []catalog.ComicSeries
	past := afterID == uuid.Nil
	for _, s := range f.series {
		if s.LibraryID != libraryID {
			continue
		}
		if !past {
			if s.ID == afterID {
				past = true
			}
			continue
		}
		out = append(out, s)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (f *fakeComicSeriesRepo) ListComicSeriesIssueSummaries(
	_ context.Context,
	seriesIDs []uuid.UUID,
) (map[uuid.UUID][]catalog.ComicSeriesIssueSummary, error) {
	out := make(map[uuid.UUID][]catalog.ComicSeriesIssueSummary, len(seriesIDs))
	for _, id := range seriesIDs {
		out[id] = f.summaries[id]
	}
	return out, nil
}

func (f *fakeComicSeriesRepo) ListComicSeriesByIDs(_ context.Context, ids []uuid.UUID) ([]catalog.ComicSeries, error) {
	byID := make(map[uuid.UUID]catalog.ComicSeries, len(f.series))
	for _, s := range f.series {
		byID[s.ID] = s
	}
	out := make([]catalog.ComicSeries, 0, len(ids))
	for _, id := range ids {
		if s, ok := byID[id]; ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func TestComicSeriesIndexSearchAndResync(t *testing.T) {
	ctx := context.Background()
	libID := uuid.Must(uuid.NewV7())
	otherLibID := uuid.Must(uuid.NewV7())
	repo := &fakeComicSeriesRepo{series: []catalog.ComicSeries{
		{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "The Punisher", SortName: "the punisher", Publisher: "Marvel"},
		{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Punisher Max", SortName: "punisher max", Publisher: "Marvel"},
		{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Берсерк", LocalizedName: "Berserk", SortName: "берсерк", Publisher: "Dark Horse"},
		{ID: uuid.Must(uuid.NewV7()), LibraryID: otherLibID, Name: "Punisher (DC)", SortName: "punisher dc", Publisher: "Marvel"},
	}}
	// UUIDv7 почти монотонны, но фейк сортирует порядок вставки — отсортируем по ID.
	for i := 0; i < len(repo.series); i++ {
		for j := i + 1; j < len(repo.series); j++ {
			if repo.series[j].ID.String() < repo.series[i].ID.String() {
				repo.series[i], repo.series[j] = repo.series[j], repo.series[i]
			}
		}
	}

	index, created, err := OpenComicSeriesIndex(filepath.Join(t.TempDir(), "comics.bleve"), repo)
	if err != nil || !created {
		t.Fatalf("OpenComicSeriesIndex() created=%v err=%v", created, err)
	}
	defer index.Close()

	if err := index.SyncLibrary(ctx, libID); err != nil {
		t.Fatalf("SyncLibrary() error = %v", err)
	}
	if err := index.SyncLibrary(ctx, otherLibID); err != nil {
		t.Fatalf("SyncLibrary(other) error = %v", err)
	}

	ids, total, hasMore, err := index.Search(ctx, catalog.ComicSeriesQuery{Search: "puni", PageSize: 10})
	if err != nil || total != 3 || hasMore {
		t.Fatalf("Search(puni) total=%d hasMore=%v err=%v", total, hasMore, err)
	}
	// Релевантность: "Punisher Max" и "The Punisher" релевантнее, чем другие библиотеки — все 3 найдены.
	_ = ids

	ids, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID},
		Publisher:  "Marvel",
		Search:     "punisher",
		PageSize:   1,
		Page:       1,
	})
	if err != nil || total != 2 || len(ids) != 1 {
		t.Fatalf("Search(punisher, Marvel) total=%d len=%d err=%v", total, len(ids), err)
	}

	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{libID}, Search: "берсер"})
	if err != nil || total != 1 {
		t.Fatalf("Search(берсер) total=%d err=%v", total, err)
	}
	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{libID}, Search: "Berserk"})
	if err != nil || total != 1 {
		t.Fatalf("Search(Berserk) total=%d err=%v", total, err)
	}

	// Фильтр по папке серии (точный и рекурсивный) и точный издатель.
	repo.series = append(repo.series,
		catalog.ComicSeries{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Root OneShot", SortName: "root oneshot", FolderPath: ""},
		catalog.ComicSeries{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Batman", SortName: "batman", FolderPath: "DC/Batman", Publisher: "DC"},
		catalog.ComicSeries{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Batman Beyond", SortName: "batman beyond", FolderPath: "DC/Batman/Beyond", Publisher: "DC Comics"},
		catalog.ComicSeries{ID: uuid.Must(uuid.NewV7()), LibraryID: libID, Name: "Unknown Pub", SortName: "unknown pub", FolderPath: "Manga/Unknown", Publisher: ""},
	)
	if err := index.SyncLibrary(ctx, libID); err != nil {
		t.Fatalf("SyncLibrary(folders) error = %v", err)
	}
	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID}, FilterByFolder: true, FolderPath: "",
	})
	if err != nil || total != 4 {
		t.Fatalf("Search(root folder) total=%d err=%v, want 4", total, err)
	}
	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID}, FilterByFolder: true, FolderPath: "DC/Batman",
	})
	if err != nil || total != 1 {
		t.Fatalf("Search(DC/Batman exact) total=%d err=%v, want 1", total, err)
	}
	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID}, FilterByFolder: true, FolderPath: "DC/Batman", IncludeSubfolders: true,
	})
	if err != nil || total != 2 {
		t.Fatalf("Search(DC/Batman subtree) total=%d err=%v, want 2", total, err)
	}
	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID}, PublisherExact: "DC",
	})
	if err != nil || total != 1 {
		t.Fatalf("Search(PublisherExact=DC) total=%d err=%v, want 1", total, err)
	}
	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID}, EmptyPublisher: true,
	})
	if err != nil || total != 2 {
		t.Fatalf("Search(EmptyPublisher) total=%d err=%v, want 2", total, err)
	}

	// Повторная синхронизация после удаления серии убирает её из индекса.
	repo.series = repo.series[:1]
	if err := index.SyncLibrary(ctx, libID); err != nil {
		t.Fatalf("second SyncLibrary() error = %v", err)
	}
	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{libID}, Search: "берсер"})
	if err != nil || total != 0 {
		t.Fatalf("after resync Search(берсер) total=%d err=%v", total, err)
	}
}

func TestComicSeriesIndexFacetsAndReadingStatus(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	libID := uuid.Must(uuid.NewV7())
	mangaSeriesID := uuid.Must(uuid.NewV7())
	comicSeriesID := uuid.Must(uuid.NewV7())
	issue1 := uuid.Must(uuid.NewV7())
	issue2 := uuid.Must(uuid.NewV7())
	issue3 := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())

	infoJSON, err := json.Marshal(map[string]any{
		"writer":     "Eiichiro Oda",
		"characters": "Monkey D. Luffy",
		"storyArc":   "East Blue",
		"penciller":  "Eiichiro Oda",
	})
	if err != nil {
		t.Fatal(err)
	}
	comicInfoJSON, err := json.Marshal(map[string]any{
		"writer":     "Garth Ennis",
		"characters": "Billy Butcher",
	})
	if err != nil {
		t.Fatal(err)
	}

	repo := &fakeComicSeriesRepo{
		series: []catalog.ComicSeries{
			{ID: mangaSeriesID, LibraryID: libID, Name: "One Piece", SortName: "one piece", Medium: catalog.ComicMediumManga, StartingYear: 1997},
			{ID: comicSeriesID, LibraryID: libID, Name: "The Boys", SortName: "the boys", Medium: catalog.ComicMediumComic, StartingYear: 2006},
		},
		summaries: map[uuid.UUID][]catalog.ComicSeriesIssueSummary{
			mangaSeriesID: {
				{SeriesID: mangaSeriesID, PublicationID: issue1, Medium: catalog.ComicMediumManga, Publisher: "Shueisha", Volume: "1", IssueKind: catalog.ComicIssueRegular, Available: true, ComicInfoJSON: string(infoJSON)},
				{SeriesID: mangaSeriesID, PublicationID: issue2, Medium: catalog.ComicMediumManga, Publisher: "Shueisha", Volume: "2", IssueKind: catalog.ComicIssueRegular, Available: true, ComicInfoJSON: string(infoJSON)},
			},
			comicSeriesID: {
				{SeriesID: comicSeriesID, PublicationID: issue3, Medium: catalog.ComicMediumComic, Publisher: "DC", IssueKind: catalog.ComicIssueRegular, Available: true, ComicInfoJSON: string(comicInfoJSON)},
			},
		},
	}
	sortSeriesByID(repo.series)

	index, _, err := OpenComicSeriesIndex(filepath.Join(t.TempDir(), "comics.bleve"), repo)
	if err != nil {
		t.Fatalf("OpenComicSeriesIndex() error = %v", err)
	}
	defer index.Close()

	readProvider := &fakeReadSetProvider{}
	readProvider.markRead(userID, issue1)
	index.SetReadSetProvider(readProvider)

	if err := index.SyncLibrary(ctx, libID); err != nil {
		t.Fatalf("SyncLibrary() error = %v", err)
	}

	// Статусы агрегируются по выпускам: одна глава прочитана из двух → серия «читается».
	_, total, _, err := index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID}, ReadingStatuses: []string{catalog.ReadingStatusReading}, ReaderID: userID,
	})
	if err != nil || total != 1 {
		t.Fatalf("Search(reading) total=%d err=%v, want 1", total, err)
	}
	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{libID}, HideRead: true, ReaderID: userID})
	if err != nil || total != 2 {
		t.Fatalf("Search(hideRead) total=%d err=%v, want 2 (ни одна серия не завершена)", total, err)
	}

	// Дочитываем серию целиком → hideRead скрывает её, а done находит только её.
	readProvider.markRead(userID, issue2)
	if err := index.IndexSeries(ctx, mangaSeriesID); err != nil {
		t.Fatalf("IndexSeries() error = %v", err)
	}
	ids, total, _, err := index.Search(ctx, catalog.ComicSeriesQuery{LibraryIDs: []uuid.UUID{libID}, HideRead: true, ReaderID: userID})
	if err != nil || total != 1 || ids[0] != comicSeriesID {
		t.Fatalf("Search(hideRead) после дочитывания ids=%v total=%d err=%v", ids, total, err)
	}
	ids, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID}, ReadingStatuses: []string{catalog.ReadingStatusDone}, ReaderID: userID,
	})
	if err != nil || total != 1 || ids[0] != mangaSeriesID {
		t.Fatalf("Search(done) ids=%v total=%d err=%v", ids, total, err)
	}

	// Фильтры по полям выпусков и medium на уровне серии.
	ids, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID}, Comic: catalog.ComicIssueFilter{Characters: []string{"luffy"}},
	})
	if err != nil || total != 1 || ids[0] != mangaSeriesID {
		t.Fatalf("Search(character=luffy) ids=%v total=%d err=%v", ids, total, err)
	}
	_, total, _, err = index.Search(ctx, catalog.ComicSeriesQuery{
		LibraryIDs: []uuid.UUID{libID}, Medium: catalog.ComicMediumComic,
	})
	if err != nil || total != 1 {
		t.Fatalf("Search(medium=comic) total=%d err=%v", total, err)
	}

	// Фасет серий возвращает издателей и авторов без книжных значений.
	writers, err := index.FilterValues(ctx, catalog.FilterValueQuery{Field: catalog.FilterValueComicWriters, LibraryID: libID, Limit: 10})
	if err != nil || len(writers.Items) != 2 {
		t.Fatalf("FilterValues(comicWriters) = %v err=%v", writers.Items, err)
	}
}

func sortSeriesByID(series []catalog.ComicSeries) {
	for i := 0; i < len(series); i++ {
		for j := i + 1; j < len(series); j++ {
			if series[j].ID.String() < series[i].ID.String() {
				series[i], series[j] = series[j], series[i]
			}
		}
	}
}

func TestAggregateComicSeriesStatusUsers(t *testing.T) {
	t.Parallel()

	userID := uuid.Must(uuid.NewV7())
	issue1 := uuid.Must(uuid.NewV7())
	issue2 := uuid.Must(uuid.NewV7())
	special := uuid.Must(uuid.NewV7())
	issues := []catalog.ComicSeriesIssueSummary{
		{PublicationID: issue1, IssueKind: catalog.ComicIssueRegular, Available: true},
		{PublicationID: issue2, IssueKind: catalog.ComicIssueRegular, Available: true},
		{PublicationID: special, IssueKind: catalog.ComicIssueSpecial, IsSpecial: true, Available: true},
	}
	// Прочитаны оба обычных выпуска, а спешл — нет: серия всё равно завершена.
	status := AggregateComicSeriesStatusUsers(issues, map[uuid.UUID]reading.StatusUsers{
		issue1: {Done: []uuid.UUID{userID}},
		issue2: {Done: []uuid.UUID{userID}},
	})
	if len(status.Done) != 1 || status.Done[0] != userID {
		t.Fatalf("AggregateComicSeriesStatusUsers() = %+v, want done", status)
	}
	// Серия без доступных выпусков не считается прочитанной.
	if empty := AggregateComicSeriesStatusUsers(nil, nil); len(empty.Done) != 0 {
		t.Fatalf("AggregateComicSeriesStatusUsers(empty) = %+v, want no done", empty)
	}
}
