package search

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
)

// fakeReadSetProvider — проекция «прочитано» в памяти.
type fakeReadSetProvider struct {
	readSet map[uuid.UUID]map[uuid.UUID]struct{} // user → publications
	calls   int
}

func (provider *fakeReadSetProvider) ReadSet(_ context.Context, userID uuid.UUID) (map[uuid.UUID]struct{}, error) {
	provider.calls++
	return provider.readSet[userID], nil
}

func (provider *fakeReadSetProvider) ReadUsersByPublications(
	_ context.Context,
	publicationIDs []uuid.UUID,
) (map[uuid.UUID][]uuid.UUID, error) {
	result := make(map[uuid.UUID][]uuid.UUID)
	for userID, publications := range provider.readSet {
		for _, publicationID := range publicationIDs {
			if _, ok := publications[publicationID]; ok {
				result[publicationID] = append(result[publicationID], userID)
			}
		}
	}
	return result, nil
}

func (provider *fakeReadSetProvider) ReadStatusSets(
	_ context.Context,
	userID uuid.UUID,
) (map[uuid.UUID]struct{}, map[uuid.UUID]struct{}, map[uuid.UUID]struct{}, error) {
	return nil, nil, provider.readSet[userID], nil
}

func (provider *fakeReadSetProvider) ReadStatusUsersByPublications(
	_ context.Context,
	publicationIDs []uuid.UUID,
) (map[uuid.UUID]reading.StatusUsers, error) {
	users := make(map[uuid.UUID]reading.StatusUsers)
	readUsers, _ := provider.ReadUsersByPublications(context.Background(), publicationIDs)
	for publicationID, list := range readUsers {
		users[publicationID] = reading.StatusUsers{Done: list}
	}
	return users, nil
}

func (provider *fakeReadSetProvider) markRead(userID, publicationID uuid.UUID) {
	if provider.readSet == nil {
		provider.readSet = make(map[uuid.UUID]map[uuid.UUID]struct{})
	}
	if provider.readSet[userID] == nil {
		provider.readSet[userID] = make(map[uuid.UUID]struct{})
	}
	provider.readSet[userID][publicationID] = struct{}{}
}

// TestSearchHideReadPushesReadSetDown проверяет маршрутизацию hideRead для
// SQLite-путей: read-set пользователя уходит pushdown'ом в листинги
// (browse — ListPublications, дефолтный browse — ListAvailableBrowseIDs).
func TestSearchHideReadPushesReadSetDown(t *testing.T) {
	t.Parallel()

	readID := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())
	provider := &fakeReadSetProvider{}
	provider.markRead(userID, readID)

	// Чистый browse → ListPublications с ExcludeIDs.
	repository := &fakePublicationRepository{page: catalog.PublicationPage{}}
	service := NewService(nil, repository, nil)
	service.SetReadSetProvider(provider)
	if _, err := service.Search(context.Background(), catalog.PublicationQuery{
		HideRead: true, ReaderID: userID, PageSize: 10,
	}); err != nil {
		t.Fatalf("Search(browse) error = %v", err)
	}
	if repository.listCalls != 1 {
		t.Fatalf("ListPublications calls = %d, want 1", repository.listCalls)
	}
	if len(repository.lastListQuery.ExcludeIDs) != 1 || repository.lastListQuery.ExcludeIDs[0] != readID {
		t.Fatalf("ExcludeIDs = %v, want [%s]", repository.lastListQuery.ExcludeIDs, readID)
	}

	// Дефолтный browse → ListAvailableBrowseIDs с ExcludeIDs.
	repository = &fakePublicationRepository{browsePage: catalog.AvailableBrowsePage{}}
	service = NewService(nil, repository, nil)
	service.SetReadSetProvider(provider)
	if _, err := service.Search(context.Background(), catalog.PublicationQuery{
		Availability: availabilityValue, HideRead: true, ReaderID: userID, PageSize: 10,
	}); err != nil {
		t.Fatalf("Search(default browse) error = %v", err)
	}
	if repository.browseCalls != 1 {
		t.Fatalf("ListAvailableBrowseIDs calls = %d, want 1", repository.browseCalls)
	}
	if len(repository.lastBrowseQuery.ExcludeIDs) != 1 || repository.lastBrowseQuery.ExcludeIDs[0] != readID {
		t.Fatalf("browse ExcludeIDs = %v, want [%s]", repository.lastBrowseQuery.ExcludeIDs, readID)
	}
}

// TestSearchHideReadWithoutProviderIsIgnored: сборка без users-базы —
// фильтр молча отключается (Warn в журнале), поиск работает.
func TestSearchHideReadWithoutProviderIsIgnored(t *testing.T) {
	t.Parallel()

	repository := &fakePublicationRepository{page: catalog.PublicationPage{}}
	service := NewService(nil, repository, nil)
	if _, err := service.Search(context.Background(), catalog.PublicationQuery{
		HideRead: true, ReaderID: uuid.Must(uuid.NewV7()), PageSize: 10,
	}); err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(repository.lastListQuery.ExcludeIDs) != 0 {
		t.Fatalf("ExcludeIDs = %v, want empty", repository.lastListQuery.ExcludeIDs)
	}
}

// TestSearchHideReadBlevePath проверяет MustNot-фильтр readUsers на
// Bleve-пути: прочитанное пользователем исчезает из его выдачи и остаётся
// в выдаче других.
func TestSearchHideReadBlevePath(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "search.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	userA := uuid.Must(uuid.NewV7())
	userB := uuid.Must(uuid.NewV7())
	now := time.Now().UTC()
	readBook := testPublication(libraryID, "Возвышение Хоруса", "Дэн Абнетт", "ru", "fb2", now)
	unreadBook := testPublication(libraryID, "Ложные боги", "Грэм Макнилл", "ru", "fb2", now.Add(time.Second))

	ctx := context.Background()
	if err := engine.BeginLibrarySync(ctx, libraryID); err != nil {
		t.Fatalf("BeginLibrarySync() error = %v", err)
	}
	// Декорация: readBook прочитана пользователем A.
	if err := engine.IndexPublicationWithReaders(readBook, []uuid.UUID{userA}); err != nil {
		t.Fatalf("IndexPublicationWithReaders() error = %v", err)
	}
	if err := engine.IndexPublication(unreadBook); err != nil {
		t.Fatalf("IndexPublication() error = %v", err)
	}
	if err := engine.EndLibrarySync(); err != nil {
		t.Fatalf("EndLibrarySync() error = %v", err)
	}

	searchIDs := func(readerID uuid.UUID) []uuid.UUID {
		t.Helper()
		query := catalog.PublicationQuery{
			Search: "Хоруса", Sort: catalog.PublicationSortID, PageSize: 10,
			HideRead: true, ReaderID: readerID,
		}
		if err := catalog.NormalizePublicationQuery(&query); err != nil {
			t.Fatalf("NormalizePublicationQuery() error = %v", err)
		}
		ids, _, err := engine.Search(ctx, query)
		if err != nil {
			t.Fatalf("Search() error = %v", err)
		}
		return ids
	}

	if ids := searchIDs(userA); len(ids) != 0 {
		t.Fatalf("userA ids = %v, want empty (book is read)", ids)
	}
	if ids := searchIDs(userB); len(ids) != 1 || ids[0] != readBook.ID {
		t.Fatalf("userB ids = %v, want [%s]", ids, readBook.ID)
	}

	// Точечное обновление: userB дочитал книгу — документ перезаписан,
	// выдача userB пустеет без полного реиндекса.
	readBook.File = nil
	if err := engine.UpdatePublication(readBook, []uuid.UUID{userA, userB}); err != nil {
		t.Fatalf("UpdatePublication() error = %v", err)
	}
	if ids := searchIDs(userB); len(ids) != 0 {
		t.Fatalf("userB ids after update = %v, want empty", ids)
	}
	if ids := searchIDs(uuid.Must(uuid.NewV7())); len(ids) != 1 {
		t.Fatalf("other user ids = %v, want the book", ids)
	}
}

// TestSearchHideReadSchemaMismatch: индекс старой схемы (без readUsers)
// отвечает понятной ошибкой 409-класса вместо молча неверной выдачи.
func TestSearchHideReadSchemaMismatch(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "search.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()
	engine.schemaHasReadUsers = false // индекс, созданный старой версией

	query := catalog.PublicationQuery{
		Search: "Хоруса", Sort: catalog.PublicationSortID, PageSize: 10,
		HideRead: true, ReaderID: uuid.Must(uuid.NewV7()),
	}
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	if _, _, err := engine.Search(context.Background(), query); !errors.Is(err, ErrIndexSchemaMismatchReadUsers) {
		t.Fatalf("Search() error = %v, want ErrIndexSchemaMismatchReadUsers", err)
	}
}

// TestSearchHideReadForcesBleveForHugeReadSet: read-set сверх лимита
// pushdown переводит даже browse-запрос на Bleve-путь (MustNot readUsers
// не деградирует от размера множества).
func TestSearchHideReadForcesBleveForHugeReadSet(t *testing.T) {
	t.Parallel()

	provider := &fakeReadSetProvider{readSet: map[uuid.UUID]map[uuid.UUID]struct{}{}}
	userID := uuid.Must(uuid.NewV7())
	hugeSet := make(map[uuid.UUID]struct{}, maxReadSetPushdown+1)
	for index := 0; index <= maxReadSetPushdown; index++ {
		hugeSet[uuid.Must(uuid.NewV7())] = struct{}{}
	}
	provider.readSet[userID] = hugeSet

	// engine == nil: если маршрутизация ошибочно оставит запрос на
	// SQLite-пути, он «успешно» вернётся из fake-репозитория; правильный
	// путь упадёт на nil-движке — ловим это recover'ом как признак.
	repository := &fakePublicationRepository{page: catalog.PublicationPage{}}
	service := NewService(nil, repository, nil)
	service.SetReadSetProvider(provider)

	defer func() {
		if recover() == nil {
			t.Fatal("huge read-set browse query did not reach the Bleve path")
		}
		if repository.listCalls != 0 {
			t.Fatalf("ListPublications calls = %d, want 0 (Bleve path expected)", repository.listCalls)
		}
	}()
	_, _ = service.Search(context.Background(), catalog.PublicationQuery{
		HideRead: true, ReaderID: userID, PageSize: 10,
	})
}

// TestReadUsersChangedUpdatesDocument: нотификация от reading-сервиса
// перезаписывает документ публикации декорацией из провайдера.
func TestReadUsersChangedUpdatesDocument(t *testing.T) {
	t.Parallel()

	engine, err := Open(filepath.Join(t.TempDir(), "search.bleve"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer engine.Close()

	libraryID := uuid.Must(uuid.NewV7())
	userID := uuid.Must(uuid.NewV7())
	publication := testPublication(libraryID, "Возвышение Хоруса", "Дэн Абнетт", "ru", "fb2", time.Now().UTC())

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

	provider := &fakeReadSetProvider{}
	provider.markRead(userID, publication.ID)
	repository := &fakePublicationRepository{
		byIDs: map[uuid.UUID]catalog.Publication{publication.ID: publication},
	}
	service := NewService(engine, repository, nil)
	service.SetReadSetProvider(provider)

	service.ReadUsersChanged(ctx, publication.ID)

	query := catalog.PublicationQuery{
		Search: "Хоруса", Sort: catalog.PublicationSortID, PageSize: 10,
		HideRead: true, ReaderID: userID,
	}
	if err := catalog.NormalizePublicationQuery(&query); err != nil {
		t.Fatalf("NormalizePublicationQuery() error = %v", err)
	}
	ids, _, err := engine.Search(ctx, query)
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("ids = %v, want empty after read notification", ids)
	}

	// Исчезнувшая из каталога публикация — тихий no-op.
	repository.byIDs = map[uuid.UUID]catalog.Publication{}
	service.ReadUsersChanged(ctx, uuid.Must(uuid.NewV7()))
}
