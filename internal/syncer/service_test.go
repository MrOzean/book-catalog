package syncer_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
	"bookcatalog/internal/reading"
	readingsqlite "bookcatalog/internal/reading/sqlite"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/syncer"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

type fakeCatalog struct {
	files map[uuid.UUID]catalog.MediaFile
}

func (fake *fakeCatalog) GetMediaFile(_ context.Context, fileID uuid.UUID) (catalog.MediaFile, error) {
	file, ok := fake.files[fileID]
	if !ok {
		return catalog.MediaFile{}, catalog.ErrMediaFileNotFound
	}
	return file, nil
}

func (fake *fakeCatalog) GetPublication(_ context.Context, id uuid.UUID) (catalog.Publication, error) {
	for _, file := range fake.files {
		if file.PublicationID == id {
			return catalog.Publication{ID: id, File: &file}, nil
		}
	}
	return catalog.Publication{}, catalog.ErrPublicationNotFound
}

type testEnv struct {
	service  *syncer.Service
	reading  *reading.Service
	users    *users.Service
	userID   uuid.UUID
	fileID   uuid.UUID
	pubID    uuid.UUID
	catalog  *fakeCatalog
	baseTime time.Time
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	database, err := sqlite.Open(filepath.Join(t.TempDir(), "users.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := storage.MigrateUsers(ctx, database); err != nil {
		t.Fatalf("MigrateUsers() error = %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	userService := users.NewService(userssqlite.NewStore(database), logger, time.Hour)
	user, err := userService.Create(ctx, users.CreateUserInput{
		Login:    "reader",
		Password: "secret-pass",
		Role:     users.RoleReader,
	})
	if err != nil {
		t.Fatalf("CreateUser() error = %v", err)
	}
	readingStore := readingsqlite.NewStore(database)
	readingService := reading.NewService(readingStore, readingStore, nil, 30*time.Minute)

	fileID := uuid.Must(uuid.NewV7())
	pubID := uuid.Must(uuid.NewV7())
	fakeCat := &fakeCatalog{files: map[uuid.UUID]catalog.MediaFile{
		fileID: {
			ID:            fileID,
			PublicationID: pubID,
			Format:        "fb2",
			Hash:          "xxh64:beef",
		},
	}}

	return &testEnv{
		service:  syncer.NewService(syncer.NewStore(database), readingService, userService, fakeCat, fakeCat),
		reading:  readingService,
		users:    userService,
		userID:   user.ID,
		fileID:   fileID,
		pubID:    pubID,
		catalog:  fakeCat,
		baseTime: time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond),
	}
}

func TestPullJournalPaginationAndAutoStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	// Прогресс < 0.98: в журнале две записи — сам прогресс и автостатус reading.
	updatedAt := env.baseTime
	if _, _, err := env.reading.PutProgress(ctx, env.userID, reading.ProgressInput{
		FileID:        env.fileID,
		PublicationID: env.pubID,
		Format:        "fb2",
		Locator:       json.RawMessage(`{"type":"cfi","cfi":"/6/2"}`),
		Fraction:      0.2,
		UpdatedAt:     &updatedAt,
		DeviceID:      "device-a",
	}); err != nil {
		t.Fatalf("PutProgress() error = %v", err)
	}

	// Ещё один прогресс: статус не меняется, событие статуса не дублируется.
	updatedAt = env.baseTime.Add(time.Minute)
	if _, _, err := env.reading.PutProgress(ctx, env.userID, reading.ProgressInput{
		FileID:        env.fileID,
		PublicationID: env.pubID,
		Format:        "fb2",
		Locator:       json.RawMessage(`{"type":"cfi","cfi":"/6/4"}`),
		Fraction:      0.4,
		UpdatedAt:     &updatedAt,
		DeviceID:      "device-a",
	}); err != nil {
		t.Fatalf("PutProgress(second) error = %v", err)
	}

	// Достигаем ReadDoneFraction — автостатус done попадает в журнал.
	updatedAt = env.baseTime.Add(2 * time.Minute)
	if _, _, err := env.reading.PutProgress(ctx, env.userID, reading.ProgressInput{
		FileID:        env.fileID,
		PublicationID: env.pubID,
		Format:        "fb2",
		Locator:       json.RawMessage(`{"type":"cfi","cfi":"/6/8"}`),
		Fraction:      0.99,
		UpdatedAt:     &updatedAt,
		DeviceID:      "device-a",
	}); err != nil {
		t.Fatalf("PutProgress(done) error = %v", err)
	}

	first, err := env.service.Pull(ctx, env.userID, 0, 3)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	if len(first.Changes) != 3 || !first.HasMore {
		t.Fatalf("first page = %d changes, hasMore=%v; want 3/true", len(first.Changes), first.HasMore)
	}
	if first.Changes[0].EntityType != syncer.EntityProgress || first.Changes[1].EntityType != syncer.EntityStatus {
		t.Fatalf("unexpected first entries: %+v", first.Changes)
	}

	second, err := env.service.Pull(ctx, env.userID, first.NextCursor, 3)
	if err != nil {
		t.Fatalf("Pull(second) error = %v", err)
	}
	if len(second.Changes) != 2 || second.HasMore {
		t.Fatalf("second page = %d changes, hasMore=%v; want 2/false", len(second.Changes), second.HasMore)
	}
	if second.Changes[1].EntityType != syncer.EntityStatus {
		t.Fatalf("expected final auto-status event, got %+v", second.Changes)
	}
	var finalStatus reading.StatusRecord
	if err := json.Unmarshal(second.Changes[1].Payload, &finalStatus); err != nil {
		t.Fatalf("decode final status: %v", err)
	}
	if finalStatus.Status != reading.StatusDone {
		t.Fatalf("final auto-status = %q, want done", finalStatus.Status)
	}

	// Изоляция пользователей: чужой userID видит пустой журнал.
	other, err := env.service.Pull(ctx, uuid.Must(uuid.NewV7()), 0, 10)
	if err != nil {
		t.Fatalf("Pull(other) error = %v", err)
	}
	if len(other.Changes) != 0 || other.NextCursor != 0 {
		t.Fatalf("other user journal = %+v, want empty", other)
	}

	// Курсор «из будущего» (restore из бэкапа) — reset=true и текущий max(seq).
	reset, err := env.service.Pull(ctx, env.userID, 9999, 10)
	if err != nil {
		t.Fatalf("Pull(reset) error = %v", err)
	}
	if !reset.Reset || reset.NextCursor != second.NextCursor {
		t.Fatalf("Pull(future cursor) = %+v, want reset=true/nextCursor=%d", reset, second.NextCursor)
	}
}

func TestPushIdempotencyConflictsAndTombstones(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	freshTime := env.baseTime.Add(10 * time.Minute)
	progressOp := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityProgress,
		EntityID:    env.fileID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &freshTime,
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/2"},"fraction":0.3}`),
	}
	annotationID := uuid.Must(uuid.NewV7())
	annotationOp := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityAnnotation,
		EntityID:    annotationID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &freshTime,
		DeviceID:    "device-a",
		Data:        json.RawMessage(`{"fileId":"` + env.fileID.String() + `","kind":"highlight","locator":{"type":"cfi","cfi":"/6/2!/4"},"color":"#ffcc00","excerpt":"quote"}`),
	}
	batch := syncer.PushBatch{BatchID: "batch-1", DeviceID: "device-a", Operations: []syncer.PushOperation{progressOp, annotationOp}}

	first, err := env.service.Push(ctx, env.userID, batch)
	if err != nil {
		t.Fatalf("Push() error = %v", err)
	}
	if first.Results[0].Status != syncer.StatusApplied || first.Results[1].Status != syncer.StatusApplied {
		t.Fatalf("push results = %+v, want applied", first.Results)
	}

	// Повторная доставка батча (клиент не получил ответ): дубликатов нет.
	repeat, err := env.service.Push(ctx, env.userID, batch)
	if err != nil {
		t.Fatalf("Push(repeat) error = %v", err)
	}
	if !repeat.Results[0].Duplicate || !repeat.Results[1].Duplicate {
		t.Fatalf("repeat results = %+v, want duplicate=true", repeat.Results)
	}
	if repeat.NextCursor != first.NextCursor {
		t.Fatalf("repeat NextCursor = %d, want %d (no new journal entries)", repeat.NextCursor, first.NextCursor)
	}

	// Переиспользование operationId с другим телом — rejected.
	tampered := progressOp
	tampered.Data = json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/99"},"fraction":0.9}`)
	tamperedResp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{tampered}})
	if err != nil {
		t.Fatalf("Push(tampered) error = %v", err)
	}
	if tamperedResp.Results[0].Status != syncer.StatusRejected {
		t.Fatalf("tampered status = %q, want rejected", tamperedResp.Results[0].Status)
	}

	// Устаревший прогресс (clock skew / offline) отклоняется LWW с актуальной позицией.
	staleTime := env.baseTime
	staleOp := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityProgress,
		EntityID:    env.fileID,
		Operation:   syncer.OpUpsert,
		UpdatedAt:   &staleTime,
		DeviceID:    "device-b",
		Data:        json.RawMessage(`{"locator":{"type":"cfi","cfi":"/6/8"},"fraction":0.9}`),
	}
	staleResp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{staleOp}})
	if err != nil {
		t.Fatalf("Push(stale) error = %v", err)
	}
	if staleResp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("stale status = %q, want conflict", staleResp.Results[0].Status)
	}
	var effective reading.Progress
	if err := json.Unmarshal(staleResp.Results[0].Entity, &effective); err != nil {
		t.Fatalf("decode conflict entity: %v", err)
	}
	if effective.Fraction != 0.3 || effective.Version != 1 {
		t.Fatalf("effective progress = %+v, want fraction 0.3 version 1", effective)
	}

	// Конфликт версий аннотации: устройство A правит версию 1, затем
	// устройство B со старой baseVersion=1 и старым updatedAt получает conflict.
	editTime := freshTime.Add(time.Minute)
	editOp := annotationOp
	editOp.OperationID = uuid.Must(uuid.NewV7()).String()
	editOp.BaseVersion = 1
	editOp.UpdatedAt = &editTime
	editOp.DeviceID = "device-b"
	editOp.Data = json.RawMessage(`{"fileId":"` + env.fileID.String() + `","kind":"highlight","locator":{"type":"cfi","cfi":"/6/2!/4"},"color":"#00ff00"}`)
	editResp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{editOp}})
	if err != nil {
		t.Fatalf("Push(edit) error = %v", err)
	}
	if editResp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("edit status = %q, want applied", editResp.Results[0].Status)
	}

	conflictingEdit := editOp
	conflictingEdit.OperationID = uuid.Must(uuid.NewV7()).String()
	conflictResp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{conflictingEdit}})
	if err != nil {
		t.Fatalf("Push(conflicting edit) error = %v", err)
	}
	if conflictResp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("conflicting edit status = %q, want conflict", conflictResp.Results[0].Status)
	}
	var currentAnnotation reading.Annotation
	if err := json.Unmarshal(conflictResp.Results[0].Entity, &currentAnnotation); err != nil {
		t.Fatalf("decode annotation conflict: %v", err)
	}
	if currentAnnotation.Version != 2 || currentAnnotation.Color != "#00ff00" {
		t.Fatalf("current annotation = %+v, want version 2 / #00ff00", currentAnnotation)
	}

	// Удаление аннотации и попытка воскресить её отложенной правкой.
	deleteOp := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntityAnnotation,
		EntityID:    annotationID,
		Operation:   syncer.OpDelete,
		DeviceID:    "device-a",
	}
	if _, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{deleteOp}}); err != nil {
		t.Fatalf("Push(delete) error = %v", err)
	}
	resurrect := editOp
	resurrect.OperationID = uuid.Must(uuid.NewV7()).String()
	resurrectedResp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{resurrect}})
	if err != nil {
		t.Fatalf("Push(resurrect) error = %v", err)
	}
	if resurrectedResp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("resurrect status = %q, want conflict", resurrectedResp.Results[0].Status)
	}
	if _, err := env.reading.GetAnnotation(ctx, env.userID, annotationID); err == nil {
		t.Fatal("deleted annotation was resurrected")
	}

	// Tombstone виден в pull.
	pull, err := env.service.Pull(ctx, env.userID, 0, 100)
	if err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	last := pull.Changes[len(pull.Changes)-1]
	if last.EntityType != syncer.EntityAnnotation || last.Operation != syncer.OpDelete {
		t.Fatalf("last journal entry = %+v, want annotation delete", last)
	}
}

func TestPushSettingsLWW(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	env := newTestEnv(t)

	older := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntitySettings,
		EntityID:    env.userID,
		Operation:   syncer.OpUpsert,
		Data:        json.RawMessage(`{"ui":{"language":"ru"},"_updatedAt":"2026-12-12T10:00:00Z"}`),
	}
	if resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{older}}); err != nil {
		t.Fatalf("Push(settings) error = %v", err)
	} else if resp.Results[0].Status != syncer.StatusApplied {
		t.Fatalf("settings status = %q, want applied", resp.Results[0].Status)
	}

	// Часовой пояс +03:00 — это 08:00 UTC, т.е. старше сохранённых 10:00 UTC.
	olderTZ := syncer.PushOperation{
		OperationID: uuid.Must(uuid.NewV7()).String(),
		EntityType:  syncer.EntitySettings,
		EntityID:    env.userID,
		Operation:   syncer.OpUpsert,
		Data:        json.RawMessage(`{"ui":{"language":"en"},"_updatedAt":"2026-12-12T11:00:00+03:00"}`),
	}
	resp, err := env.service.Push(ctx, env.userID, syncer.PushBatch{Operations: []syncer.PushOperation{olderTZ}})
	if err != nil {
		t.Fatalf("Push(older tz) error = %v", err)
	}
	if resp.Results[0].Status != syncer.StatusConflict {
		t.Fatalf("older tz status = %q, want conflict", resp.Results[0].Status)
	}
	stored, err := env.users.GetSettings(ctx, env.userID)
	if err != nil {
		t.Fatalf("GetSettings() error = %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(stored, &doc); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if doc["ui"].(map[string]any)["language"] != "ru" {
		t.Fatalf("stored language = %v, want ru", doc["ui"])
	}
}
