package readingsqlite

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/syncer"
)

type recordingBulkNotifier struct {
	mu        sync.Mutex
	single    []uuid.UUID
	bulkCalls [][]uuid.UUID
}

func (n *recordingBulkNotifier) ReadUsersChanged(_ context.Context, id uuid.UUID) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.single = append(n.single, id)
}

func (n *recordingBulkNotifier) ReadUsersBulkChanged(_ context.Context, ids []uuid.UUID) {
	n.mu.Lock()
	defer n.mu.Unlock()
	cp := append([]uuid.UUID(nil), ids...)
	n.bulkCalls = append(n.bulkCalls, cp)
}

func TestSeriesStatusServiceAndStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)
	userID := uuid.Must(uuid.NewV7())
	seriesID := uuid.Must(uuid.NewV7())
	issuePubID := uuid.Must(uuid.NewV7())

	var notifyCount int
	store.SetChangeNotifier(func(gotUser uuid.UUID) {
		if gotUser != userID {
			t.Errorf("notify userID = %s, want %s", gotUser, userID)
		}
		notifyCount++
	})
	service := reading.NewService(store, store, nil, 30*time.Minute)
	base := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)

	// Статус выпуска и read_marks для контроля независимости.
	if _, err := service.PutStatus(ctx, userID, reading.StatusInput{
		PublicationID: issuePubID, Status: reading.StatusDone, UpdatedAt: &base, DeviceID: "dev-issue",
	}); err != nil {
		t.Fatalf("PutStatus(issue done) error = %v", err)
	}
	var marksBefore int
	if err := store.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM read_marks WHERE user_id = ?`, sqlite.EncodeUUID(userID)).Scan(&marksBefore); err != nil || marksBefore != 1 {
		t.Fatalf("read_marks before = %d (err=%v), want 1", marksBefore, err)
	}
	notifyCount = 0

	// 1. Запись статуса серии.
	rec, err := service.PutSeriesStatus(ctx, userID, reading.SeriesStatusInput{
		SeriesID: seriesID, Status: " WANT ", DeviceID: "dev-1", UpdatedAt: &base,
	})
	if err != nil {
		t.Fatalf("PutSeriesStatus(want) error = %v", err)
	}
	if rec.Status != reading.StatusWant || rec.SeriesID != seriesID || rec.HLC == "" || rec.DeviceID != "dev-1" {
		t.Fatalf("record = %+v", rec)
	}
	if notifyCount != 1 {
		t.Fatalf("store.changed calls after first put = %d, want 1", notifyCount)
	}

	got, err := service.GetSeriesStatus(ctx, userID, seriesID)
	if err != nil || got.Status != reading.StatusWant {
		t.Fatalf("GetSeriesStatus = %+v, err=%v", got, err)
	}

	// Журнал upsert payload содержит контрактные поля.
	entries, err := syncer.NewStore(store.db).Pull(ctx, userID, 0, 100)
	if err != nil {
		t.Fatalf("Pull journal: %v", err)
	}
	var upsertPayload map[string]any
	for _, e := range entries {
		if e.EntityType == syncer.EntitySeriesStatus && e.EntityID == seriesID && e.Operation == syncer.OpUpsert {
			if err := json.Unmarshal(e.Payload, &upsertPayload); err != nil {
				t.Fatalf("unmarshal upsert payload: %v", err)
			}
		}
	}
	if upsertPayload["status"] != "want" || upsertPayload["hlc"] == nil || upsertPayload["updatedAt"] == nil ||
		upsertPayload["deviceId"] != "dev-1" || upsertPayload["seriesId"] != seriesID.String() {
		t.Fatalf("upsert journal payload = %#v", upsertPayload)
	}

	// 2. Устаревшая метка отклоняется (возвращается актуальная запись).
	staleTime := base.Add(-time.Second)
	stale, err := service.PutSeriesStatus(ctx, userID, reading.SeriesStatusInput{
		SeriesID: seriesID, Status: reading.StatusDone, UpdatedAt: &staleTime, DeviceID: "dev-old",
	})
	if err != nil || stale.Status != reading.StatusWant || stale.HLC != rec.HLC {
		t.Fatalf("stale PutSeriesStatus = %+v, err=%v; want unchanged want", stale, err)
	}
	if notifyCount != 1 {
		t.Fatalf("store.changed must not be called for LWW-skipped put; count = %d", notifyCount)
	}

	// 3. Независимость от статуса выпуска и read_marks.
	issueStatus, err := service.GetStatus(ctx, userID, issuePubID)
	if err != nil || issueStatus.Status != reading.StatusDone {
		t.Fatalf("issue status changed by series status: %+v err=%v", issueStatus, err)
	}
	var marksAfter int
	_ = store.db.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM read_marks WHERE user_id = ?`, sqlite.EncodeUUID(userID)).Scan(&marksAfter)
	if marksAfter != marksBefore {
		t.Fatalf("read_marks count changed by series status: %d -> %d", marksBefore, marksAfter)
	}

	// 4. Перезапись более свежей меткой и фильтр ListSeriesStatusIDs.
	seriesID2 := uuid.Must(uuid.NewV7())
	newer := base.Add(time.Minute)
	if _, err := service.PutSeriesStatus(ctx, userID, reading.SeriesStatusInput{
		SeriesID: seriesID, Status: reading.StatusReading, UpdatedAt: &newer, DeviceID: "dev-2",
	}); err != nil {
		t.Fatalf("overwrite PutSeriesStatus: %v", err)
	}
	if _, err := service.PutSeriesStatus(ctx, userID, reading.SeriesStatusInput{
		SeriesID: seriesID2, Status: reading.StatusWant, UpdatedAt: &newer, DeviceID: "dev-2",
	}); err != nil {
		t.Fatalf("second series status: %v", err)
	}
	readingIDs, err := service.ListSeriesStatusIDs(ctx, userID, []string{" Reading "})
	if err != nil || len(readingIDs) != 1 || readingIDs[0] != seriesID {
		t.Fatalf("ListSeriesStatusIDs(reading) = %v, err=%v", readingIDs, err)
	}
	bothIDs, err := service.ListSeriesStatusIDs(ctx, userID, []string{"want", "reading", "want"})
	if err != nil || len(bothIDs) != 2 {
		t.Fatalf("ListSeriesStatusIDs(want,reading) = %v, err=%v", bothIDs, err)
	}
	if _, err := service.ListSeriesStatusIDs(ctx, userID, []string{"none"}); err == nil {
		t.Fatal("seriesStatus=none for filter must be rejected")
	} else {
		var validationErr reading.ValidationError
		if !errors.As(err, &validationErr) {
			t.Fatalf("expected ValidationError, got %v", err)
		}
	}

	// 5. Удаление статуса (StatusNone) — строка удалена, tombstone с hlc и deletedAt.
	notifyCount = 0
	deleteTime := newer.Add(time.Minute)
	deleted, err := service.PutSeriesStatus(ctx, userID, reading.SeriesStatusInput{
		SeriesID: seriesID, Status: reading.StatusNone, UpdatedAt: &deleteTime, DeviceID: "dev-2",
	})
	if err != nil || deleted.Status != reading.StatusNone {
		t.Fatalf("delete PutSeriesStatus = %+v, err=%v", deleted, err)
	}
	if notifyCount != 1 {
		t.Fatalf("store.changed after delete = %d, want 1", notifyCount)
	}
	if _, err := service.GetSeriesStatus(ctx, userID, seriesID); !errors.Is(err, reading.ErrStatusNotFound) {
		t.Fatalf("GetSeriesStatus after delete err = %v, want ErrStatusNotFound", err)
	}
	entries, _ = syncer.NewStore(store.db).Pull(ctx, userID, 0, 100)
	var tombstonePayload map[string]any
	for _, e := range entries {
		if e.EntityType == syncer.EntitySeriesStatus && e.EntityID == seriesID && e.Operation == syncer.OpDelete {
			if err := json.Unmarshal(e.Payload, &tombstonePayload); err != nil {
				t.Fatalf("unmarshal tombstone: %v", err)
			}
		}
	}
	if tombstonePayload["hlc"] == nil || tombstonePayload["deletedAt"] == nil || tombstonePayload["deleted"] != true {
		t.Fatalf("tombstone payload must contain hlc, deletedAt, deleted:true: %#v", tombstonePayload)
	}
}

func TestShelfItemsWithSeriesTargets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)
	service := reading.NewService(store, store, nil, 30*time.Minute)
	userID := uuid.Must(uuid.NewV7())
	shelfID := uuid.Must(uuid.NewV7())
	shelf2ID := uuid.Must(uuid.NewV7())
	seriesID := uuid.Must(uuid.NewV7())
	pubID := uuid.Must(uuid.NewV7())

	now := time.Now().UTC()
	if _, _, err := service.SaveShelf(ctx, userID, reading.Shelf{ID: shelfID, Name: "S1", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("SaveShelf1: %v", err)
	}
	if _, _, err := service.SaveShelf(ctx, userID, reading.Shelf{ID: shelf2ID, Name: "S2", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("SaveShelf2: %v", err)
	}

	// Элементы валидации XOR на доменном сервисе.
	if _, _, err := service.SaveShelfItem(ctx, userID, reading.ShelfItem{ID: uuid.New(), ShelfID: shelfID}); err == nil {
		t.Fatal("SaveShelfItem without target must fail")
	}
	if _, _, err := service.SaveShelfItem(ctx, userID, reading.ShelfItem{
		ID: uuid.New(), ShelfID: shelfID, PublicationID: &pubID, SeriesID: &seriesID,
	}); err == nil {
		t.Fatal("SaveShelfItem with both publicationId and seriesId must fail")
	}

	// Смешанная полка: выпуск + серия. JSON серийного элемента не содержит publicationId.
	issueItem, applied, err := service.SaveShelfItem(ctx, userID, reading.ShelfItem{
		ID: uuid.New(), ShelfID: shelfID, PublicationID: &pubID, Position: "a",
	})
	if err != nil || !applied {
		t.Fatalf("SaveShelfItem(issue) applied=%v err=%v", applied, err)
	}
	seriesItem, applied, err := service.SaveShelfItem(ctx, userID, reading.ShelfItem{
		ID: uuid.New(), ShelfID: shelfID, SeriesID: &seriesID, Position: "b",
	})
	if err != nil || !applied || seriesItem.SeriesID == nil || *seriesItem.SeriesID != seriesID {
		t.Fatalf("SaveShelfItem(series) = %+v applied=%v err=%v", seriesItem, applied, err)
	}
	encoded, _ := json.Marshal(seriesItem)
	var itemJSON map[string]any
	_ = json.Unmarshal(encoded, &itemJSON)
	if _, ok := itemJSON["publicationId"]; ok || itemJSON["seriesId"] != seriesID.String() {
		t.Fatalf("series item JSON = %s; want seriesId only", encoded)
	}
	issueJSON, _ := json.Marshal(issueItem)
	itemJSON = nil
	_ = json.Unmarshal(issueJSON, &itemJSON)
	if _, ok := itemJSON["seriesId"]; ok || itemJSON["publicationId"] != pubID.String() {
		t.Fatalf("issue item JSON = %s; want publicationId only", issueJSON)
	}
	// Payload журнала для серийного элемента тоже соответствует контракту.
	entries, _ := syncer.NewStore(store.db).Pull(ctx, userID, 0, 100)
	foundJournalItem := false
	for _, e := range entries {
		if e.EntityType == syncer.EntityShelfItem && e.EntityID == seriesItem.ID {
			var p map[string]any
			_ = json.Unmarshal(e.Payload, &p)
			if p["seriesId"] == seriesID.String() {
				_, hasPub := p["publicationId"]
				foundJournalItem = !hasPub
			}
		}
	}
	if !foundJournalItem {
		t.Fatal("shelfItem journal payload for series item missing seriesId or has publicationId")
	}

	// Повторное добавление той же серии в другую полку разрешено.
	otherItem, _, err := service.SaveShelfItem(ctx, userID, reading.ShelfItem{
		ID: uuid.New(), ShelfID: shelf2ID, SeriesID: &seriesID,
	})
	if err != nil {
		t.Fatalf("SaveShelfItem same series on shelf2: %v", err)
	}
	// Частичный уникальный индекс: другой id той же серии в той же полке
	// напрямую через store отклоняется базой.
	if _, _, err := store.SaveShelfItem(ctx, userID, reading.ShelfItem{
		ID: uuid.New(), ShelfID: shelfID, SeriesID: &seriesID, UpdatedAt: now.Add(time.Second),
	}, now); err == nil {
		t.Fatal("duplicate (user, shelf, series) must violate partial unique index")
	}

	items, err := service.ListShelfItems(ctx, userID, shelfID)
	if err != nil || len(items) != 2 {
		t.Fatalf("ListShelfItems mixed = %d (err=%v), want 2", len(items), err)
	}
	items2, err := service.ListShelfItems(ctx, userID, shelf2ID)
	if err != nil || len(items2) != 1 || items2[0].ID != otherItem.ID {
		t.Fatalf("ListShelfItems shelf2 = %+v, err=%v", items2, err)
	}
}

func TestBulkSetStatusesOnStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestStore(t)
	notifier := &recordingBulkNotifier{}
	service := reading.NewService(store, store, notifier, 30*time.Minute)
	userID := uuid.Must(uuid.NewV7())
	base := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)

	pubIDs := make([]uuid.UUID, 5)
	inputs := make([]reading.StatusInput, 0, len(pubIDs))
	for i := range pubIDs {
		pubIDs[i] = uuid.Must(uuid.NewV7())
		inputs = append(inputs, reading.StatusInput{
			PublicationID: pubIDs[i], Status: reading.StatusDone, DeviceID: "dev-bulk",
			UpdatedAt: &base, ContentHash: "xxh64:test",
		})
	}
	notifyCount := 0
	store.SetChangeNotifier(func(uuid.UUID) { notifyCount++ })

	updated, err := service.SetStatusesBulk(ctx, userID, inputs)
	if err != nil || updated != len(pubIDs) {
		t.Fatalf("SetStatusesBulk updated = %d (err=%v), want %d", updated, err, len(pubIDs))
	}
	if notifyCount != 1 {
		t.Fatalf("store.changed for bulk tx = %d, want 1", notifyCount)
	}
	if len(notifier.bulkCalls) != 1 || len(notifier.bulkCalls[0]) != len(pubIDs) || len(notifier.single) != 0 {
		t.Fatalf("bulk notifier calls = %+v, single = %v; want single bulk call with %d IDs", notifier.bulkCalls, notifier.single, len(pubIDs))
	}

	marks, err := service.ReadSet(ctx, userID)
	if err != nil || len(marks) != len(pubIDs) {
		t.Fatalf("ReadSet after bulk = %d (err=%v), want %d", len(marks), err, len(pubIDs))
	}
	entries, err := syncer.NewStore(store.db).Pull(ctx, userID, 0, 500)
	if err != nil {
		t.Fatalf("Pull journal: %v", err)
	}
	upsertCount := 0
	for _, e := range entries {
		if e.EntityType == syncer.EntityStatus && e.Operation == syncer.OpUpsert {
			upsertCount++
		}
	}
	if upsertCount != len(pubIDs) {
		t.Fatalf("EntityStatus upsert journal rows = %d, want %d", upsertCount, len(pubIDs))
	}

	// Повтор с теми же (не более свежими) метками ничего не меняет (LWW).
	updated, err = service.SetStatusesBulk(ctx, userID, inputs)
	if err != nil || updated != 0 {
		t.Fatalf("repeat stale SetStatusesBulk updated = %d (err=%v), want 0", updated, err)
	}

	// none удаляет только существующие строки и пишет tombstone только для них.
	clearInputs := []reading.StatusInput{
		{PublicationID: pubIDs[0], Status: reading.StatusNone, DeviceID: "dev-bulk"},
		{PublicationID: pubIDs[1], Status: reading.StatusNone, DeviceID: "dev-bulk"},
	}
	updated, err = service.SetStatusesBulk(ctx, userID, clearInputs)
	if err != nil || updated != 2 {
		t.Fatalf("bulk none updated = %d (err=%v), want 2", updated, err)
	}
	marks, _ = service.ReadSet(ctx, userID)
	if len(marks) != len(pubIDs)-2 {
		t.Fatalf("ReadSet after bulk none = %d, want %d", len(marks), len(pubIDs)-2)
	}
	entries, _ = syncer.NewStore(store.db).Pull(ctx, userID, 0, 500)
	deleteCount := 0
	for _, e := range entries {
		if e.EntityType == syncer.EntityStatus && e.Operation == syncer.OpDelete {
			deleteCount++
		}
	}
	if deleteCount != 2 {
		t.Fatalf("EntityStatus delete journal rows = %d, want 2", deleteCount)
	}
}
