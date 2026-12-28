package readingsqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/syncer"
)

// SetStatusesBulk применяет пакет статусов выпусков одной транзакцией:
// LWW-проверка по HLC внутри транзакции, пересчёт read_marks и записи
// sync_journal — только для реально изменённых строк. Возвращает ID
// публикаций, чьи статусы были изменены.
func (store *Store) SetStatusesBulk(
	ctx context.Context,
	userID uuid.UUID,
	records []reading.StatusRecord,
) ([]uuid.UUID, error) {
	appliedIDs := make([]uuid.UUID, 0, len(records))
	if len(records) == 0 {
		return appliedIDs, nil
	}
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin bulk set status: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	fallbackNow := time.Now().UTC()
	for _, record := range records {
		if record.HLC == "" {
			record.HLC = hlc.FromTime(record.UpdatedAt, record.DeviceID).String()
		}
		serverNow := record.ServerTime.UTC()
		if serverNow.IsZero() {
			serverNow = fallbackNow
		}

		// Читаем текущую строку внутри транзакции для LWW-проверки.
		var (
			existingStatus      reading.Status
			existingContentHash string
			existingUpdated     int64
			existingDevice      string
			existingHLC         string
		)
		err := tx.QueryRowContext(ctx, `
			SELECT status, content_hash, updated_at, device_id, hlc
			FROM reading_status WHERE user_id = ? AND publication_id = ?
		`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(record.PublicationID)).Scan(
			&existingStatus, &existingContentHash, &existingUpdated, &existingDevice, &existingHLC,
		)
		exists := err == nil
		if err != nil && err != sql.ErrNoRows {
			return nil, fmt.Errorf("load existing status in bulk: %w", err)
		}
		if exists {
			existingTS, parseErr := hlc.Parse(existingHLC)
			if parseErr != nil || existingHLC == "" {
				existingTS = hlc.FromTime(time.Unix(0, existingUpdated).UTC(), existingDevice)
			}
			incomingTS, inErr := hlc.Parse(record.HLC)
			if inErr != nil {
				incomingTS = hlc.FromTime(record.UpdatedAt, record.DeviceID)
			}
			// existing >= incoming — устаревшая запись пропускается.
			if !incomingTS.After(existingTS) {
				continue
			}
		}

		if record.Status == reading.StatusNone {
			if !exists {
				continue
			}
			if _, err := tx.ExecContext(ctx, `
				DELETE FROM reading_status WHERE user_id = ? AND publication_id = ?
			`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(record.PublicationID)); err != nil {
				return nil, fmt.Errorf("bulk delete reading status: %w", err)
			}
			if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityStatus, record.PublicationID, syncer.OpDelete, map[string]any{
				"publicationId": record.PublicationID,
				"deletedAt":     record.UpdatedAt,
				"deviceId":      record.DeviceID,
				"hlc":           record.HLC,
			}, serverNow); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO reading_status (
					user_id, publication_id, status, content_hash, updated_at, device_id, hlc
				) VALUES (?, ?, ?, ?, ?, ?, ?)
				ON CONFLICT (user_id, publication_id) DO UPDATE SET
					status = excluded.status,
					content_hash = CASE
						WHEN excluded.content_hash != '' THEN excluded.content_hash
						ELSE reading_status.content_hash
					END,
					updated_at = excluded.updated_at,
					device_id = excluded.device_id,
					hlc = excluded.hlc
			`,
				sqlite.EncodeUUID(userID),
				sqlite.EncodeUUID(record.PublicationID),
				string(record.Status),
				record.ContentHash,
				record.UpdatedAt.UnixNano(),
				record.DeviceID,
				record.HLC,
			); err != nil {
				return nil, fmt.Errorf("bulk upsert reading status: %w", err)
			}
			if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityStatus,
				record.PublicationID, syncer.OpUpsert, record, serverNow); err != nil {
				return nil, err
			}
		}

		if _, err := recomputeReadMark(ctx, tx, userID, record.PublicationID, record.UpdatedAt); err != nil {
			return nil, err
		}
		appliedIDs = append(appliedIDs, record.PublicationID)
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit bulk set status: %w", err)
	}
	if len(appliedIDs) > 0 {
		store.changed(userID)
	}
	return appliedIDs, nil
}
