package maintenance

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func openTestDB(t *testing.T) *sqlite.DB {
	t.Helper()
	database, err := sqlite.Open(filepath.Join(t.TempDir(), "catalog.sqlite"), 2)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := storage.MigrateCatalog(context.Background(), database); err != nil {
		t.Fatalf("MigrateCatalog() error = %v", err)
	}
	return database
}

func TestServiceRunsMaintenanceOnStart(t *testing.T) {
	t.Parallel()

	service := NewService(openTestDB(t), time.Hour, time.Minute, testLogger())
	service.Start(context.Background())
	defer service.Stop()

	status := service.Status()
	if !status.Enabled {
		t.Error("enabled = false, want true")
	}
	if status.RunCount != 1 {
		t.Errorf("runCount = %d, want 1 after immediate first run", status.RunCount)
	}
	if status.LastError != "" {
		t.Errorf("lastError = %q, want empty", status.LastError)
	}
	if status.LastRunAt == "" {
		t.Error("lastRunAt is empty")
	}
	if status.NextRunAt == "" {
		t.Error("nextRunAt is empty")
	}
	if status.StartedAt == "" {
		t.Error("startedAt is empty")
	}
	if status.Interval != time.Hour.String() {
		t.Errorf("interval = %q, want %q", status.Interval, time.Hour.String())
	}
}

func TestTriggerAsyncRunsOutOfSchedule(t *testing.T) {
	t.Parallel()

	service := NewService(openTestDB(t), time.Hour, time.Minute, testLogger())
	service.Start(context.Background())
	defer service.Stop()

	service.TriggerAsync()

	deadline := time.Now().Add(5 * time.Second)
	for service.Status().RunCount < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("runCount = %d, want 2 after TriggerAsync", service.Status().RunCount)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if status := service.Status(); status.LastError != "" {
		t.Errorf("lastError = %q, want empty", status.LastError)
	}
}

func TestTriggerAsyncDisabledServiceIsNoOp(t *testing.T) {
	t.Parallel()

	service := NewService(openTestDB(t), 0, time.Minute, testLogger())
	service.Start(context.Background())
	defer service.Stop()

	service.TriggerAsync()
	time.Sleep(20 * time.Millisecond)
	if status := service.Status(); status.RunCount != 0 {
		t.Errorf("runCount = %d, want 0 for disabled service", status.RunCount)
	}
}

func TestServiceDisabled(t *testing.T) {
	t.Parallel()

	service := NewService(openTestDB(t), 0, time.Minute, testLogger())
	service.Start(context.Background())
	defer service.Stop()

	status := service.Status()
	if status.Enabled {
		t.Error("enabled = true, want false for zero interval")
	}
	if status.RunCount != 0 {
		t.Errorf("runCount = %d, want 0 when disabled", status.RunCount)
	}
}

func TestServiceRunsOnEachTick(t *testing.T) {
	t.Parallel()

	service := NewService(openTestDB(t), 20*time.Millisecond, time.Minute, testLogger())
	service.Start(context.Background())
	defer service.Stop()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if service.Status().RunCount >= 3 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("runCount = %d, want at least 3 ticks", service.Status().RunCount)
}

func TestServiceStopWaitsForRun(t *testing.T) {
	t.Parallel()

	service := NewService(openTestDB(t), time.Hour, time.Minute, testLogger())
	service.Start(context.Background())
	service.Stop()

	// После Stop горутина завершена; повторный Stop безопасен.
	service.Stop()
	if got := service.Status().RunCount; got != 1 {
		t.Errorf("runCount = %d, want 1", got)
	}
}

func TestBackgroundMaintenanceDoesNotWaitForActiveWriter(t *testing.T) {
	t.Parallel()

	database := openTestDB(t)
	tx, err := database.Writer().BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTx() error = %v", err)
	}
	// DDL гарантированно переводит транзакцию в режим записи и держит
	// writer-lock до Rollback. Фоновый PASSIVE-чекпоинт обязан просто
	// сообщить busy=1, а не ждать освобождения записи, как FULL/TRUNCATE.
	if _, err := tx.ExecContext(context.Background(), "CREATE TABLE maintenance_lock_test (id INTEGER)"); err != nil {
		_ = tx.Rollback()
		t.Fatalf("acquire writer lock: %v", err)
	}
	defer tx.Rollback()

	service := NewService(database, time.Hour, time.Minute, testLogger())
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := service.checkpoint(ctx, checkpointPassive); err != nil {
		t.Fatalf("passive checkpoint waited for active writer: %v", err)
	}
}

func TestStatusIncludesErrorOnFailure(t *testing.T) {
	t.Parallel()

	database := openTestDB(t)
	// Закрываем пул, чтобы чекпоинт упал с ошибкой.
	database.Close()

	service := NewService(database, time.Hour, time.Minute, testLogger())
	service.Start(context.Background())
	defer service.Stop()

	status := service.Status()
	if status.LastError == "" {
		t.Error("lastError is empty, want failure recorded")
	}
	if !strings.Contains(status.LastError, "checkpoint") {
		t.Errorf("lastError = %q, want checkpoint-related", status.LastError)
	}
	if status.RunCount != 1 {
		t.Errorf("runCount = %d, want 1 (failed run still counts)", status.RunCount)
	}
}
