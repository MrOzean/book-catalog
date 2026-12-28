package readingsqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

func TestKOSyncProgressStoreLWWAndOpenModeNilUser(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newTestStore(t)
	// Nil UUID — синтетический пользователь open mode (нет FK на users).
	userID := uuid.Nil

	entry := reading.KOSyncProgress{
		Document: "59d481d168cca6267322f150c5f6a2a3", Progress: "/body/DocFragment[11]/body/div/p[7]/text().123",
		Percentage: 0.4213, Device: "Kobo_clara", DeviceID: "1A2B3C4D5E6F", Timestamp: time.Now().Unix(),
	}
	if _, err := store.UpsertKOSyncProgress(ctx, userID, entry); err != nil {
		t.Fatalf("UpsertKOSyncProgress() error = %v", err)
	}

	got, err := store.GetKOSyncProgress(ctx, userID, entry.Document)
	if err != nil || got != entry {
		t.Fatalf("GetKOSyncProgress() = %+v, %v; want %+v", got, err, entry)
	}

	// LWW: меньший процент перезаписывает поздней записью (K-PUT-5).
	entry.Percentage = 0.1
	entry.Progress = "2"
	entry.DeviceID = "" // device_id больше не слали — на GET опускается.
	entry.Timestamp++
	if _, err := store.UpsertKOSyncProgress(ctx, userID, entry); err != nil {
		t.Fatalf("second UpsertKOSyncProgress() error = %v", err)
	}
	got, err = store.GetKOSyncProgress(ctx, userID, entry.Document)
	if err != nil || got.Percentage != 0.1 || got.Progress != "2" || got.DeviceID != "" {
		t.Fatalf("after LWW = %+v, err %v", got, err)
	}

	// Изоляция по пользователю.
	other := uuid.Must(uuid.NewV7())
	if _, err := store.GetKOSyncProgress(ctx, other, entry.Document); !errors.Is(err, reading.ErrKOSyncProgressNotFound) {
		t.Errorf("other user GetKOSyncProgress error = %v, want ErrKOSyncProgressNotFound", err)
	}
	if _, err := store.GetKOSyncProgress(ctx, userID, "nonexistent"); !errors.Is(err, reading.ErrKOSyncProgressNotFound) {
		t.Errorf("unknown document error = %v, want ErrKOSyncProgressNotFound", err)
	}
}

func TestReadingServiceKOSyncProgressMethods(t *testing.T) {
	t.Parallel()

	database, err := sqlite.Open(t.TempDir()+"/users.sqlite", 2)
	if err != nil {
		t.Fatalf("sqlite.Open: %v", err)
	}
	defer database.Close()
	ctx := context.Background()
	if err := storage.MigrateUsers(ctx, database); err != nil {
		t.Fatalf("MigrateUsers: %v", err)
	}
	store := NewStore(database)
	service := reading.NewService(store, nil, nil, 0)

	if _, err := service.SaveKOSyncProgress(ctx, uuid.Nil, reading.KOSyncProgress{
		Document: "doc1", Progress: "7", Percentage: 1.5, Device: "Kindle",
	}); err != nil {
		t.Fatalf("SaveKOSyncProgress() error = %v", err)
	}
	got, found, err := service.GetKOSyncProgress(ctx, uuid.Nil, "doc1")
	if err != nil || !found {
		t.Fatalf("GetKOSyncProgress() found=%v err=%v", found, err)
	}
	if got.Percentage != 1 || got.Timestamp == 0 {
		t.Errorf("service clamped entry = %+v (percentage должен быть клампнут к 1, timestamp заполнен)", got)
	}
	if _, found, err := service.GetKOSyncProgress(ctx, uuid.Nil, "missing"); err != nil || found {
		t.Errorf("unknown document found=%v err=%v, want found=false, err=nil", found, err)
	}
}
