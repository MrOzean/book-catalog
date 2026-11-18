package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"bookcatalog/internal/storage/sqlite"
)

// Databases держит раздельные catalog/users SQLite. Физически это разные файлы,
// поэтому перестроение каталога не затрагивает пользовательские данные.
type Databases struct {
	Catalog *sqlite.DB
	Users   *sqlite.DB
}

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

	return &Databases{Catalog: catalog, Users: users}, nil
}

func (d *Databases) Migrate(ctx context.Context) error {
	if err := MigrateCatalog(ctx, d.Catalog); err != nil {
		return err
	}
	return MigrateUsers(ctx, d.Users)
}

func (d *Databases) PingContext(ctx context.Context) error {
	if err := d.Catalog.PingContext(ctx); err != nil {
		return fmt.Errorf("catalog database: %w", err)
	}
	if err := d.Users.PingContext(ctx); err != nil {
		return fmt.Errorf("users database: %w", err)
	}
	return nil
}

func (d *Databases) Close() error {
	return errors.Join(d.Catalog.Close(), d.Users.Close())
}
