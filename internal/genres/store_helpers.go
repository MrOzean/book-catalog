package genres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// Resolver сопоставляет сырое значение жанра с каноническим ID.
type Resolver interface {
	Resolve(value string) (string, bool)
}

// ReplacePublicationGenreInputs заменяет исходные значения жанров
// публикации для одного источника (например, import) и пересчитывает
// эффективные связи с каноническими и сырыми жанрами. Значения других
// источников (manual/sidecar/rule) сохраняются.
func ReplacePublicationGenreInputs(
	ctx context.Context,
	tx *sql.Tx,
	publicationID []byte,
	resolver Resolver,
	source string,
	values []string,
) error {
	if source = strings.TrimSpace(source); source == "" {
		source = "import"
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM publication_genre_inputs
		WHERE publication_id = ? AND source = ?
	`, publicationID, source); err != nil {
		return fmt.Errorf("clear publication genre inputs: %w", err)
	}

	seen := make(map[string]struct{}, len(values))
	insert, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO publication_genre_inputs (
			publication_id, value_norm, value_display, source
		) VALUES (?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare publication genre input insert: %w", err)
	}
	defer insert.Close()
	for _, value := range values {
		display := strings.TrimSpace(value)
		norm := Normalize(display)
		if norm == "" {
			continue
		}
		if _, duplicate := seen[norm]; duplicate {
			continue
		}
		seen[norm] = struct{}{}
		if _, err := insert.ExecContext(ctx, publicationID, norm, display, source); err != nil {
			return fmt.Errorf("insert publication genre input: %w", err)
		}
	}
	return RecomputePublicationGenres(ctx, tx, publicationID, resolver)
}

// RecomputePublicationGenres пересобирает материализованные связи
// publication_genres и publication_raw_genres по всем исходным значениям
// публикации (publication_genre_inputs). При совпадении одного жанра из
// разных источников приоритет у manual, затем sidecar, rule, import.
func RecomputePublicationGenres(
	ctx context.Context,
	tx *sql.Tx,
	publicationID []byte,
	resolver Resolver,
) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM publication_genres WHERE publication_id = ?
	`, publicationID); err != nil {
		return fmt.Errorf("clear publication genres: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM publication_raw_genres WHERE publication_id = ?
	`, publicationID); err != nil {
		return fmt.Errorf("clear publication raw genres: %w", err)
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT value_norm, value_display, source
		FROM publication_genre_inputs
		WHERE publication_id = ?
		ORDER BY CASE source
			WHEN 'manual' THEN 0
			WHEN 'sidecar' THEN 1
			WHEN 'rule' THEN 2
			WHEN 'import' THEN 3
			ELSE 4
		END, value_norm
	`, publicationID)
	if err != nil {
		return fmt.Errorf("query publication genre inputs: %w", err)
	}
	type input struct {
		norm    string
		display string
		source  string
	}
	inputs := make([]input, 0)
	for rows.Next() {
		var item input
		if err := rows.Scan(&item.norm, &item.display, &item.source); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan publication genre input: %w", err)
		}
		inputs = append(inputs, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate publication genre inputs: %w", err)
	}
	_ = rows.Close()

	insertCanonical, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO publication_genres (publication_id, genre_id, source)
		VALUES (?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare publication genre insert: %w", err)
	}
	defer insertCanonical.Close()
	insertRaw, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO publication_raw_genres (publication_id, raw_id, source)
		VALUES (?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("prepare publication raw genre insert: %w", err)
	}
	defer insertRaw.Close()

	for _, item := range inputs {
		if resolver != nil {
			if genreID, ok := resolver.Resolve(item.norm); ok {
				if _, err := insertCanonical.ExecContext(ctx, publicationID, genreID, item.source); err != nil {
					return fmt.Errorf("insert publication genre: %w", err)
				}
				continue
			}
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO raw_genres (norm, display) VALUES (?, ?)
			ON CONFLICT (norm) DO NOTHING
		`, item.norm, item.display); err != nil {
			return fmt.Errorf("upsert raw genre: %w", err)
		}
		var rawID int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM raw_genres WHERE norm = ?`, item.norm).Scan(&rawID); err != nil {
			return fmt.Errorf("lookup raw genre: %w", err)
		}
		if _, err := insertRaw.ExecContext(ctx, publicationID, rawID, item.source); err != nil {
			return fmt.Errorf("insert publication raw genre: %w", err)
		}
	}
	return nil
}
