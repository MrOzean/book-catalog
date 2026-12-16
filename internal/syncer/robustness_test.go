package syncer_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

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
