package genres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	"bookcatalog/internal/storage/sqlite"
)

// Seed заполняет genres.sqlite встроенным каталогом: группы, листовые жанры,
// локализованные названия и стартовые алиасы (явно перечисленные в JSON).
// Идемпотентно и безопасно для админских правок: существующие алиасы не
// перезаписываются и не включаются повторно, пользовательские записи не
// затрагиваются.
func Seed(ctx context.Context, db *sqlite.DB) error {
	catalog, err := BuiltinCatalog()
	if err != nil {
		return err
	}
	now := formatTime(time.Now().UTC())
	tx, err := db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin genres seed: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, group := range catalog.Groups {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO genre_groups (id, code, sort_order, origin, created_at, updated_at)
			VALUES (?, ?, ?, 'builtin', ?, ?)
			ON CONFLICT (id) DO UPDATE SET
				code = excluded.code,
				sort_order = excluded.sort_order,
				updated_at = excluded.updated_at
		`, group.ID, group.Code, group.Order, now, now); err != nil {
			return fmt.Errorf("seed genre group %s: %w", group.ID, err)
		}
		for lang, name := range group.Names {
			if err := upsertName(ctx, tx, "group", group.ID, lang, name, now); err != nil {
				return err
			}
		}
		for _, genre := range group.Genres {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO genres (id, group_id, code, sort_order, origin, created_at, updated_at)
				VALUES (?, ?, ?, ?, 'builtin', ?, ?)
				ON CONFLICT (id) DO UPDATE SET
					group_id = excluded.group_id,
					code = excluded.code,
					sort_order = excluded.sort_order,
					updated_at = excluded.updated_at
			`, genre.ID, group.ID, genre.Code, genre.Order, now, now); err != nil {
				return fmt.Errorf("seed genre %s: %w", genre.ID, err)
			}
			for lang, name := range genre.Names {
				if err := upsertName(ctx, tx, "genre", genre.ID, lang, name, now); err != nil {
					return err
				}
			}
			for _, alias := range genre.Aliases {
				norm := Normalize(alias)
				if norm == "" {
					continue
				}
				aliasID := builtinAliasID(norm)
				if _, err := tx.ExecContext(ctx, `
					INSERT OR IGNORE INTO genre_aliases (
						id, genre_id, alias, alias_norm, origin, enabled, created_at, updated_at
					) VALUES (?, ?, ?, ?, 'builtin', 1, ?, ?)
				`, aliasID, genre.ID, trimSpace(alias), norm, now, now); err != nil {
					return fmt.Errorf("seed alias %q: %w", alias, err)
				}
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO meta (key, value) VALUES ('dictionary_version', ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value
	`, fmt.Sprintf("%d", catalog.Version)); err != nil {
		return fmt.Errorf("seed genres meta: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO meta (key, value) VALUES ('seeded_at', ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value
	`, now); err != nil {
		return fmt.Errorf("seed genres meta: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit genres seed: %w", err)
	}
	return nil
}

func upsertName(ctx context.Context, tx *sql.Tx, entityType, entityID, lang, name, now string) error {
	if err := validateName(lang, name); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO genre_names (entity_type, entity_id, lang, name)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (entity_type, entity_id, lang) DO UPDATE SET name = excluded.name
	`, entityType, entityID, lang, name); err != nil {
		return fmt.Errorf("seed name %s/%s/%s: %w", entityType, entityID, lang, err)
	}
	return nil
}

func builtinAliasID(norm string) string {
	sum := sha256.Sum256([]byte(norm))
	return "builtin:" + hex.EncodeToString(sum[:16])
}
