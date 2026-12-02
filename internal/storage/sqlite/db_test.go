package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenConfiguresSQLite(t *testing.T) {
	t.Parallel()

	database, err := Open(filepath.Join(t.TempDir(), "catalog.sqlite"), 2)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer database.Close()

	var journalMode string
	if err := database.Writer().QueryRowContext(context.Background(), "PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatalf("query writer journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Errorf("writer journal_mode = %q, want %q", journalMode, "wal")
	}

	var foreignKeys int
	if err := database.Reader().QueryRowContext(context.Background(), "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatalf("query reader foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Errorf("reader foreign_keys = %d, want 1", foreignKeys)
	}

	// Авточекпоинт отключён: чанкованный импорт коммитит сотни раз, и
	// синхронная копия WAL на каждом коммите замедляла его вдвое.
	// Чекпоинт — работа maintenance и внеочередного прогона после импорта.
	var autocheckpoint int
	if err := database.Writer().QueryRowContext(context.Background(), "PRAGMA wal_autocheckpoint").Scan(&autocheckpoint); err != nil {
		t.Fatalf("query writer wal_autocheckpoint: %v", err)
	}
	if autocheckpoint != 0 {
		t.Errorf("writer wal_autocheckpoint = %d, want 0", autocheckpoint)
	}

	if err := database.PingContext(context.Background()); err != nil {
		t.Errorf("PingContext() error = %v", err)
	}
}

func TestOpenRejectsInvalidConfiguration(t *testing.T) {
	t.Parallel()

	if _, err := Open("", 1); err == nil {
		t.Error("Open() error = nil, want an empty path error")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "catalog.sqlite"), 0); err == nil {
		t.Error("Open() error = nil, want an invalid readers error")
	}
}
