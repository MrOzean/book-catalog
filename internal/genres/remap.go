package genres

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/google/uuid"
)

// ProgressFunc сообщает о ходе фонового пересчёта.
type ProgressFunc func(processed, total int64)

// RemapResult — итог пересчёта жанров публикаций.
type RemapResult struct {
	Publications int64 `json:"publications"`
}

const remapBatchSize = 200

func encodeUUIDBytes(id uuid.UUID) []byte {
	value := make([]byte, 16)
	copy(value, id[:])
	return value
}

func decodeUUIDBytes(value []byte) (uuid.UUID, error) {
	var id uuid.UUID
	if len(value) != 16 {
		return uuid.Nil, fmt.Errorf("invalid UUID length %d", len(value))
	}
	copy(id[:], value)
	return id, nil
}

// BackfillCatalog переносит жанры из устаревшей JSON-колонки
// publications.genres в денормализованные таблицы: создаёт исходные
// значения, резолвит их через текущий справочник/алиасы и очищает
// JSON-колонку. Возвращает число обработанных публикаций.
func (service *Service) BackfillCatalog(ctx context.Context, progress ProgressFunc) (int64, error) {
	if service.catalogDB == nil {
		return 0, fmt.Errorf("%w: catalog database is not configured", ErrValidation)
	}
	var total int64
	if err := service.catalogDB.Reader().QueryRowContext(ctx, `
		SELECT COUNT(*) FROM publications
		WHERE genres IS NOT NULL AND trim(genres) NOT IN ('', '[]')
	`).Scan(&total); err != nil {
		return 0, fmt.Errorf("count publications to backfill genres: %w", err)
	}
	if total == 0 {
		return 0, nil
	}
	var (
		processed int64
		lastID    []byte
	)
	for {
		query := `
			SELECT id, genres FROM publications
			WHERE genres IS NOT NULL AND trim(genres) NOT IN ('', '[]')
		`
		args := make([]any, 0, 2)
		if lastID != nil {
			query += " AND id > ?"
			args = append(args, lastID)
		}
		query += " ORDER BY id LIMIT ?"
		args = append(args, remapBatchSize)
		rows, err := service.catalogDB.Reader().QueryContext(ctx, query, args...)
		if err != nil {
			return processed, fmt.Errorf("query publications to backfill genres: %w", err)
		}
		type legacyRow struct {
			id     []byte
			genres string
		}
		batch := make([]legacyRow, 0, remapBatchSize)
		for rows.Next() {
			var row legacyRow
			if err := rows.Scan(&row.id, &row.genres); err != nil {
				_ = rows.Close()
				return processed, fmt.Errorf("scan publication genres to backfill: %w", err)
			}
			batch = append(batch, row)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return processed, fmt.Errorf("iterate publications to backfill genres: %w", err)
		}
		_ = rows.Close()
		if len(batch) == 0 {
			break
		}
		lastID = append([]byte(nil), batch[len(batch)-1].id...)
		changed := make([]uuid.UUID, 0, len(batch))
		err = service.inTx(ctx, func(tx *sql.Tx) error {
			for _, row := range batch {
				var values []string
				if err := json.Unmarshal([]byte(row.genres), &values); err != nil {
					// Битые данные не роняем: очищаем колонку, как будто жанров нет.
					values = nil
				}
				if err := ReplacePublicationGenreInputs(ctx, tx, row.id, service, "import", values); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE publications SET genres = '[]' WHERE id = ?`, row.id); err != nil {
					return fmt.Errorf("clear legacy publication genres: %w", err)
				}
				if id, err := decodeUUIDBytes(row.id); err == nil {
					changed = append(changed, id)
				}
			}
			return nil
		})
		if err != nil {
			return processed, err
		}
		service.notifyIndexChanged(ctx, changed)
		processed += int64(len(batch))
		if progress != nil {
			progress(processed, total)
		}
		if len(batch) < remapBatchSize {
			break
		}
	}
	return processed, nil
}

// RemapValues пересчитывает жанры публикаций, у которых есть исходное
// значение с одним из указанных нормализованных ключей (например, после
// создания/изменения/отключения алиаса).
func (service *Service) RemapValues(ctx context.Context, norms []string, progress ProgressFunc) (RemapResult, error) {
	if service.catalogDB == nil {
		return RemapResult{}, fmt.Errorf("%w: catalog database is not configured", ErrValidation)
	}
	unique := make([]string, 0, len(norms))
	seen := make(map[string]struct{}, len(norms))
	for _, norm := range norms {
		norm = Normalize(norm)
		if norm == "" {
			continue
		}
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		unique = append(unique, norm)
	}
	if len(unique) == 0 {
		return RemapResult{}, nil
	}
	ids := make(map[uuid.UUID]struct{})
	const normChunk = 500
	for start := 0; start < len(unique); start += normChunk {
		end := min(start+normChunk, len(unique))
		chunk := unique[start:end]
		placeholders := questionPlaceholders(len(chunk))
		args := make([]any, len(chunk))
		for i, norm := range chunk {
			args[i] = norm
		}
		rows, err := service.catalogDB.Reader().QueryContext(ctx, `
			SELECT DISTINCT publication_id
			FROM publication_genre_inputs
			WHERE value_norm IN (`+placeholders+`)
		`, args...)
		if err != nil {
			return RemapResult{}, fmt.Errorf("query publications for genre remap: %w", err)
		}
		for rows.Next() {
			var rawID []byte
			if err := rows.Scan(&rawID); err != nil {
				_ = rows.Close()
				return RemapResult{}, fmt.Errorf("scan publication id for genre remap: %w", err)
			}
			id, err := decodeUUIDBytes(rawID)
			if err != nil {
				_ = rows.Close()
				return RemapResult{}, err
			}
			ids[id] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return RemapResult{}, fmt.Errorf("iterate publications for genre remap: %w", err)
		}
		_ = rows.Close()
	}
	ordered := make([]uuid.UUID, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	sort.Slice(ordered, func(i, j int) bool { return bytes.Compare(ordered[i][:], ordered[j][:]) < 0 })
	return service.remapIDs(ctx, ordered, progress)
}

// RemapAll пересчитывает жанры всех публикаций, у которых есть исходные
// значения (полный прогон после массовых изменений справочника).
func (service *Service) RemapAll(ctx context.Context, progress ProgressFunc) (RemapResult, error) {
	if service.catalogDB == nil {
		return RemapResult{}, fmt.Errorf("%w: catalog database is not configured", ErrValidation)
	}
	var total int64
	if err := service.catalogDB.Reader().QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT publication_id) FROM publication_genre_inputs
	`).Scan(&total); err != nil {
		return RemapResult{}, fmt.Errorf("count publications for genre remap: %w", err)
	}
	var (
		processed int64
		lastID    []byte
		result    RemapResult
	)
	for {
		query := `SELECT DISTINCT publication_id FROM publication_genre_inputs`
		args := make([]any, 0, 2)
		if lastID != nil {
			query += " WHERE publication_id > ?"
			args = append(args, lastID)
		}
		query += " ORDER BY publication_id LIMIT ?"
		args = append(args, remapBatchSize)
		rows, err := service.catalogDB.Reader().QueryContext(ctx, query, args...)
		if err != nil {
			return result, fmt.Errorf("query publications for full genre remap: %w", err)
		}
		ids := make([]uuid.UUID, 0, remapBatchSize)
		for rows.Next() {
			var rawID []byte
			if err := rows.Scan(&rawID); err != nil {
				_ = rows.Close()
				return result, fmt.Errorf("scan publication id for full genre remap: %w", err)
			}
			id, err := decodeUUIDBytes(rawID)
			if err != nil {
				_ = rows.Close()
				return result, err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return result, fmt.Errorf("iterate publications for full genre remap: %w", err)
		}
		_ = rows.Close()
		if len(ids) == 0 {
			break
		}
		lastID = encodeUUIDBytes(ids[len(ids)-1])
		remapped, err := service.remapIDs(ctx, ids, nil)
		if err != nil {
			return result, err
		}
		result.Publications += remapped.Publications
		processed += remapped.Publications
		if progress != nil {
			progress(processed, total)
		}
		if len(ids) < remapBatchSize {
			break
		}
	}
	return result, nil
}

func (service *Service) remapIDs(ctx context.Context, ids []uuid.UUID, progress ProgressFunc) (RemapResult, error) {
	var result RemapResult
	total := int64(len(ids))
	for start := 0; start < len(ids); start += remapBatchSize {
		end := min(start+remapBatchSize, len(ids))
		batchIDs := ids[start:end]
		err := service.inTx(ctx, func(tx *sql.Tx) error {
			for _, id := range batchIDs {
				if err := RecomputePublicationGenres(ctx, tx, encodeUUIDBytes(id), service); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return result, err
		}
		service.notifyIndexChanged(ctx, batchIDs)
		result.Publications += int64(len(batchIDs))
		if progress != nil {
			progress(result.Publications, total)
		}
	}
	return result, nil
}

func (service *Service) inTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := service.catalogDB.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin genre remap transaction: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit genre remap transaction: %w", err)
	}
	return nil
}

func (service *Service) notifyIndexChanged(ctx context.Context, ids []uuid.UUID) {
	if len(ids) == 0 || service.indexUpdater == nil {
		return
	}
	if err := service.indexUpdater(ctx, ids); err != nil {
		service.logger.WarnContext(ctx, "update search index after genre remap failed",
			"count", len(ids), "error", err)
	}
}

func questionPlaceholders(count int) string {
	if count <= 0 {
		return ""
	}
	result := make([]byte, 0, count*2-1)
	for i := 0; i < count; i++ {
		if i > 0 {
			result = append(result, ',')
		}
		result = append(result, '?')
	}
	return string(result)
}
