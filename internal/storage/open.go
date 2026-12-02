package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"bookcatalog/internal/storage/sqlite"
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "storage") }

// Databases держит раздельные catalog/users SQLite. Физически это разные файлы,
// поэтому перестроение каталога не затрагивает пользовательские данные.
type Databases struct {
	Catalog *sqlite.DB
	Users   *sqlite.DB
}

// Open создаёт каталог данных при отсутствии и открывает обе базы
// (catalog.sqlite и users.sqlite) с общим лимитом reader-подключений.
func Open(dataDir string, maxDBReaders int) (*Databases, error) {
	if dataDir == "" {
		return nil, errors.New("data directory is required")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}

	catalog, err := sqlite.Open(filepath.Join(dataDir, "catalog.sqlite"), maxDBReaders)
	if err != nil {
		return nil, fmt.Errorf("open catalog database: %w", err)
	}

	users, err := sqlite.Open(filepath.Join(dataDir, "users.sqlite"), maxDBReaders)
	if err != nil {
		_ = catalog.Close()
		return nil, fmt.Errorf("open users database: %w", err)
	}

	logger().Info("databases opened", "path", dataDir, "max_db_readers", maxDBReaders)
	return &Databases{Catalog: catalog, Users: users}, nil
}

// Migrate применяет миграции сначала к catalog, затем к users.
func (d *Databases) Migrate(ctx context.Context) error {
	if err := MigrateCatalog(ctx, d.Catalog); err != nil {
		return err
	}
	return MigrateUsers(ctx, d.Users)
}

// PingContext проверяет доступность обеих баз через writer-пулы.
func (d *Databases) PingContext(ctx context.Context) error {
	if err := d.Catalog.PingContext(ctx); err != nil {
		return fmt.Errorf("catalog database: %w", err)
	}
	if err := d.Users.PingContext(ctx); err != nil {
		return fmt.Errorf("users database: %w", err)
	}
	return nil
}

// PingReadersContext проверяет только reader-пулы обеих баз: проба
// готовности не должна зависеть от writer'а, занятого длительной записью
// (импорт каталога).
func (d *Databases) PingReadersContext(ctx context.Context) error {
	if err := d.Catalog.PingReadersContext(ctx); err != nil {
		return fmt.Errorf("catalog database: %w", err)
	}
	if err := d.Users.PingReadersContext(ctx); err != nil {
		return fmt.Errorf("users database: %w", err)
	}
	return nil
}

// Close закрывает обе базы, агрегируя ошибки закрытия.
func (d *Databases) Close() error {
	return errors.Join(d.Catalog.Close(), d.Users.Close())
}
