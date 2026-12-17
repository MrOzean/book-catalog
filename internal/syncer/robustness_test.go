package syncer_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/syncer"
)

func TestBackwardProgressAndTombstoneGuard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	forward := env.baseTime
	if _, applied, err := env.reading.PutProgress(ctx, env.userID, reading.ProgressInput{
		FileID:        env.fileID,
		PublicationID: env.pubID,
		Format:        "fb2",
		Locator:       json.RawMessage(`{"type":"cfi","cfi":"/6/8"}`),
		Fraction:      0.8,
		UpdatedAt:     &forward,
		DeviceID:      "device-a",
	}); err != nil || !applied {
		t.Fatalf("forward PutProgress() = %v, applied=%v", err, applied)
	}

	backward := env.baseTime.Add(time.Minute)
	got, applied, err := env.reading.PutProgress(ctx, env.userID, reading.ProgressInput{
		FileID:        env.fileID,
		PublicationID: env.pubID,
		Format:        "fb2",
		Locator:       json.RawMessage(`{"type":"cfi","cfi":"/6/2"}`),
		Fraction:      0.2,
		UpdatedAt:     &backward,
		DeviceID:      "device-a",
	})
	if err != nil || !applied {
		t.Fatalf("backward PutProgress() = %v, applied=%v", err, applied)
	}
	if got.Fraction != 0.2 {
		t.Fatalf("backward fraction = %v, want 0.2", got.Fraction)
	}

	// Удаление позиции ("начать заново") и офлайн-правка, сделанная ДО удаления.
	if err := env.reading.DeleteProgress(ctx, env.userID, env.fileID); err != nil {
		t.Fatalf("DeleteProgress() error = %v", err)
	}
	staleTime := env.baseTime.Add(2 * time.Minute)
	staleOp := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityProgress,
		EntityID:    env.fileID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &staleTime,
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/3"},"fraction":0.3}`),
	}
	resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{staleOp}})
	if err != nil {
		t.Fatalf("Push(stale after delete) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("stale after delete status = %q, want conflict", resp.Results[0].Status)
	}
	if _, err := env.reading.GetProgress(ctx, env.userID, env.fileID); err == nil {
		t.Fatal("deleted progress was resurrected by stale offline edit")
	}

	// Новая позиция после удаления (метка позже tombstone) принимается.
	freshTime := time.Now().UTC().Add(30 * time.Second)
	freshOp := staleOp
	freshOp.OperationID = uuid.Must(uuid.NewV7()).String()
	freshOp.UpdatedAt = &freshTime
	resp, err = env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{freshOp}})
	if err != nil {
		t.Fatalf("Push(fresh after delete) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("fresh after delete status = %q, want applied (%s)", resp.Results[0].Status, resp.Results[0].Error)
	}
}

func TestRepeatedPushWithoutProcessedCacheIsNoop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	freshTime := env.baseTime.Add(10 * time.Minute)
	progress := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityProgress,
		EntityID:    env.fileID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &freshTime,
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/2"},"fraction":0.3}`),
	}
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{progress}}); err != nil {
		t.Fatalf("Push(progress) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("progress status = %q, want applied", resp.Results[0].Status)
	}
	progressRepeat := progress
	progressRepeat.OperationID = uuid.Must(uuid.NewV7()).String()
	progressRepeat.Data = json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/4"},"fraction":0.4}`)
	resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{progressRepeat}})
	if err != nil {
		t.Fatalf("Push(progress repeat) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("progress repeat status = %q, want conflict", resp.Results[0].Status)
	}
	got, err := env.reading.GetProgress(ctx, env.userID, env.fileID)
	if err != nil {
		t.Fatalf("GetProgress() error = %v", err)
	}
	if got.Version != 1 || got.Fraction != 0.3 {
		t.Fatalf("progress after repeat = version %d fraction %v, want 1/0.3", got.Version, got.Fraction)
	}

	statusTime := freshTime.Add(time.Minute)
	status := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityStatus,
		EntityID:    env.pubID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &statusTime,
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"status":"reading"}`),
	}
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{status}}); err != nil {
		t.Fatalf("Push(status) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("status = %q, want applied", resp.Results[0].Status)
	}
	statusRepeat := status
	statusRepeat.OperationID = uuid.Must(uuid.NewV7()).String()
	statusRepeat.Data = json.RawMessage(`{"status":"done"}`)
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{statusRepeat}}); err != nil {
		t.Fatalf("Push(status repeat) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("status repeat = %q, want conflict", resp.Results[0].Status)
	}
	storedStatus, err := env.reading.GetStatus(ctx, env.userID, env.pubID)
	if err != nil {
		t.Fatalf("GetStatus() error = %v", err)
	}
	if storedStatus.Status != reading.StatusReading {
		t.Fatalf("status after repeat = %q, want reading", storedStatus.Status)
	}

	annID := uuid.Must(uuid.NewV7())
	create := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityAnnotation,
		EntityID:    annID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &freshTime,
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"fileId":"` + env.fileID.String() + `","kind":"highlight","locator":{"type":"cfi","cfi":"/6/2!/4"},"color":"#ffcc00","excerpt":"quote"}`),
	}
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{create}}); err != nil {
		t.Fatalf("Push(create annotation) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("create annotation = %q, want applied", resp.Results[0].Status)
	}
	createRepeat := create
	createRepeat.OperationID = uuid.Must(uuid.NewV7()).String()
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{createRepeat}}); err != nil {
		t.Fatalf("Push(create repeat) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("create repeat = %q, want conflict", resp.Results[0].Status)
	}
	ann, err := env.reading.GetAnnotation(ctx, env.userID, annID)
	if err != nil {
		t.Fatalf("GetAnnotation() error = %v", err)
	}
	if ann.Version != 1 {
		t.Fatalf("annotation version after repeat = %d, want 1", ann.Version)
	}

	settings := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntitySettings,
		EntityID:    env.userID,
		Operation:   syncer.OpUpsert,
		Data:        json.RawMessage(`{"ui":{"language":"ru"},"_updatedAt":"2026-12-12T10:00:00Z"}`),
	}
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{settings}}); err != nil {
		t.Fatalf("Push(settings) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("settings = %q, want applied", resp.Results[0].Status)
	}
	settingsRepeat := settings
	settingsRepeat.OperationID = uuid.Must(uuid.NewV7()).String()
	settingsRepeat.Data = json.RawMessage(`{"ui":{"language":"en"},"_updatedAt":"2026-12-12T10:00:00Z"}`)
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{settingsRepeat}}); err != nil {
		t.Fatalf("Push(settings repeat) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("settings repeat = %q, want conflict", resp.Results[0].Status)
	}

	// Каждая сущность добавила ровно одно событие (плюс автостатус от прогресса).
	pull, err := env.service.Pull(ctx, env.userID, 0, 100)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	counts := map[string]int{}
	for _, entry := range pull.Changes {
		counts[string(entry.EntityType)]++
	}
	if counts[string(syncer.EntityStatus)] != 2 { // ручной + автостатус progress
		t.Fatalf("status journal entries = %d, want 2 (%+v)", counts[string(syncer.EntityStatus)], counts)
	}
	if counts[string(syncer.EntityProgress)] != 1 ||
		counts[string(syncer.EntityAnnotation)] != 1 ||
		counts[string(syncer.EntitySettings)] != 1 {
		t.Fatalf("journal counts = %+v, want 1 per entity", counts)
	}
}

func TestClockSkewClampsFutureTimestamps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	future := time.Now().UTC().Add(24 * time.Hour)
	progress := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityProgress,
		EntityID:    env.fileID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &future,
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/2"},"fraction":0.5}`),
	}
	resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{progress}})
	if err != nil {
		t.Fatalf("Push(progress) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("progress status = %q, want applied", resp.Results[0].Status)
	}
	if resp.ServerTime.IsZero() {
		t.Fatal("PushResponse.ServerTime is zero")
	}
	var saved reading.Progress
	if err := json.Unmarshal(resp.Results[0].Entity, &saved); err != nil {
		t.Fatalf("decode progress: %v", err)
	}
	if saved.UpdatedAt.After(resp.ServerTime.Add(reading.MaxClockSkew)) {
		t.Fatalf("progress updatedAt %v was not clamped (serverTime %v)", saved.UpdatedAt, resp.ServerTime)
	}

	settings := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntitySettings,
		EntityID:    env.userID,
		Operation:   syncer.OpUpsert,
		Data:        json.RawMessage(`{"ui":{"language":"en"},"_updatedAt":"2099-01-01T00:00:00Z"}`),
	}
	resp, err = env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{settings}})
	if err != nil {
		t.Fatalf("Push(settings) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("settings status = %q, want applied", resp.Results[0].Status)
	}
	var applied map[string]any
	if err := json.Unmarshal(resp.Results[0].Entity, &applied); err != nil {
		t.Fatalf("decode settings entity: %v", err)
	}
	stamp, _ := applied["_updatedAt"].(string)
	parsed, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		t.Fatalf("parse clamped _updatedAt %q: %v", stamp, err)
	}
	if parsed.After(resp.ServerTime.Add(reading.MaxClockSkew)) {
		t.Fatalf("settings _updatedAt %v was not clamped (serverTime %v)", parsed, resp.ServerTime)
	}
}

func TestHLCWinsOverWallClockAndTombstonesRespectOrdering(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	// Устройство A пишет позицию с HLC на час вперёд относительно своей
	// уехавшей назад стены: физическая часть HLC — актуальное время, а
	// updatedAt «на стене» — старый. LWW должен смотреть на HLC.
	firstHLC := hlc.Timestamp{Physical: env.baseTime.Add(10 * time.Minute).UnixNano(), DeviceID: "device-a"}
	first := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityProgress,
		EntityID:    env.fileID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   ptrTime(env.baseTime),
		HLC:         firstHLC.String(),
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/2"},"fraction":0.2}`),
	}
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{first}}); err != nil {
		t.Fatalf("Push(first) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("first status = %q (%s)", resp.Results[0].Status, resp.Results[0].Error)
	}

	// Устройство B с «более свежим» updatedAt, но более старым HLC — stale.
	staleHLC := hlc.Timestamp{Physical: env.baseTime.Add(5 * time.Minute).UnixNano(), DeviceID: "device-b"}
	stale := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityProgress,
		EntityID:    env.fileID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   ptrTime(env.baseTime.Add(2 * time.Hour)),
		HLC:         staleHLC.String(),
		DeviceID:    "device-b",
		Data:        json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/8"},"fraction":0.9}`),
	}
	resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{stale}})
	if err != nil {
		t.Fatalf("Push(stale) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("stale by HLC status = %q, want conflict", resp.Results[0].Status)
	}

	// Stale-удаление прогресса не должно снести более свежую позицию.
	staleDelete := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityProgress,
		EntityID:    env.fileID,
		Operation:   syncer.OpDelete,
		UpdatedAt:   ptrTime(env.baseTime),
		HLC:         staleHLC.String(),
		DeviceID:    "device-b",
	}
	resp, err = env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{staleDelete}})
	if err != nil {
		t.Fatalf("Push(stale delete) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("stale delete status = %q, want conflict", resp.Results[0].Status)
	}
	if _, err := env.reading.GetProgress(ctx, env.userID, env.fileID); err != nil {
		t.Fatalf("stale delete removed progress: %v", err)
	}

	// Свежее удаление принимается и пишет tombstone с HLC.
	freshDelete := staleDelete
	freshDelete.OperationID = uuid.Must(uuid.NewV7()).String()
	freshDelete.HLC = hlc.Timestamp{Physical: env.baseTime.Add(30 * time.Minute).UnixNano(), DeviceID: "device-b"}.String()
	freshDelete.UpdatedAt = ptrTime(env.baseTime.Add(30 * time.Minute))
	resp, err = env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{freshDelete}})
	if err != nil {
		t.Fatalf("Push(fresh delete) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("fresh delete status = %q (%s)", resp.Results[0].Status, resp.Results[0].Error)
	}
	if _, err := env.reading.GetProgress(ctx, env.userID, env.fileID); err == nil {
		t.Fatal("fresh delete left progress")
	}
	resurrect := stale
	resurrect.OperationID = uuid.Must(uuid.NewV7()).String()
	resurrect.HLC = hlc.Timestamp{Physical: env.baseTime.Add(20 * time.Minute).UnixNano(), DeviceID: "device-a"}.String()
	resp, err = env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{resurrect}})
	if err != nil {
		t.Fatalf("Push(resurrect) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("resurrect status = %q, want conflict", resp.Results[0].Status)
	}

	// Статус: LWW и tombstone для удаления.
	statusHLC := hlc.Timestamp{Physical: env.baseTime.Add(25 * time.Minute).UnixNano(), DeviceID: "device-a"}
	setDone := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityStatus,
		EntityID:    env.pubID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   ptrTime(env.baseTime),
		HLC:         statusHLC.String(),
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"status":"done"}`),
	}
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{setDone}}); err != nil {
		t.Fatalf("Push(status) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("status applied = %q (%s)", resp.Results[0].Status, resp.Results[0].Error)
	}
	oldDelete := setDone
	oldDelete.OperationID = uuid.Must(uuid.NewV7()).String()
	oldDelete.Operation = syncer.OpDelete
	oldDelete.HLC = hlc.Timestamp{Physical: env.baseTime.Add(15 * time.Minute).UnixNano(), DeviceID: "device-b"}.String()
	resp, err = env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{oldDelete}})
	if err != nil {
		t.Fatalf("Push(old status delete) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("old status delete = %q, want conflict", resp.Results[0].Status)
	}
	if record, err := env.reading.GetStatus(ctx, env.userID, env.pubID); err != nil || record.Status != reading.StatusDone {
		t.Fatalf("status after old delete = %+v, err=%v", record, err)
	}
	newDelete := oldDelete
	newDelete.OperationID = uuid.Must(uuid.NewV7()).String()
	newDelete.HLC = hlc.Timestamp{Physical: env.baseTime.Add(35 * time.Minute).UnixNano(), DeviceID: "device-b"}.String()
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{newDelete}}); err != nil {
		t.Fatalf("Push(new status delete) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("new status delete = %q", resp.Results[0].Status)
	}
	oldUpsert := setDone
	oldUpsert.OperationID = uuid.Must(uuid.NewV7()).String()
	oldUpsert.HLC = hlc.Timestamp{Physical: env.baseTime.Add(20 * time.Minute).UnixNano(), DeviceID: "device-c"}.String()
	resp, err = env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{oldUpsert}})
	if err != nil {
		t.Fatalf("Push(old status upsert) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("old status upsert = %q, want conflict", resp.Results[0].Status)
	}
}

func TestConcurrentDuplicatePushAppliesOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	op := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityProgress,
		EntityID:    env.fileID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   ptrTime(env.baseTime),
		HLC:         hlc.FromTime(env.baseTime, "device-a").String(),
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/2"},"fraction":0.4}`),
	}
	const workers = 6
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		applied int
		doubles int
	)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{op}})
			if err != nil {
				t.Errorf("Push() error = %v", err)
				return
			}
			if len(resp.Results) != 1 || resp.Results[0].Status != syncer.StatusApplied {
				t.Errorf("result = %+v", resp.Results)
				return
			}
			mu.Lock()
			if resp.Results[0].Duplicate {
				doubles++
			} else {
				applied++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if applied != 1 || doubles != workers-1 {
		t.Fatalf("applied=%d doubles=%d, want 1/%d", applied, doubles, workers-1)
	}
	progress, err := env.reading.GetProgress(ctx, env.userID, env.fileID)
	if err != nil || progress.Version != 1 {
		t.Fatalf("progress = %+v, err=%v; want version 1", progress, err)
	}
	pull, err := env.service.Pull(ctx, env.userID, 0, 100)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	progressEntries := 0
	for _, entry := range pull.Changes {
		if entry.EntityType == syncer.EntityProgress {
			progressEntries++
		}
	}
	if progressEntries != 1 {
		t.Fatalf("progress journal entries = %d, want 1", progressEntries)
	}
}

func ptrTime(value time.Time) *time.Time {
	return &value
}
