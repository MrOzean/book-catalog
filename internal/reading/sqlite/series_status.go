package readingsqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/syncer"
)

// Независимые статусы комиксных серий (миграция 00011). Не затрагивают
// reading_status выпусков, read_marks и поисковый индекс публикаций.

// SetSeriesStatus записывает статус серии (upsert) либо удаляет его
// (reading.StatusNone) и пишет изменение в sync_journal (EntitySeriesStatus).
// LWW-защита на уровне SQL дополняет предварительную проверку в сервисе.
func (store *Store) SetSeriesStatus(
	ctx context.Context,
	userID uuid.UUID,
	record reading.SeriesStatusRecord,
) (bool, error) {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin set series status: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if record.HLC == "" {
		record.HLC = hlc.FromTime(record.UpdatedAt, record.DeviceID).String()
	}
	serverNow := record.ServerTime.UTC()
	if serverNow.IsZero() {
		serverNow = time.Now().UTC()
	}
	applied := true
	if record.Status == reading.StatusNone {
		result, err := tx.ExecContext(ctx, `
			DELETE FROM series_reading_status WHERE user_id = ? AND series_id = ?
		`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(record.SeriesID))
		if err != nil {
			return false, fmt.Errorf("delete series reading status: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return false, fmt.Errorf("delete series reading status rows: %w", err)
		}
		applied = affected > 0
		if applied {
			if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntitySeriesStatus, record.SeriesID, syncer.OpDelete, map[string]any{
				"seriesId":  record.SeriesID,
				"deleted":   true,
				"deletedAt": record.UpdatedAt,
				"deviceId":  record.DeviceID,
				"hlc":       record.HLC,
			}, serverNow); err != nil {
				return false, err
			}
		}
	} else {
		var idRaw []byte
		err := tx.QueryRowContext(ctx, `
			INSERT INTO series_reading_status (
				user_id, series_id, status, updated_at, device_id, hlc
			) VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (user_id, series_id) DO UPDATE SET
				status = excluded.status,
				updated_at = excluded.updated_at,
				device_id = excluded.device_id,
				hlc = excluded.hlc
			WHERE excluded.hlc > series_reading_status.hlc
			RETURNING series_id
		`,
			sqlite.EncodeUUID(userID),
			sqlite.EncodeUUID(record.SeriesID),
			string(record.Status),
			record.UpdatedAt.UnixNano(),
			record.DeviceID,
			record.HLC,
		).Scan(&idRaw)
		if errors.Is(err, sql.ErrNoRows) {
			applied = false
		} else if err != nil {
			return false, fmt.Errorf("upsert series reading status: %w", err)
		}
		if applied {
			if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntitySeriesStatus,
				record.SeriesID, syncer.OpUpsert, record, serverNow); err != nil {
				return false, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit set series status: %w", err)
	}
	if applied {
		store.changed(userID)
	}
	return applied, nil
}

// GetSeriesStatus возвращает статус серии пользователя; ErrStatusNotFound
// при отсутствии записи (как GetStatus для публикаций).
func (store *Store) GetSeriesStatus(
	ctx context.Context,
	userID, seriesID uuid.UUID,
) (reading.SeriesStatusRecord, error) {
	record, err := scanSeriesStatus(store.db.Reader().QueryRowContext(ctx, `
		SELECT series_id, status, updated_at, device_id, hlc
		FROM series_reading_status
		WHERE user_id = ? AND series_id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(seriesID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.SeriesStatusRecord{}, fmt.Errorf("%w: %s", reading.ErrStatusNotFound, seriesID)
	}
	if err != nil {
		return reading.SeriesStatusRecord{}, fmt.Errorf("get series reading status: %w", err)
	}
	return record, nil
}

// ListSeriesStatusIDs возвращает ID серий пользователя с одним из переданных
// статусов (want/reading/done), свежие первыми. Пустой список статусов
// означает отсутствие фильтра по значению статуса.
func (store *Store) ListSeriesStatusIDs(
	ctx context.Context,
	userID uuid.UUID,
	statuses []string,
) ([]uuid.UUID, error) {
	query := `
		SELECT series_id FROM series_reading_status WHERE user_id = ?
	`
	args := []any{sqlite.EncodeUUID(userID)}
	if len(statuses) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(statuses)), ",")
		query += " AND status IN (" + placeholders + ")"
		for _, status := range statuses {
			args = append(args, status)
		}
	}
	query += " ORDER BY updated_at DESC, series_id ASC"
	rows, err := store.db.Reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query series status IDs: %w", err)
	}
	defer rows.Close()

	ids := make([]uuid.UUID, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan series status ID: %w", err)
		}
		id, err := sqlite.DecodeUUID(raw)
		if err != nil {
			return nil, fmt.Errorf("decode series status ID: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate series status IDs: %w", err)
	}
	return ids, nil
}

func scanSeriesStatus(scanner rowScanner) (reading.SeriesStatusRecord, error) {
	var (
		record       reading.SeriesStatusRecord
		seriesRaw    []byte
		updatedNanos int64
	)
	if err := scanner.Scan(&seriesRaw, &record.Status, &updatedNanos, &record.DeviceID, &record.HLC); err != nil {
		return reading.SeriesStatusRecord{}, err
	}
	id, err := sqlite.DecodeUUID(seriesRaw)
	if err != nil {
		return reading.SeriesStatusRecord{}, fmt.Errorf("decode series status series ID: %w", err)
	}
	record.SeriesID = id
	record.UpdatedAt = time.Unix(0, updatedNanos).UTC()
	return record, nil
}
