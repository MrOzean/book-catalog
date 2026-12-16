package storage

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"time"

	"github.com/pressly/goose/v3"

	"bookcatalog/internal/storage/sqlite"
)

// migrations содержит SQL-миграции goose для обеих баз. Версионность —
// префиксы файлов (NNNN_имя.sql); вперёд откаты не предусмотрены.
//
//go:embed migrations
var migrations embed.FS

// MigrateCatalog применяет к catalog.sqlite все неприменённые миграции
// goose через writer-пул (миграции — пишущие операции).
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
	started := time.Now()
	applied, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply catalog migrations: %w", err)
	}
	logger().Info("migrations applied", "db", "catalog", "count", len(applied), "duration", time.Since(started))
	return nil
}

// MigrateGenres применяет миграции genres.sqlite: справочник жанров,
// локализованные названия, алиасы и служебные метаданные.
func MigrateGenres(ctx context.Context, db *sqlite.DB) error {
	genresMigrations, err := fs.Sub(migrations, "migrations/genres")
	if err != nil {
		return fmt.Errorf("load genres migrations: %w", err)
	}

	provider, err := goose.NewProvider(goose.DialectSQLite3, db.Writer(), genresMigrations)
	if err != nil {
		return fmt.Errorf("create genres migration provider: %w", err)
	}

	started := time.Now()
	applied, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply genres migrations: %w", err)
	}
	logger().Info("migrations applied", "db", "genres", "count", len(applied), "duration", time.Since(started))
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

	started := time.Now()
	applied, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply users migrations: %w", err)
	}
	logger().Info("migrations applied", "db", "users", "count", len(applied), "duration", time.Since(started))
	return nil
}
