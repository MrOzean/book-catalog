// Package readingsqlite — SQLite-реализация reading.Store поверх users.sqlite.
// Таблицы создаются миграцией internal/storage/migrations/users/00004_reading.sql.
// Время хранится INTEGER unix-nanos (порядок для LWW и keyset-пагинации),
// идентификаторы — BLOB UUID, как в остальных базах проекта.
package readingsqlite

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/syncer"
)

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "reading.sqlite") }

// readSetChunkSize — размер чанка IN-списка при выборке read_marks по
// публикациям (лимит переменных SQLite).
const readSetChunkSize = 500

// Store — SQLite-реализация reading.Store: чтение через reader-пул,
// записи — короткими транзакциями через writer-пул.
type Store struct {
	db     *sqlite.DB
	notify func(userID uuid.UUID)
}

// NewStore создаёт хранилище поверх открытой users-базы.
func NewStore(db *sqlite.DB) *Store {
	return &Store{db: db}
}

// SetChangeNotifier регистрирует уведомление об изменениях после коммита
// (будит SSE-подписчиков syncer; pull остаётся механизмом доставки).
func (store *Store) SetChangeNotifier(notify func(userID uuid.UUID)) {
	store.notify = notify
}

func (store *Store) changed(userID uuid.UUID) {
	if store.notify != nil {
		store.notify(userID)
	}
}

// SaveProgress выполняет LWW-upsert позиции одной транзакцией вместе с
// коалесценцией события истории, автостатусом (reading/done от прогресса)
// и пересчётом read_marks.
func (store *Store) SaveProgress(
	ctx context.Context,
	userID uuid.UUID,
	progress reading.Progress,
	sessionGap time.Duration,
	now time.Time,
) (reading.SaveProgressResult, error) {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return reading.SaveProgressResult{}, fmt.Errorf("begin save progress: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if progress.HLC == "" {
		progress.HLC = hlc.FromTime(progress.UpdatedAt, progress.DeviceID).String()
	}

	// LWW-upsert по HLC: строка фиксированной ширины сравнивается
	// лексикографически и уже включает deviceId как tie-break. max(fraction)
	// не используется — возврат назад легален. Строки, не прошедшие WHERE,
	// не возвращаются RETURNING — это признак отклонённой записи.
	var version int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO reading_progress (
			user_id, file_id, publication_id, format, locator,
			fraction, version, content_hash, updated_at, device_id, hlc
		) VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?)
		ON CONFLICT (user_id, file_id) DO UPDATE SET
			publication_id = excluded.publication_id,
			format = excluded.format,
			locator = excluded.locator,
			fraction = excluded.fraction,
			version = reading_progress.version + 1,
			content_hash = CASE
				WHEN excluded.content_hash != '' THEN excluded.content_hash
				ELSE reading_progress.content_hash
			END,
			updated_at = excluded.updated_at,
			device_id = excluded.device_id,
			hlc = excluded.hlc
		WHERE excluded.hlc > reading_progress.hlc
		RETURNING version
	`,
		sqlite.EncodeUUID(userID),
		sqlite.EncodeUUID(progress.FileID),
		sqlite.EncodeUUID(progress.PublicationID),
		progress.Format,
		string(progress.Locator),
		progress.Fraction,
		progress.ContentHash,
		progress.UpdatedAt.UnixNano(),
		progress.DeviceID,
		progress.HLC,
	).Scan(&version)

	applied := true
	if errors.Is(err, sql.ErrNoRows) {
		applied = false
	} else if err != nil {
		return reading.SaveProgressResult{}, fmt.Errorf("upsert reading progress: %w", err)
	}

	stored, err := getProgressTx(ctx, tx, userID, progress.FileID)
	if err != nil {
		return reading.SaveProgressResult{}, err
	}

	if applied {
		if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityProgress,
			stored.FileID, syncer.OpUpsert, stored, now); err != nil {
			return reading.SaveProgressResult{}, err
		}
		// Событие истории пишется только по принятой записи: отклонённая
		// stale-позиция не должна создавать фантомные сессии.
		if err := coalesceEvent(ctx, tx, userID, stored, sessionGap); err != nil {
			return reading.SaveProgressResult{}, err
		}
		// Автостатус — тоже только по принятой записи (stale-позиция с
		// другого устройства не должна перекрашивать полки).
		statusChanged, err := autoStatusFromProgress(ctx, tx, userID, stored)
		if err != nil {
			return reading.SaveProgressResult{}, err
		}
		if statusChanged {
			// Изменение статуса от прогресса — такое же изменение для
			// других устройств, как и ручная смена статуса.
			autoStatus, err := getStatusTx(ctx, tx, userID, stored.PublicationID)
			if err != nil {
				return reading.SaveProgressResult{}, err
			}
			if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityStatus,
				autoStatus.PublicationID, syncer.OpUpsert, autoStatus, now); err != nil {
				return reading.SaveProgressResult{}, err
			}
		}
	}

	markChanged, err := recomputeReadMark(ctx, tx, userID, stored.PublicationID, now)
	if err != nil {
		return reading.SaveProgressResult{}, err
	}

	if err := tx.Commit(); err != nil {
		return reading.SaveProgressResult{}, fmt.Errorf("commit save progress: %w", err)
	}
	if applied {
		store.changed(userID)
	}
	return reading.SaveProgressResult{
		Progress:    stored,
		Applied:     applied,
		MarkChanged: markChanged,
	}, nil
}

// coalesceEvent присоединяет запись прогресса к последней сессии того же
// (пользователя, файла, устройства), если разрыв не превышает gap; иначе
// открывает новую сессию с UUIDv7-идентификатором.
func coalesceEvent(
	ctx context.Context,
	tx *sql.Tx,
	userID uuid.UUID,
	progress reading.Progress,
	gap time.Duration,
) error {
	var (
		eventIDRaw    []byte
		eventUpdated  int64
		eventStart    float64
		eventFoundErr error
	)
	eventFoundErr = tx.QueryRowContext(ctx, `
		SELECT id, updated_at, start_fraction
		FROM reading_events
		WHERE user_id = ? AND file_id = ? AND device_id = ?
		ORDER BY id DESC
		LIMIT 1
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(progress.FileID), progress.DeviceID).Scan(
		&eventIDRaw, &eventUpdated, &eventStart,
	)

	switch {
	case errors.Is(eventFoundErr, sql.ErrNoRows):
		// Сессий ещё нет — открываем первую.
	case eventFoundErr != nil:
		return fmt.Errorf("find last reading event: %w", eventFoundErr)
	default:
		eventTime := time.Unix(0, eventUpdated).UTC()
		// Метка не должна откатывать событие назад (clock skew/старая
		// офлайн-запись): такое изменение открывает отдельную сессию.
		if !progress.UpdatedAt.Before(eventTime) && progress.UpdatedAt.Sub(eventTime) <= gap {
			if _, err := tx.ExecContext(ctx, `
				UPDATE reading_events
				SET updated_at = ?, end_fraction = ?
				WHERE id = ?
			`, progress.UpdatedAt.UnixNano(), progress.Fraction, eventIDRaw); err != nil {
				return fmt.Errorf("coalesce reading event: %w", err)
			}
			return nil
		}
	}

	eventID, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generate reading event UUIDv7: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO reading_events (
			id, user_id, file_id, publication_id,
			started_at, updated_at, start_fraction, end_fraction, device_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		sqlite.EncodeUUID(eventID),
		sqlite.EncodeUUID(userID),
		sqlite.EncodeUUID(progress.FileID),
		sqlite.EncodeUUID(progress.PublicationID),
		progress.UpdatedAt.UnixNano(),
		progress.UpdatedAt.UnixNano(),
		progress.Fraction,
		progress.Fraction,
		progress.DeviceID,
	); err != nil {
		return fmt.Errorf("insert reading event: %w", err)
	}
	return nil
}

// autoStatusFromProgress проставляет автостатус по принятой позиции:
// none/want → reading, fraction ≥ ReadDoneFraction → done (тот же порог,
// что у проекции read_marks и фильтра hideRead). Явный done не понижается
// возвратом назад по книге (WHERE отсекает), а неизменный статус не
// переписывается — updated_at/device_id статуса не должны дёргаться на
// каждой перелистанной странице.
func autoStatusFromProgress(ctx context.Context, tx *sql.Tx, userID uuid.UUID, progress reading.Progress) (bool, error) {
	target := reading.StatusReading
	if progress.Fraction >= reading.ReadDoneFraction {
		target = reading.StatusDone
	}
	result, err := tx.ExecContext(ctx, `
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
		WHERE reading_status.status != 'done'
			AND reading_status.status != excluded.status
			AND excluded.hlc > reading_status.hlc
	`,
		sqlite.EncodeUUID(userID),
		sqlite.EncodeUUID(progress.PublicationID),
		string(target),
		progress.ContentHash,
		progress.UpdatedAt.UnixNano(),
		progress.DeviceID,
		progress.HLC,
	)
	if err != nil {
		return false, fmt.Errorf("auto reading status: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("auto reading status rows: %w", err)
	}
	return affected > 0, nil
}

// recomputeReadMark пересчитывает проекцию read_marks одной публикации:
// «прочитано» = есть статус 'done' ИЛИ fraction >= порога по любому файлу.
// Возвращает признак изменения проекции (появление/исчезновение отметки).
func recomputeReadMark(
	ctx context.Context,
	tx *sql.Tx,
	userID, publicationID uuid.UUID,
	now time.Time,
) (bool, error) {
	var isRead bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM reading_status
			WHERE user_id = ? AND publication_id = ? AND status = 'done'
		) OR EXISTS(
			SELECT 1 FROM reading_progress
			WHERE user_id = ? AND publication_id = ? AND fraction >= ?
		)
	`,
		sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID),
		sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID),
		reading.ReadDoneFraction,
	).Scan(&isRead); err != nil {
		return false, fmt.Errorf("check read state: %w", err)
	}

	var exists bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM read_marks WHERE user_id = ? AND publication_id = ?
		)
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID)).Scan(&exists); err != nil {
		return false, fmt.Errorf("check read mark: %w", err)
	}

	switch {
	case isRead && !exists:
		// content_hash отметки — хэш «главного» файла: берём из самой
		// свежей позиции с непустым хэшом (второй слой идентичности для
		// reconciler'а).
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO read_marks (user_id, publication_id, content_hash, marked_at, device_id)
			VALUES (?, ?, COALESCE((
				SELECT content_hash FROM reading_progress
				WHERE user_id = ? AND publication_id = ? AND content_hash != ''
				ORDER BY updated_at DESC LIMIT 1
			), ''), ?, COALESCE((
				SELECT device_id FROM reading_progress
				WHERE user_id = ? AND publication_id = ?
				ORDER BY updated_at DESC LIMIT 1
			), ''))
			ON CONFLICT (user_id, publication_id) DO NOTHING
		`,
			sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID),
			sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID),
			now.UnixNano(),
			sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID),
		); err != nil {
			return false, fmt.Errorf("insert read mark: %w", err)
		}
		return true, nil
	case !isRead && exists:
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM read_marks WHERE user_id = ? AND publication_id = ?
		`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID)); err != nil {
			return false, fmt.Errorf("delete read mark: %w", err)
		}
		return true, nil
	default:
		return false, nil
	}
}

// GetProgress возвращает позицию файла пользователя.
func (store *Store) GetProgress(ctx context.Context, userID, fileID uuid.UUID) (reading.Progress, error) {
	progress, err := scanProgress(store.db.Reader().QueryRowContext(ctx, `
		SELECT file_id, publication_id, format, locator, fraction, version, content_hash, updated_at, device_id, hlc
		FROM reading_progress
		WHERE user_id = ? AND file_id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(fileID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.Progress{}, fmt.Errorf("%w: %s", reading.ErrProgressNotFound, fileID)
	}
	if err != nil {
		return reading.Progress{}, fmt.Errorf("get reading progress: %w", err)
	}
	return progress, nil
}

// ListProgressByPublication возвращает все позиции публикации пользователя,
// свежие первыми.
func (store *Store) ListProgressByPublication(
	ctx context.Context,
	userID, publicationID uuid.UUID,
) ([]reading.Progress, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT file_id, publication_id, format, locator, fraction, version, content_hash, updated_at, device_id, hlc
		FROM reading_progress
		WHERE user_id = ? AND publication_id = ?
		ORDER BY updated_at DESC, file_id DESC
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID))
	if err != nil {
		return nil, fmt.Errorf("query publication progress: %w", err)
	}
	defer rows.Close()
	return scanProgressRows(rows)
}

// DeleteProgress удаляет позицию файла с пересчётом read_marks.
func (store *Store) DeleteProgress(ctx context.Context, userID, fileID uuid.UUID) (reading.MarkChange, error) {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return reading.MarkChange{}, fmt.Errorf("begin delete progress: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var (
		publicationIDRaw []byte
		lastDeviceID     string
	)
	err = tx.QueryRowContext(ctx, `
		SELECT publication_id, device_id FROM reading_progress WHERE user_id = ? AND file_id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(fileID)).Scan(&publicationIDRaw, &lastDeviceID)
	if errors.Is(err, sql.ErrNoRows) {
		return reading.MarkChange{}, fmt.Errorf("%w: %s", reading.ErrProgressNotFound, fileID)
	}
	if err != nil {
		return reading.MarkChange{}, fmt.Errorf("find progress publication: %w", err)
	}
	publicationID, err := sqlite.DecodeUUID(publicationIDRaw)
	if err != nil {
		return reading.MarkChange{}, fmt.Errorf("decode progress publication ID: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		DELETE FROM reading_progress WHERE user_id = ? AND file_id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(fileID)); err != nil {
		return reading.MarkChange{}, fmt.Errorf("delete reading progress: %w", err)
	}

	now := time.Now().UTC()
	if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityProgress, fileID, syncer.OpDelete, map[string]any{
		"fileId":        fileID,
		"publicationId": publicationID,
		"deletedAt":     now,
		"deviceId":      lastDeviceID,
		"hlc":           hlc.FromTime(now, lastDeviceID).String(),
	}, now); err != nil {
		return reading.MarkChange{}, err
	}

	markChanged, err := recomputeReadMark(ctx, tx, userID, publicationID, now)
	if err != nil {
		return reading.MarkChange{}, err
	}
	if err := tx.Commit(); err != nil {
		return reading.MarkChange{}, fmt.Errorf("commit delete progress: %w", err)
	}
	store.changed(userID)
	return reading.MarkChange{MarkChanged: markChanged, PublicationID: publicationID}, nil
}

// DeleteProgressAt применяет LWW-удаление прогресса из sync push. Удаление
// с HLC старше сохранённой позиции отклоняется и возвращает актуальную
// позицию; иначе пишется tombstone с серверным created_at.
func (store *Store) DeleteProgressAt(
	ctx context.Context,
	userID uuid.UUID,
	input reading.DeleteProgressInput,
	deleteHLC hlc.Timestamp,
	now time.Time,
) (reading.DeleteProgressResult, error) {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return reading.DeleteProgressResult{}, fmt.Errorf("begin delete progress: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := getProgressTx(ctx, tx, userID, input.FileID)
	if errors.Is(err, sql.ErrNoRows) {
		return reading.DeleteProgressResult{Applied: true, Existed: false}, nil
	}
	if err != nil {
		if !errors.Is(err, reading.ErrProgressNotFound) && !errors.Is(err, sql.ErrNoRows) {
			return reading.DeleteProgressResult{}, err
		}
		return reading.DeleteProgressResult{Applied: true, Existed: false}, nil
	}
	if existing.HLC != "" && existing.HLC > deleteHLC.String() {
		return reading.DeleteProgressResult{
			Progress: existing,
			Applied:  false,
			Existed:  true,
		}, nil
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM reading_progress WHERE user_id = ? AND file_id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(input.FileID)); err != nil {
		return reading.DeleteProgressResult{}, fmt.Errorf("delete reading progress: %w", err)
	}
	deletedAt := time.Unix(0, deleteHLC.Physical).UTC()
	if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityProgress, input.FileID, syncer.OpDelete, map[string]any{
		"fileId":        input.FileID,
		"publicationId": existing.PublicationID,
		"deletedAt":     deletedAt,
		"deviceId":      input.DeviceID,
		"hlc":           deleteHLC.String(),
	}, now); err != nil {
		return reading.DeleteProgressResult{}, err
	}
	markChanged, err := recomputeReadMark(ctx, tx, userID, existing.PublicationID, now)
	if err != nil {
		return reading.DeleteProgressResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return reading.DeleteProgressResult{}, fmt.Errorf("commit delete progress: %w", err)
	}
	store.changed(userID)
	return reading.DeleteProgressResult{
		Progress:    existing,
		Applied:     true,
		Existed:     true,
		MarkChanged: markChanged,
	}, nil
}

// ListContinue возвращает последнюю позицию каждой публикации пользователя
// (оконная функция по publication_id), свежие первыми. Поддерживает
// page-режим (OFFSET + total) и keyset-cursor по (updated_at, publication_id).
func (store *Store) ListContinue(
	ctx context.Context,
	userID uuid.UUID,
	page reading.PageRequest,
) (reading.ProgressPage, error) {
	where := ""
	args := []any{sqlite.EncodeUUID(userID)}
	if page.Cursor != "" {
		cursorTime, cursorID, err := decodeKeysetCursor(page.Cursor)
		if err != nil {
			return reading.ProgressPage{}, reading.ValidationError("cursor is not valid")
		}
		where = `AND (updated_at < ? OR (updated_at = ? AND publication_id < ?))`
		args = append(args, cursorTime.UnixNano(), cursorTime.UnixNano(), sqlite.EncodeUUID(cursorID))
	}

	offset := 0
	if page.Cursor == "" {
		offset = (page.Page - 1) * page.PageSize
	}
	rows, err := store.db.Reader().QueryContext(ctx, `
		WITH latest AS (
			SELECT file_id, publication_id, format, locator, fraction, version,
			       content_hash, updated_at, device_id, hlc,
			       ROW_NUMBER() OVER (
					PARTITION BY publication_id
					ORDER BY updated_at DESC, file_id DESC
			       ) AS rn
			FROM reading_progress
			WHERE user_id = ?
		)
		SELECT file_id, publication_id, format, locator, fraction, version,
		       content_hash, updated_at, device_id, hlc
		FROM latest
		WHERE rn = 1 `+where+`
		ORDER BY updated_at DESC, publication_id DESC
		LIMIT ? OFFSET ?
	`, append(args, page.PageSize+1, offset)...)
	if err != nil {
		return reading.ProgressPage{}, fmt.Errorf("query continue reading: %w", err)
	}
	defer rows.Close()

	items, err := scanProgressRows(rows)
	if err != nil {
		return reading.ProgressPage{}, err
	}
	result := reading.ProgressPage{Items: items, PageSize: page.PageSize}
	fillPage(&result.Items, &result.HasMore, page.PageSize)
	if len(result.Items) > 0 {
		last := result.Items[len(result.Items)-1]
		result.NextCursor = encodeKeysetCursor(last.UpdatedAt, last.PublicationID)
	}
	if page.Cursor == "" {
		result.Page = page.Page
		if result.Total, err = store.countContinue(ctx, userID); err != nil {
			return reading.ProgressPage{}, err
		}
		result.HasMore = page.Page*page.PageSize < result.Total
	}
	return result, nil
}

// countContinue считает число публикаций с прогрессом (total page-режима).
func (store *Store) countContinue(ctx context.Context, userID uuid.UUID) (int, error) {
	var total int
	if err := store.db.Reader().QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT publication_id) FROM reading_progress WHERE user_id = ?
	`, sqlite.EncodeUUID(userID)).Scan(&total); err != nil {
		return 0, fmt.Errorf("count continue reading: %w", err)
	}
	return total, nil
}

// SetStatus записывает статус (upsert), StatusNone удаляет запись;
// read_marks пересчитывается в той же транзакции.
func (store *Store) SetStatus(
	ctx context.Context,
	userID uuid.UUID,
	record reading.StatusRecord,
) (reading.MarkChange, error) {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return reading.MarkChange{}, fmt.Errorf("begin set status: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if record.HLC == "" {
		record.HLC = hlc.FromTime(record.UpdatedAt, record.DeviceID).String()
	}
	serverNow := record.ServerTime.UTC()
	if serverNow.IsZero() {
		serverNow = time.Now().UTC()
	}
	if record.Status == reading.StatusNone {
		result, err := tx.ExecContext(ctx, `
			DELETE FROM reading_status WHERE user_id = ? AND publication_id = ?
		`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(record.PublicationID))
		if err != nil {
			return reading.MarkChange{}, fmt.Errorf("delete reading status: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return reading.MarkChange{}, fmt.Errorf("delete reading status rows: %w", err)
		}
		if affected > 0 {
			if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityStatus, record.PublicationID, syncer.OpDelete, map[string]any{
				"publicationId": record.PublicationID,
				"deletedAt":     record.UpdatedAt,
				"deviceId":      record.DeviceID,
				"hlc":           record.HLC,
			}, serverNow); err != nil {
				return reading.MarkChange{}, err
			}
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
			return reading.MarkChange{}, fmt.Errorf("upsert reading status: %w", err)
		}
		if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityStatus,
			record.PublicationID, syncer.OpUpsert, record, serverNow); err != nil {
			return reading.MarkChange{}, err
		}
	}

	markChanged, err := recomputeReadMark(ctx, tx, userID, record.PublicationID, record.UpdatedAt)
	if err != nil {
		return reading.MarkChange{}, err
	}
	if err := tx.Commit(); err != nil {
		return reading.MarkChange{}, fmt.Errorf("commit set status: %w", err)
	}
	store.changed(userID)
	return reading.MarkChange{MarkChanged: markChanged, PublicationID: record.PublicationID}, nil
}

// GetStatus возвращает статус публикации пользователя.
func (store *Store) GetStatus(
	ctx context.Context,
	userID, publicationID uuid.UUID,
) (reading.StatusRecord, error) {
	record, err := scanStatus(store.db.Reader().QueryRowContext(ctx, `
		SELECT publication_id, status, content_hash, updated_at, device_id, hlc
		FROM reading_status
		WHERE user_id = ? AND publication_id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.StatusRecord{}, fmt.Errorf("%w: %s", reading.ErrStatusNotFound, publicationID)
	}
	if err != nil {
		return reading.StatusRecord{}, fmt.Errorf("get reading status: %w", err)
	}
	return record, nil
}

// ListStatuses возвращает полку публикаций по статусу, свежие первыми.
func (store *Store) ListStatuses(
	ctx context.Context,
	userID uuid.UUID,
	status reading.Status,
	page reading.PageRequest,
) (reading.StatusPage, error) {
	conditions := []string{"user_id = ?", "status = ?"}
	args := []any{sqlite.EncodeUUID(userID), string(status)}
	if page.FilterIDs != nil {
		// Чанки по readSetChunkSize объединяем OR, чтобы не упереться в лимит
		// переменных SQLite на больших полках.
		if len(page.FilterIDs) == 0 {
			conditions = append(conditions, "1 = 0")
		} else {
			orParts := make([]string, 0, (len(page.FilterIDs)+readSetChunkSize-1)/readSetChunkSize)
			for start := 0; start < len(page.FilterIDs); start += readSetChunkSize {
				chunk := page.FilterIDs[start:min(start+readSetChunkSize, len(page.FilterIDs))]
				placeholders := strings.Repeat("?,", len(chunk))
				orParts = append(orParts, "publication_id IN ("+placeholders[:len(placeholders)-1]+")")
				for _, id := range chunk {
					args = append(args, sqlite.EncodeUUID(id))
				}
			}
			conditions = append(conditions, "("+strings.Join(orParts, " OR ")+")")
		}
	}
	if page.Cursor != "" {
		cursorTime, cursorID, err := decodeKeysetCursor(page.Cursor)
		if err != nil {
			return reading.StatusPage{}, reading.ValidationError("cursor is not valid")
		}
		conditions = append(conditions, "(updated_at < ? OR (updated_at = ? AND publication_id < ?))")
		args = append(args, cursorTime.UnixNano(), cursorTime.UnixNano(), sqlite.EncodeUUID(cursorID))
	}
	where := "WHERE " + strings.Join(conditions, " AND ")

	offset := 0
	if page.Cursor == "" {
		offset = (page.Page - 1) * page.PageSize
	}
	queryArgs := make([]any, 0, len(args)+2)
	queryArgs = append(queryArgs, args...)
	queryArgs = append(queryArgs, page.PageSize+1, offset)
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT publication_id, status, content_hash, updated_at, device_id, hlc
		FROM reading_status
		`+where+`
		ORDER BY updated_at DESC, publication_id DESC
		LIMIT ? OFFSET ?
	`, queryArgs...)
	if err != nil {
		return reading.StatusPage{}, fmt.Errorf("query reading statuses: %w", err)
	}
	defer rows.Close()

	items := make([]reading.StatusRecord, 0, page.PageSize)
	for rows.Next() {
		record, err := scanStatus(rows)
		if err != nil {
			return reading.StatusPage{}, err
		}
		items = append(items, record)
	}
	if err := rows.Err(); err != nil {
		return reading.StatusPage{}, fmt.Errorf("iterate reading statuses: %w", err)
	}

	result := reading.StatusPage{Items: items, PageSize: page.PageSize}
	fillPage(&result.Items, &result.HasMore, page.PageSize)
	if len(result.Items) > 0 {
		last := result.Items[len(result.Items)-1]
		result.NextCursor = encodeKeysetCursor(last.UpdatedAt, last.PublicationID)
	}
	if page.Cursor == "" {
		result.Page = page.Page
		if err := store.db.Reader().QueryRowContext(ctx, `
			SELECT COUNT(*) FROM reading_status `+where,
			args...).Scan(&result.Total); err != nil {
			return reading.StatusPage{}, fmt.Errorf("count reading statuses: %w", err)
		}
		// LIMIT n+1 нужен только cursor-режиму; в page-режиме лишний элемент
		// отсекается здесь, а hasMore считается от total.
		result.HasMore = page.Page*page.PageSize < result.Total
		if len(result.Items) > page.PageSize {
			result.Items = result.Items[:page.PageSize]
		}
	}
	return result, nil
}

// ListEvents возвращает историю сессий чтения, свежие первыми. Курсор —
// UUIDv7 последнего события страницы (время-упорядочен).
func (store *Store) ListEvents(
	ctx context.Context,
	userID uuid.UUID,
	page reading.PageRequest,
) (reading.EventPage, error) {
	where := ""
	args := []any{sqlite.EncodeUUID(userID)}
	if page.Cursor != "" {
		cursorID, err := uuid.Parse(page.Cursor)
		if err != nil {
			return reading.EventPage{}, reading.ValidationError("cursor is not valid")
		}
		where = `AND id < ?`
		args = append(args, sqlite.EncodeUUID(cursorID))
	}

	offset := 0
	if page.Cursor == "" {
		offset = (page.Page - 1) * page.PageSize
	}
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, file_id, publication_id, started_at, updated_at,
		       start_fraction, end_fraction, device_id
		FROM reading_events
		WHERE user_id = ? `+where+`
		ORDER BY id DESC
		LIMIT ? OFFSET ?
	`, append(args, page.PageSize+1, offset)...)
	if err != nil {
		return reading.EventPage{}, fmt.Errorf("query reading events: %w", err)
	}
	defer rows.Close()

	items := make([]reading.Event, 0, page.PageSize)
	for rows.Next() {
		var (
			event                     reading.Event
			idRaw, fileRaw, pubRaw    []byte
			startedAt, updatedAtNanos int64
		)
		if err := rows.Scan(
			&idRaw, &fileRaw, &pubRaw,
			&startedAt, &updatedAtNanos,
			&event.StartFraction, &event.EndFraction, &event.DeviceID,
		); err != nil {
			return reading.EventPage{}, fmt.Errorf("scan reading event: %w", err)
		}
		var decodeErr error
		if event.ID, decodeErr = sqlite.DecodeUUID(idRaw); decodeErr != nil {
			return reading.EventPage{}, fmt.Errorf("decode reading event ID: %w", decodeErr)
		}
		if event.FileID, decodeErr = sqlite.DecodeUUID(fileRaw); decodeErr != nil {
			return reading.EventPage{}, fmt.Errorf("decode reading event file ID: %w", decodeErr)
		}
		if event.PublicationID, decodeErr = sqlite.DecodeUUID(pubRaw); decodeErr != nil {
			return reading.EventPage{}, fmt.Errorf("decode reading event publication ID: %w", decodeErr)
		}
		event.StartedAt = time.Unix(0, startedAt).UTC()
		event.UpdatedAt = time.Unix(0, updatedAtNanos).UTC()
		items = append(items, event)
	}
	if err := rows.Err(); err != nil {
		return reading.EventPage{}, fmt.Errorf("iterate reading events: %w", err)
	}

	result := reading.EventPage{Items: items, PageSize: page.PageSize}
	fillPage(&result.Items, &result.HasMore, page.PageSize)
	if len(result.Items) > 0 {
		result.NextCursor = result.Items[len(result.Items)-1].ID.String()
	}
	if page.Cursor == "" {
		result.Page = page.Page
		if err := store.db.Reader().QueryRowContext(ctx, `
			SELECT COUNT(*) FROM reading_events WHERE user_id = ?
		`, sqlite.EncodeUUID(userID)).Scan(&result.Total); err != nil {
			return reading.EventPage{}, fmt.Errorf("count reading events: %w", err)
		}
		result.HasMore = page.Page*page.PageSize < result.Total
		if len(result.Items) > page.PageSize {
			result.Items = result.Items[:page.PageSize]
		}
	}
	return result, nil
}

// ReadSet возвращает множество прочитанных публикаций пользователя.
func (store *Store) ReadSet(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]struct{}, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT publication_id FROM read_marks WHERE user_id = ?
	`, sqlite.EncodeUUID(userID))
	if err != nil {
		return nil, fmt.Errorf("query read set: %w", err)
	}
	defer rows.Close()

	result := make(map[uuid.UUID]struct{})
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan read set: %w", err)
		}
		id, err := sqlite.DecodeUUID(raw)
		if err != nil {
			return nil, fmt.Errorf("decode read set publication ID: %w", err)
		}
		result[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate read set: %w", err)
	}
	return result, nil
}

// ReadUsersByPublications возвращает пользователей, прочитавших каждую из
// публикаций (декорация поисковых документов при индексации страницы).
func (store *Store) ReadUsersByPublications(
	ctx context.Context,
	publicationIDs []uuid.UUID,
) (map[uuid.UUID][]uuid.UUID, error) {
	result := make(map[uuid.UUID][]uuid.UUID)
	for start := 0; start < len(publicationIDs); start += readSetChunkSize {
		chunk := publicationIDs[start:min(start+readSetChunkSize, len(publicationIDs))]
		placeholders := strings.Repeat("?,", len(chunk))
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			args = append(args, sqlite.EncodeUUID(id))
		}
		rows, err := store.db.Reader().QueryContext(ctx, `
			SELECT publication_id, user_id FROM read_marks
			WHERE publication_id IN (`+placeholders[:len(placeholders)-1]+`)
		`, args...)
		if err != nil {
			return nil, fmt.Errorf("query read users: %w", err)
		}
		for rows.Next() {
			var pubRaw, userRaw []byte
			if err := rows.Scan(&pubRaw, &userRaw); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan read users: %w", err)
			}
			publicationID, err := sqlite.DecodeUUID(pubRaw)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("decode read users publication ID: %w", err)
			}
			userID, err := sqlite.DecodeUUID(userRaw)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("decode read users user ID: %w", err)
			}
			result[publicationID] = append(result[publicationID], userID)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("iterate read users: %w", err)
		}
		rows.Close()
	}
	return result, nil
}

// LastProgressByPublications возвращает последнюю (по updated_at) позицию
// пользователя в каждой из публикаций — обогащение полок прогрессом.
// IN-списки чанкуются, как в ReadUsersByPublications.
func (store *Store) LastProgressByPublications(
	ctx context.Context,
	userID uuid.UUID,
	publicationIDs []uuid.UUID,
) (map[uuid.UUID]reading.Progress, error) {
	result := make(map[uuid.UUID]reading.Progress, len(publicationIDs))
	for start := 0; start < len(publicationIDs); start += readSetChunkSize {
		chunk := publicationIDs[start:min(start+readSetChunkSize, len(publicationIDs))]
		placeholders := strings.Repeat("?,", len(chunk))
		args := make([]any, 0, len(chunk)+1)
		args = append(args, sqlite.EncodeUUID(userID))
		for _, id := range chunk {
			args = append(args, sqlite.EncodeUUID(id))
		}
		// Tie по updated_at между файлами публикации разруливается
		// детерминированно тем же порядком, что и LWW (больший device_id).
		rows, err := store.db.Reader().QueryContext(ctx, `
			SELECT p.file_id, p.publication_id, p.format, p.locator, p.fraction, p.version,
				p.content_hash, p.updated_at, p.device_id, p.hlc
			FROM reading_progress p
			JOIN (
				SELECT publication_id, MAX(hlc) AS max_hlc
				FROM reading_progress
				WHERE user_id = ? AND publication_id IN (`+placeholders[:len(placeholders)-1]+`)
				GROUP BY publication_id
			) latest ON latest.publication_id = p.publication_id AND latest.max_hlc = p.hlc
			WHERE p.user_id = ?
			ORDER BY p.hlc
		`, append(args, sqlite.EncodeUUID(userID))...)
		if err != nil {
			return nil, fmt.Errorf("query last progress by publications: %w", err)
		}
		for rows.Next() {
			progress, err := scanProgress(rows)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan last progress: %w", err)
			}
			// ORDER BY device_id + перезапись: при полном tie остаётся
			// строка с большим device_id (детерминированно).
			result[progress.PublicationID] = progress
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("iterate last progress: %w", err)
		}
		rows.Close()
	}
	return result, nil
}

// getProgressTx читает позицию внутри транзакции (эффективная запись после
// LWW-upsert).
func getProgressTx(ctx context.Context, tx *sql.Tx, userID, fileID uuid.UUID) (reading.Progress, error) {
	progress, err := scanProgress(tx.QueryRowContext(ctx, `
		SELECT file_id, publication_id, format, locator, fraction, version, content_hash, updated_at, device_id, hlc
		FROM reading_progress
		WHERE user_id = ? AND file_id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(fileID)))
	if err != nil {
		return reading.Progress{}, fmt.Errorf("load stored progress: %w", err)
	}
	return progress, nil
}

// getStatusTx читает статус публикации внутри транзакции (например, после
// автостатуса от прогресса, чтобы записать его в sync-журнал).
func getStatusTx(ctx context.Context, tx *sql.Tx, userID, publicationID uuid.UUID) (reading.StatusRecord, error) {
	record, err := scanStatus(tx.QueryRowContext(ctx, `
		SELECT publication_id, status, content_hash, updated_at, device_id, hlc
		FROM reading_status
		WHERE user_id = ? AND publication_id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(publicationID)))
	if err != nil {
		return reading.StatusRecord{}, fmt.Errorf("load stored status: %w", err)
	}
	return record, nil
}

// progressScanner — общий интерфейс *sql.Row и *sql.Rows для scanProgress.
type progressScanner interface {
	Scan(dest ...any) error
}

// scanProgress читает строку reading_progress.
func scanProgress(scanner progressScanner) (reading.Progress, error) {
	var (
		progress        reading.Progress
		fileRaw, pubRaw []byte
		locator         string
		updatedAtNanos  int64
	)
	if err := scanner.Scan(
		&fileRaw, &pubRaw, &progress.Format, &locator,
		&progress.Fraction, &progress.Version, &progress.ContentHash,
		&updatedAtNanos, &progress.DeviceID, &progress.HLC,
	); err != nil {
		return reading.Progress{}, err
	}
	var err error
	if progress.FileID, err = sqlite.DecodeUUID(fileRaw); err != nil {
		return reading.Progress{}, fmt.Errorf("decode progress file ID: %w", err)
	}
	if progress.PublicationID, err = sqlite.DecodeUUID(pubRaw); err != nil {
		return reading.Progress{}, fmt.Errorf("decode progress publication ID: %w", err)
	}
	progress.Locator = []byte(locator)
	progress.UpdatedAt = time.Unix(0, updatedAtNanos).UTC()
	return progress, nil
}

// scanProgressRows читает набор строк reading_progress.
func scanProgressRows(rows *sql.Rows) ([]reading.Progress, error) {
	items := make([]reading.Progress, 0)
	for rows.Next() {
		progress, err := scanProgress(rows)
		if err != nil {
			return nil, fmt.Errorf("scan reading progress: %w", err)
		}
		items = append(items, progress)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reading progress: %w", err)
	}
	return items, nil
}

// scanStatus читает строку reading_status.
func scanStatus(scanner progressScanner) (reading.StatusRecord, error) {
	var (
		record         reading.StatusRecord
		pubRaw         []byte
		updatedAtNanos int64
	)
	if err := scanner.Scan(
		&pubRaw, &record.Status, &record.ContentHash, &updatedAtNanos, &record.DeviceID, &record.HLC,
	); err != nil {
		return reading.StatusRecord{}, err
	}
	var err error
	if record.PublicationID, err = sqlite.DecodeUUID(pubRaw); err != nil {
		return reading.StatusRecord{}, fmt.Errorf("decode status publication ID: %w", err)
	}
	record.UpdatedAt = time.Unix(0, updatedAtNanos).UTC()
	return record, nil
}

// fillPage отсекает «лишний» (pageSize+1)-й элемент выборки: его наличие —
// признак следующей страницы в cursor-режиме.
func fillPage[T any](items *[]T, hasMore *bool, pageSize int) {
	if len(*items) > pageSize {
		*items = (*items)[:pageSize]
		*hasMore = true
	}
}

// encodeKeysetCursor кодирует keyset-позицию (updated_at, publication_id)
// в opaque-строку base64url.
func encodeKeysetCursor(updatedAt time.Time, publicationID uuid.UUID) string {
	raw := fmt.Sprintf("%d|%s", updatedAt.UnixNano(), publicationID)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodeKeysetCursor разбирает курсор encodeKeysetCursor.
func decodeKeysetCursor(cursor string) (time.Time, uuid.UUID, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("decode cursor: %w", err)
	}
	nanosRaw, idRaw, ok := strings.Cut(string(raw), "|")
	if !ok {
		return time.Time{}, uuid.Nil, fmt.Errorf("cursor has no key separator")
	}
	var nanos int64
	if _, err := fmt.Sscanf(nanosRaw, "%d", &nanos); err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("decode cursor timestamp: %w", err)
	}
	id, err := uuid.Parse(idRaw)
	if err != nil {
		return time.Time{}, uuid.Nil, fmt.Errorf("decode cursor publication ID: %w", err)
	}
	return time.Unix(0, nanos).UTC(), id, nil
}
