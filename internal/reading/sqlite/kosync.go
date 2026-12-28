package readingsqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage/sqlite"
)

// Таблица kosync_progress создаётся миграцией users/00010_kosync.sql.
// Хранится одна позиция на (user_id, document), user_id без FK на users —
// работает и в open mode с синтетическим Nil UUID.

// UpsertKOSyncProgress безусловно перезаписывает позицию документа (LWW по
// порядку прибытия на сервер, K-PUT-5 протокола KOSync). timestamp задаёт
// доменный сервис (серверное время в unix-секундах).
func (store *Store) UpsertKOSyncProgress(ctx context.Context, userID uuid.UUID, entry reading.KOSyncProgress) (reading.KOSyncProgress, error) {
	_, err := store.db.Writer().ExecContext(ctx, `
		INSERT INTO kosync_progress (
			user_id, document, progress, percentage, device, device_id, timestamp
		) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, document) DO UPDATE SET
			progress = excluded.progress,
			percentage = excluded.percentage,
			device = excluded.device,
			device_id = excluded.device_id,
			timestamp = excluded.timestamp
	`,
		sqlite.EncodeUUID(userID), entry.Document, entry.Progress, entry.Percentage,
		entry.Device, entry.DeviceID, entry.Timestamp)
	if err != nil {
		return reading.KOSyncProgress{}, fmt.Errorf("upsert KOSync progress: %w", err)
	}
	return entry, nil
}

// GetKOSyncProgress возвращает сохранённую позицию KOSync документа;
// ErrKOSyncProgressNotFound — если позиции нет.
func (store *Store) GetKOSyncProgress(ctx context.Context, userID uuid.UUID, document string) (reading.KOSyncProgress, error) {
	var entry reading.KOSyncProgress
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT document, progress, percentage, device, device_id, timestamp
		FROM kosync_progress
		WHERE user_id = ? AND document = ?
	`, sqlite.EncodeUUID(userID), document).Scan(
		&entry.Document, &entry.Progress, &entry.Percentage,
		&entry.Device, &entry.DeviceID, &entry.Timestamp,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return reading.KOSyncProgress{}, reading.ErrKOSyncProgressNotFound
	}
	if err != nil {
		return reading.KOSyncProgress{}, fmt.Errorf("get KOSync progress: %w", err)
	}
	return entry, nil
}
