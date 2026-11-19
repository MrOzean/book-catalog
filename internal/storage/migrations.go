package storage

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"

	"bookcatalog/internal/storage/sqlite"
)

//go:embed migrations
var migrations embed.FS

func MigrateCatalog(ctx context.Context, db *sqlite.DB) error {
	catalogMigrations, err := fs.Sub(migrations, "migrations/catalog")
	if err != nil {
		return fmt.Errorf("load catalog migrations: %w", err)
	}

	provider, err := goose.NewProvider(goose.DialectSQLite3, db.Writer(), catalogMigrations)
	if err != nil {
		return fmt.Errorf("create catalog migration provider: %w", err)
	}

	// Provider не владеет *sql.DB: Provider.Close закрывает переданный пул,
	// поэтому закрытие соединений выполняет storage.Databases.Close().
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply catalog migrations: %w", err)
	}
	return nil
}

// MigrateUsers применяет миграции users.sqlite: пользователи, сессии,
// OIDC-идентичности. Catalog не блокируется этой работой: базы раздельные.
func MigrateUsers(ctx context.Context, db *sqlite.DB) error {
	usersMigrations, err := fs.Sub(migrations, "migrations/users")
	if err != nil {
		return fmt.Errorf("load users migrations: %w", err)
	}

	provider, err := goose.NewProvider(goose.DialectSQLite3, db.Writer(), usersMigrations)
	if err != nil {
		return fmt.Errorf("create users migration provider: %w", err)
	}

	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply users migrations: %w", err)
	}
	return nil
}
