package storage

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"bookcatalog/internal/storage/sqlite"
)

func TestMigrateCatalogIsIdempotent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	database, err := sqlite.Open(filepath.Join(t.TempDir(), "catalog.sqlite"), 1)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer database.Close()

	for i := 0; i < 2; i++ {
		if err := MigrateCatalog(ctx, database); err != nil {
			t.Fatalf("MigrateCatalog() run %d error = %v", i+1, err)
		}
	}

	var tableName string
	err = database.Reader().QueryRowContext(ctx, `
		SELECT name
		FROM sqlite_master
		WHERE type = 'table' AND name = 'libraries'
	`).Scan(&tableName)
	if err != nil {
		t.Fatalf("query libraries table: %v", err)
	}
	if tableName != "libraries" {
		t.Errorf("table = %q, want %q", tableName, "libraries")
	}

	var rowid int
	err = database.Reader().QueryRowContext(ctx, "SELECT rowid FROM libraries").Scan(&rowid)
	if err == nil || !strings.Contains(err.Error(), "no such column: rowid") {
		t.Errorf("rowid query error = %v, want no such column", err)
	}
}
