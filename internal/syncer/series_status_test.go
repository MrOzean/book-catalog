package syncer_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/syncer"
)

type fakeSeriesResolver struct {
	series map[uuid.UUID]catalog.ComicSeries
}

func (f *fakeSeriesResolver) GetComicSeries(_ context.Context, id uuid.UUID) (catalog.ComicSeries, error) {
	s, ok := f.series[id]
	if !ok {
		return catalog.ComicSeries{}, catalog.ErrSeriesNotFound
	}
	return s, nil
}

func TestSeriesStatusPushPullSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)
	seriesID := uuid.Must(uuid.NewV7())
	resolver := &fakeSeriesResolver{series: map[uuid.UUID]catalog.ComicSeries{
		seriesID: {ID: seriesID, Name: "Saga"},
	}}
	env.service.SetSeriesResolver(resolver)

	t1 := env.baseTime
	t2 := t1.Add(10 * time.Minute)
	t3 := t2.Add(10 * time.Minute)
	t4 := t3.Add(10 * time.Minute)

	// 1. Upsert want.
	r := pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntitySeriesStatus, EntityID: seriesID,
		Operation: syncer.OpUpsert, UpdatedAt: &t1, Data: json.RawMessage(`{"status":"want"}`),
	})
	if r.Status != syncer.StatusApplied {
		t.Fatalf("seriesStatus upsert status=%s error=%s", r.Status, r.Error)
	}
	var appliedEntity map[string]any
	_ = json.Unmarshal(r.Entity, &appliedEntity)
	if appliedEntity["seriesId"] != seriesID.String() || appliedEntity["status"] != "want" || appliedEntity["hlc"] == "" {
		t.Fatalf("applied Entity = %s", r.Entity)
	}

	// 2. Более свежий upsert (t2) применяется, затем stale upsert (t1) → conflict.
	rNew := pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntitySeriesStatus, EntityID: seriesID,
		Operation: syncer.OpUpsert, UpdatedAt: &t2, Data: json.RawMessage(`{"status":"reading"}`),
	})
	if rNew.Status != syncer.StatusApplied {
		t.Fatalf("newer upsert t2 status = %s, error=%s", rNew.Status, rNew.Error)
	}
	r = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntitySeriesStatus, EntityID: seriesID,
		Operation: syncer.OpUpsert, UpdatedAt: &t1, Data: json.RawMessage(`{"status":"done"}`),
	})
	if r.Status != syncer.StatusConflict {
		t.Fatalf("stale upsert t1 after t2 status = %s, want conflict; entity=%s", r.Status, r.Entity)
	}
	_ = json.Unmarshal(r.Entity, &appliedEntity)
	if appliedEntity["status"] != "reading" {
		t.Fatalf("conflict Entity status = %v, want reading", appliedEntity["status"])
	}

	// 3. Delete → pull tombstone содержит hlc и deletedAt.
	r = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntitySeriesStatus, EntityID: seriesID,
		Operation: syncer.OpDelete, UpdatedAt: &t3,
	})
	if r.Status != syncer.StatusApplied {
		t.Fatalf("delete status = %s, error=%s", r.Status, r.Error)
	}
	_ = json.Unmarshal(r.Entity, &appliedEntity)
	if appliedEntity["status"] != "none" {
		t.Fatalf("delete Entity status = %v, want none", appliedEntity["status"])
	}
	pull, err := env.service.Pull(ctx, env.userID, 0, 100)
	if err != nil {
		t.Fatalf("Pull: %v", err)
	}
	var tombPayload map[string]any
	upsertPayloadSeen := false
	for _, e := range pull.Changes {
		if e.EntityType != syncer.EntitySeriesStatus {
			continue
		}
		if e.Operation == syncer.OpUpsert {
			upsertPayloadSeen = true
			var p map[string]any
			_ = json.Unmarshal(e.Payload, &p)
			if p["seriesId"] != seriesID.String() || p["hlc"] == nil {
				t.Fatalf("pull upsert payload = %s", e.Payload)
			}
		} else if e.Operation == syncer.OpDelete {
			_ = json.Unmarshal(e.Payload, &tombPayload)
		}
	}
	if !upsertPayloadSeen || tombPayload == nil || tombPayload["hlc"] == nil || tombPayload["deletedAt"] == nil || tombPayload["seriesId"] != seriesID.String() {
		t.Fatalf("pull seriesStatus entries: upsertSeen=%v tombstone=%#v", upsertPayloadSeen, tombPayload)
	}

	// 4. Tombstone блокирует старый upsert (t3b < t3), отдаёт deleted:true и hlc tombstone.
	tombHLC, _ := tombPayload["hlc"].(string)
	older := t3.Add(-time.Minute)
	r = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntitySeriesStatus, EntityID: seriesID,
		Operation: syncer.OpUpsert, UpdatedAt: &older, Data: json.RawMessage(`{"status":"want"}`),
	})
	if r.Status != syncer.StatusConflict {
		t.Fatalf("tombstone-blocked upsert status = %s, want conflict; body=%s", r.Status, r.Entity)
	}
	var tombConflict map[string]any
	_ = json.Unmarshal(r.Entity, &tombConflict)
	if tombConflict["deleted"] != true || tombConflict["hlc"] != tombHLC {
		t.Fatalf("tombstone conflict Entity = %s, want deleted:true hlc:%s", r.Entity, tombHLC)
	}

	// 5. Более новый upsert (t4 > t3) воскрешает статус.
	r = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntitySeriesStatus, EntityID: seriesID,
		Operation: syncer.OpUpsert, UpdatedAt: &t4, Data: json.RawMessage(`{"status":"done"}`),
	})
	if r.Status != syncer.StatusApplied {
		t.Fatalf("revive upsert status = %s, error=%s body=%s", r.Status, r.Error, r.Entity)
	}
	if rec, err := env.reading.GetSeriesStatus(ctx, env.userID, seriesID); err != nil || rec.Status != "done" {
		t.Fatalf("GetSeriesStatus after revive = %+v err=%v", rec, err)
	}

	// 6. Валидация: неизвестный статус, none в upsert, неизвестная серия → rejected.
	for _, tc := range []struct {
		name string
		id   uuid.UUID
		data string
	}{
		{"bad status", seriesID, `{"status":"bogus"}`},
		{"none in upsert", seriesID, `{"status":"none"}`},
		{"missing series", uuid.New(), `{"status":"want"}`},
	} {
		r := pushOne(t, env, syncer.PushOperation{
			OperationID: uuid.NewString(), EntityType: syncer.EntitySeriesStatus, EntityID: tc.id,
			Operation: syncer.OpUpsert, Data: json.RawMessage(tc.data),
		})
		if r.Status != syncer.StatusRejected {
			t.Fatalf("%s: status = %s, want rejected (err=%s)", tc.name, r.Status, r.Error)
		}
	}
}

func TestSeriesShelfItemPushPullSync(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)
	seriesID := uuid.Must(uuid.NewV7())
	env.service.SetSeriesResolver(&fakeSeriesResolver{series: map[uuid.UUID]catalog.ComicSeries{
		seriesID: {ID: seriesID, Name: "Watchmen"},
	}})

	shelfID := uuid.Must(uuid.NewV7())
	at := env.baseTime
	pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntityShelf, EntityID: shelfID,
		Operation: syncer.OpUpsert, UpdatedAt: &at, Data: json.RawMessage(`{"name":"Комиксы"}`),
	})

	itemID := uuid.Must(uuid.NewV7())
	itemAt := at.Add(time.Second)
	r := pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntityShelfItem, EntityID: itemID,
		Operation: syncer.OpUpsert, UpdatedAt: &itemAt,
		Data: json.RawMessage(`{"shelfId":"` + shelfID.String() + `","seriesId":"` + seriesID.String() + `","position":"a"}`),
	})
	if r.Status != syncer.StatusApplied {
		t.Fatalf("series shelfItem push status = %s, err=%s", r.Status, r.Error)
	}
	pull, err := env.service.Pull(ctx, env.userID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range pull.Changes {
		if e.EntityType == syncer.EntityShelfItem && e.EntityID == itemID && e.Operation == syncer.OpUpsert {
			found = true
			var p map[string]any
			if err := json.Unmarshal(e.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if p["seriesId"] != seriesID.String() {
				t.Fatalf("shelfItem payload seriesId = %v", p["seriesId"])
			}
			if strings.Contains(string(e.Payload), "publicationId") {
				t.Fatalf("shelfItem payload must omit publicationId for series item: %s", e.Payload)
			}
		}
	}
	if !found {
		t.Fatal("pulled shelfItem for series item not found")
	}

	// XOR-валидация: оба ID или ни одного → rejected; неизвестная серия → rejected.
	for _, data := range []string{
		`{"shelfId":"` + shelfID.String() + `","publicationId":"` + env.pubID.String() + `","seriesId":"` + seriesID.String() + `"}`,
		`{"shelfId":"` + shelfID.String() + `"}`,
		`{"shelfId":"` + shelfID.String() + `","seriesId":"` + uuid.NewString() + `"}`,
	} {
		r := pushOne(t, env, syncer.PushOperation{
			OperationID: uuid.NewString(), EntityType: syncer.EntityShelfItem, EntityID: uuid.New(),
			Operation: syncer.OpUpsert, Data: json.RawMessage(data),
		})
		if r.Status != syncer.StatusRejected {
			t.Fatalf("invalid series shelfItem (%s) status = %s, want rejected", data, r.Status)
		}
	}

	// Tombstone родительской полки блокирует upsert серийного элемента.
	shelfDeleteAt := itemAt.Add(time.Minute)
	r = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntityShelf, EntityID: shelfID,
		Operation: syncer.OpDelete, UpdatedAt: &shelfDeleteAt,
	})
	if r.Status != syncer.StatusApplied {
		t.Fatalf("delete shelf status = %s", r.Status)
	}
	afterShelfDelete := shelfDeleteAt.Add(time.Minute)
	r = pushOne(t, env, syncer.PushOperation{
		OperationID: uuid.NewString(), EntityType: syncer.EntityShelfItem, EntityID: uuid.New(),
		Operation: syncer.OpUpsert, UpdatedAt: &afterShelfDelete,
		Data: json.RawMessage(`{"shelfId":"` + shelfID.String() + `","seriesId":"` + seriesID.String() + `"}`),
	})
	if r.Status != syncer.StatusConflict {
		t.Fatalf("series item into deleted shelf status = %s, want conflict", r.Status)
	}
}
