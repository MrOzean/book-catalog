package storage

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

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

// TestMigrateUsersMovesOIDCColumnsToIdentities проверяет апгрейд схемы
// пользователей: колонки oidc_issuer/oidc_subject превращаются в строки
// таблицы user_identities без потери данных.
func TestMigrateUsersMovesOIDCColumnsToIdentities(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	database, err := sqlite.Open(filepath.Join(t.TempDir(), "users.sqlite"), 1)
	if err != nil {
		t.Fatalf("sqlite.Open() error = %v", err)
	}
	defer database.Close()

	usersMigrations, err := fs.Sub(migrations, "migrations/users")
	if err != nil {
		t.Fatalf("fs.Sub() error = %v", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, database.Writer(), usersMigrations)
	if err != nil {
		t.Fatalf("goose.NewProvider() error = %v", err)
	}

	// Старая схема (до user_identities) и OIDC-пользователь в ней.
	if _, err := provider.UpTo(ctx, 2); err != nil {
		t.Fatalf("UpTo(2) error = %v", err)
	}
	if _, err := database.Writer().ExecContext(ctx, `
		INSERT INTO users (id, login, display_name, password_hash, role, oidc_issuer, oidc_subject, created_at, updated_at)
		VALUES (?, 'erin', 'Erin', '', 'reader', 'https://idp.example.com', 'subject-1', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')
	`, make([]byte, 16)); err != nil {
		t.Fatalf("insert legacy OIDC user error = %v", err)
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatalf("Up() error = %v", err)
	}

	var issuer, subject string
	err = database.Reader().QueryRowContext(ctx, `
		SELECT issuer, subject FROM user_identities
	`).Scan(&issuer, &subject)
	if err != nil {
		t.Fatalf("query user_identities error = %v", err)
	}
	if issuer != "https://idp.example.com" || subject != "subject-1" {
		t.Errorf("identity = %q/%q, want перенесённые значения", issuer, subject)
	}

	// Старые колонки удалены.
	var count int
	err = database.Reader().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM pragma_table_info('users') WHERE name LIKE 'oidc_%'
	`).Scan(&count)
	if err != nil {
		t.Fatalf("pragma_table_info error = %v", err)
	}
	if count != 0 {
		t.Errorf("oidc_* columns in users = %d, want 0", count)
	}
}
