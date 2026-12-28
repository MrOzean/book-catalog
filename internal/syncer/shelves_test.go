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

func TestSmartListComicRuleSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	listID := uuid.Must(uuid.NewV7())
	at := env.baseTime.Add(time.Second)
	result := pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntitySmartList,
		EntityID:    listID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &at,
		Data:        json.RawMessage(`{"name":"Манга особые","rule":{"kind":"comics","comic":{"mediums":["manga"],"writers":["Eiichiro Oda"],"specialOnly":true},"sort":"title"}}`),
	})
	if result.Status != syncer.StatusApplied {
		t.Fatalf("comic smart list status = %q, want applied; err=%s", result.Status, result.Error)
	}

	saved, err := env.reading.GetSmartList(ctx, env.userID, listID)
	if err != nil {
		t.Fatalf("GetSmartList() error = %v", err)
	}
	var storedRule struct {
		Kind  string `json:"kind"`
		Comic *struct {
			Mediums     []string `json:"mediums"`
			Writers     []string `json:"writers"`
			SpecialOnly bool     `json:"specialOnly"`
		} `json:"comic"`
		Sort string `json:"sort"`
	}
	if err := json.Unmarshal(saved.Rule, &storedRule); err != nil {
		t.Fatalf("unmarshal stored rule: %v", err)
	}
	if storedRule.Kind != "comics" || storedRule.Sort != "title" || storedRule.Comic == nil ||
		!storedRule.Comic.SpecialOnly || len(storedRule.Comic.Mediums) != 1 ||
		storedRule.Comic.Mediums[0] != "manga" || len(storedRule.Comic.Writers) != 1 ||
		storedRule.Comic.Writers[0] != "eiichiro oda" {
		t.Fatalf("stored canonical rule lost comic fields: %s", saved.Rule)
	}

	pulled, err := env.service.Pull(ctx, env.userID, 0, 100)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	foundJournal := false
	for _, entry := range pulled.Changes {
		if entry.EntityType != syncer.EntitySmartList || entry.EntityID != listID {
			continue
		}
		foundJournal = true
		var payload struct {
			Rule json.RawMessage `json:"rule"`
		}
		if err := json.Unmarshal(entry.Payload, &payload); err != nil {
			t.Fatalf("unmarshal journal payload: %v", err)
		}
		var journalRule map[string]json.RawMessage
		if err := json.Unmarshal(payload.Rule, &journalRule); err != nil {
			t.Fatalf("unmarshal journal rule: %v", err)
		}
		if _, ok := journalRule["kind"]; !ok {
			t.Errorf("journal rule missing kind: %s", payload.Rule)
		}
		if _, ok := journalRule["comic"]; !ok {
			t.Errorf("journal rule missing comic: %s", payload.Rule)
		}
	}
	if !foundJournal {
		t.Fatal("smart list missing in pull journal")
	}

	// Сортировка серий "name" по-прежнему не подходит для правил выдачи выпусков/книг.
	badAt := at.Add(time.Second)
	bad := pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntitySmartList,
		EntityID:    uuid.Must(uuid.NewV7()),
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &badAt,
		Data:        json.RawMessage(`{"name":"Плохой sort","rule":{"kind":"comics","comic":{"mediums":["manga"]},"sort":"name"}}`),
	})
	if bad.Status != syncer.StatusRejected {
		t.Fatalf("sort=name status = %q, want rejected", bad.Status)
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
