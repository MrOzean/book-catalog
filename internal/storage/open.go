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

// Databases держит раздельные SQLite-базы: каталог, пользователей и
// справочник жанров. Физически это разные файлы, поэтому перестроение
// каталога не затрагивает пользовательские данные, а правки справочника
// жанров не блокируют импорт каталога.
type Databases struct {
	Catalog *sqlite.DB
	Users   *sqlite.DB
	Genres  *sqlite.DB
}

// Open создаёт каталог данных при отсутствии и открывает базы
// (catalog.sqlite, users.sqlite и genres.sqlite) с общим лимитом
// reader-подключений.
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

	genres, err := sqlite.Open(filepath.Join(dataDir, "genres.sqlite"), maxDBReaders)
	if err != nil {
		_ = catalog.Close()
		_ = users.Close()
		return nil, fmt.Errorf("open genres database: %w", err)
	}

	logger().Info("databases opened", "path", dataDir, "max_db_readers", maxDBReaders)
	return &Databases{Catalog: catalog, Users: users, Genres: genres}, nil
}

// Migrate применяет миграции к catalog, genres и users.
func (d *Databases) Migrate(ctx context.Context) error {
	if err := MigrateCatalog(ctx, d.Catalog); err != nil {
		return err
	}
	if err := MigrateGenres(ctx, d.Genres); err != nil {
		return err
	}
	return MigrateUsers(ctx, d.Users)
}

// PingContext проверяет доступность всех баз через writer-пулы.
func (d *Databases) PingContext(ctx context.Context) error {
	if err := d.Catalog.PingContext(ctx); err != nil {
		return fmt.Errorf("catalog database: %w", err)
	}
	if err := d.Users.PingContext(ctx); err != nil {
		return fmt.Errorf("users database: %w", err)
	}
	if err := d.Genres.PingContext(ctx); err != nil {
		return fmt.Errorf("genres database: %w", err)
	}
	return nil
}

// PingReadersContext проверяет только reader-пулы всех баз: проба
// готовности не должна зависеть от writer'а, занятого длительной записью
// (импорт каталога).
func (d *Databases) PingReadersContext(ctx context.Context) error {
	if err := d.Catalog.PingReadersContext(ctx); err != nil {
		return fmt.Errorf("catalog database: %w", err)
	}
	if err := d.Users.PingReadersContext(ctx); err != nil {
		return fmt.Errorf("users database: %w", err)
	}
	if err := d.Genres.PingReadersContext(ctx); err != nil {
		return fmt.Errorf("genres database: %w", err)
	}
	return nil
}

// Close закрывает все базы, агрегируя ошибки закрытия.
func (d *Databases) Close() error {
	return errors.Join(d.Catalog.Close(), d.Users.Close(), d.Genres.Close())
}
