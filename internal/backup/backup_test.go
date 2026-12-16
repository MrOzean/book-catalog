package backup

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"bookcatalog/internal/storage"
	"bookcatalog/internal/users"
	userssqlite "bookcatalog/internal/users/sqlite"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func openTestDatabases(t *testing.T, dataDir string) *storage.Databases {
	t.Helper()
	databases, err := storage.Open(dataDir, 2)
	if err != nil {
		t.Fatalf("storage.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = databases.Close() })
	if err := databases.Migrate(context.Background()); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	return databases
}

func openUnmanagedDatabases(t *testing.T, dataDir string) *storage.Databases {
	t.Helper()
	databases, err := storage.Open(dataDir, 2)
	if err != nil {
		t.Fatalf("storage.Open() error = %v", err)
	}
	if err := databases.Migrate(context.Background()); err != nil {
		_ = databases.Close()
		t.Fatalf("Migrate() error = %v", err)
	}
	return databases
}

func TestBackupAndRestoreRoundTrip(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	databases := openTestDatabases(t, dataDir)

	userService := users.NewService(userssqlite.NewStore(databases.Users), testLogger(), users.DefaultSessionTTL)
	created, err := userService.Create(ctx, users.CreateUserInput{
		Login: "keeper", Password: "backup password", Role: users.RoleAdmin,
	})
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	backupDir := filepath.Join(t.TempDir(), "backup")
	manifest, err := Backup(ctx, databases, backupDir)
	if err != nil {
		t.Fatalf("Backup() error = %v", err)
	}
	if manifest.Version != 1 || len(manifest.Files) != 3 {
		t.Errorf("manifest = %+v", manifest)
	}
	for _, name := range []string{"catalog.sqlite", "users.sqlite", "genres.sqlite", "backup.json"} {
		if _, err := os.Stat(filepath.Join(backupDir, name)); err != nil {
			t.Errorf("backup file %s is missing: %v", name, err)
		}
	}

	// Портим исходные данные: бэкап должен вернуть состояние на момент копии.
	if err := userService.SetPassword(ctx, created.ID, "changed password"); err != nil {
		t.Fatalf("SetPassword() error = %v", err)
	}

	restoreDir := t.TempDir()
	renamed, err := Restore(ctx, restoreDir, backupDir)
	if err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if len(renamed) != 0 {
		t.Errorf("renamed on empty restore dir = %v, want none", renamed)
	}

	restored := openTestDatabases(t, restoreDir)
	restoredUsers := users.NewService(userssqlite.NewStore(restored.Users), testLogger(), users.DefaultSessionTTL)
	session, user, err := restoredUsers.Login(ctx, "keeper", "backup password")
	if err != nil {
		t.Fatalf("Login() with backup password error = %v", err)
	}
	_ = session
	if user.ID != created.ID || user.Role != users.RoleAdmin {
		t.Errorf("restored user = %+v", user)
	}
	if _, _, err := restoredUsers.Login(ctx, "keeper", "changed password"); err == nil {
		t.Error("Login() with post-backup password succeeded, want rejection")
	}
}

func TestBackupRefusesToOverwriteExistingFiles(t *testing.T) {
	t.Parallel()

	databases := openTestDatabases(t, t.TempDir())
	backupDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(backupDir, "catalog.sqlite"), []byte("x"), 0o644); err != nil {
		t.Fatalf("seed existing file: %v", err)
	}
	if _, err := Backup(context.Background(), databases, backupDir); err == nil {
		t.Error("Backup() over existing target error = nil, want refusal")
	}
}

func TestRestoreRequiresBackupFiles(t *testing.T) {
	t.Parallel()
	if _, err := Restore(context.Background(), t.TempDir(), t.TempDir()); err == nil {
		t.Error("Restore() without backup files error = nil, want refusal")
	}
}

func TestRestorePreservesExistingDatabases(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dataDir := t.TempDir()
	// Restore требует, чтобы базы были закрыты (на Windows открытый пул
	// держит файлы): закрываем вручную до вызова — как остановленный сервер.
	databases := openUnmanagedDatabases(t, dataDir)
	backupDir := filepath.Join(t.TempDir(), "backup")
	if _, err := Backup(ctx, databases, backupDir); err != nil {
		_ = databases.Close()
		t.Fatalf("Backup() error = %v", err)
	}
	if err := databases.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	renamed, err := Restore(ctx, dataDir, backupDir)
	if err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if len(renamed) == 0 {
		t.Error("Restore() did not preserve existing files")
	}
	for _, path := range renamed {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("preserved file %s is missing: %v", path, err)
		}
	}
}
