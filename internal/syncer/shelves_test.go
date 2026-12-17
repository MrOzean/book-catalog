package syncer_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/syncer"
)

func pushOne(t *testing.T, env *testEnv, op syncer.PushOperation) syncer.OperationResult {
	t.Helper()
	resp, err := env.service.Push(context.Background(), env.userID, syncer.PushBatch{
		DeviceID:   "device-a",
		Operations: []syncer.PushOperation{op},
	})
	if err != nil {
		t.Fatalf("Push() error = %v", err)
	}
	if len(resp.Results) != 1 {
		t.Fatalf("Push() results = %d, want 1", len(resp.Results))
	}
	return resp.Results[0]
}

func TestShelvesAndSmartListsSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	shelfID := uuid.Must(uuid.NewV7())
	pubID := uuid.Must(uuid.NewV7())
	itemID := uuid.Must(uuid.NewV7())
	createdAt := env.baseTime
	opAt := env.baseTime.Add(time.Second)

	result := pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelf,
		EntityID:    shelfID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &opAt,
		Data:        json.RawMessage(`{"name":"Купить","description":"","createdAt":"` + createdAt.Format(time.RFC3339Nano) + `"}`),
	})
	if result.Status != syncer.StatusApplied {
		t.Fatalf("shelf create status = %q, want applied; err=%s", result.Status, result.Error)
	}

	itemAt := opAt.Add(time.Second)
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelfItem,
		EntityID:    itemID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &itemAt,
		Data:        json.RawMessage(`{"shelfId":"` + shelfID.String() + `","publicationId":"` + pubID.String() + `","position":"00000001"}`),
	})
	if result.Status != syncer.StatusApplied {
		t.Fatalf("shelf item create status = %q, want applied; err=%s", result.Status, result.Error)
	}

	// Старый upsert после новой правки отклоняется LWW с актуальной сущностью.
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelf,
		EntityID:    shelfID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &createdAt,
		Data:        json.RawMessage(`{"name":"Старое имя"}`),
	})
	if result.Status != syncer.StatusConflict {
		t.Fatalf("stale shelf upsert status = %q, want conflict", result.Status)
	}

	// Невалидное правило умного списка отклоняется.
	listID := uuid.Must(uuid.NewV7())
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntitySmartList,
		EntityID:    listID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &itemAt,
		Data:        json.RawMessage(`{"name":"Плохой","rule":{"readingStatus":["bogus"]}}`),
	})
	if result.Status != syncer.StatusRejected {
		t.Fatalf("invalid smart list status = %q, want rejected", result.Status)
	}

	listAt := itemAt.Add(time.Second)
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntitySmartList,
		EntityID:    listID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &listAt,
		Data:        json.RawMessage(`{"name":"Фантастика","rule":{"genre":["sf"],"readingStatus":["notstarted"],"sort":"title"}}`),
	})
	if result.Status != syncer.StatusApplied {
		t.Fatalf("smart list create status = %q, want applied; err=%s", result.Status, result.Error)
	}

	// Удаление полки каскадно удаляет элементы и пишет tombstone'ы.
	deleteAt := listAt.Add(time.Second)
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelf,
		EntityID:    shelfID,
		Operation:   syncer.OpDelete,
		UpdatedAt:   &deleteAt,
	})
	if result.Status != syncer.StatusApplied {
		t.Fatalf("shelf delete status = %q, want applied", result.Status)
	}
	if items, err := env.reading.ListShelfItems(ctx, env.userID, shelfID); err != nil || len(items) != 0 {
		t.Fatalf("shelf items after delete = %v, err = %v", items, err)
	}
	// Поздний офлайн-upsert элемента отклоняется tombstone'ом.
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelfItem,
		EntityID:    itemID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &deleteAt,
		Data:        json.RawMessage(`{"shelfId":"` + shelfID.String() + `","publicationId":"` + pubID.String() + `","position":"00000002"}`),
	})
	if result.Status != syncer.StatusConflict {
		t.Fatalf("item after shelf delete status = %q, want conflict", result.Status)
	}

	// Элемент можно добавить заново после удаления: id детерминирован,
	// свежий upsert (HLC позже tombstone) применяется, а старый — нет.
	shelf2ID := uuid.Must(uuid.NewV7())
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelf,
		EntityID:    shelf2ID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &deleteAt,
		Data:        json.RawMessage(`{"name":"Перечитать","description":""}`),
	})
	if result.Status != syncer.StatusApplied {
		t.Fatalf("second shelf create status = %q, want applied; err=%s", result.Status, result.Error)
	}
	item2ID := uuid.Must(uuid.NewV7())
	item2At := deleteAt.Add(time.Second)
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelfItem,
		EntityID:    item2ID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &item2At,
		Data:        json.RawMessage(`{"shelfId":"` + shelf2ID.String() + `","publicationId":"` + pubID.String() + `","position":"00000001"}`),
	})
	if result.Status != syncer.StatusApplied {
		t.Fatalf("shelf item create status = %q, want applied; err=%s", result.Status, result.Error)
	}
	removeAt := item2At.Add(time.Second)
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelfItem,
		EntityID:    item2ID,
		Operation:   syncer.OpDelete,
		UpdatedAt:   &removeAt,
	})
	if result.Status != syncer.StatusApplied {
		t.Fatalf("shelf item delete status = %q, want applied", result.Status)
	}
	// Поздний старый upsert (HLC не позже удаления) отклоняется.
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelfItem,
		EntityID:    item2ID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &item2At,
		Data:        json.RawMessage(`{"shelfId":"` + shelf2ID.String() + `","publicationId":"` + pubID.String() + `","position":"00000002"}`),
	})
	if result.Status != syncer.StatusConflict {
		t.Fatalf("stale item after delete status = %q, want conflict", result.Status)
	}
	readdAt := removeAt.Add(time.Second)
	result = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityShelfItem,
		EntityID:    item2ID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &readdAt,
		Data:        json.RawMessage(`{"shelfId":"` + shelf2ID.String() + `","publicationId":"` + pubID.String() + `","position":"00000001"}`),
	})
	if result.Status != syncer.StatusApplied {
		t.Fatalf("re-added item status = %q, want applied; err=%s", result.Status, result.Error)
	}
	if items, err := env.reading.ListShelfItems(ctx, env.userID, shelf2ID); err != nil || len(items) != 1 {
		t.Fatalf("shelf items after re-add = %v, err = %v", items, err)
	}

	pulled, err := env.service.Pull(ctx, env.userID, 0, 100)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	types := make(map[syncer.EntityType]bool)
	for _, entry := range pulled.Changes {
		types[entry.EntityType] = true
	}
	for _, want := range []syncer.EntityType{syncer.EntityShelf, syncer.EntityShelfItem, syncer.EntitySmartList} {
		if !types[want] {
			t.Errorf("pull journal missing entity type %q", want)
		}
	}
}

func TestSmartListRuleNormalization(t *testing.T) {
	t.Parallel()
	query, err := catalog.ParseSmartListRule(json.RawMessage(`{"genre":["SF"],"readingStatus":["notStarted","DONE"],"hideRead":true,"sort":"title"}`))
	if err != nil {
		t.Fatalf("ParseSmartListRule() error = %v", err)
	}
	if len(query.Genres) != 1 || query.Genres[0] != "sf" {
		t.Fatalf("normalized genres = %v", query.Genres)
	}
	if len(query.ReadingStatuses) != 2 || query.ReadingStatuses[0] != "notstarted" || query.ReadingStatuses[1] != "done" {
		t.Fatalf("normalized statuses = %v", query.ReadingStatuses)
	}
	if !query.HideRead {
		t.Fatal("hideRead lost during normalization")
	}
}
