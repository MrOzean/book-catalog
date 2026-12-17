package readingsqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/hlc"
	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage/sqlite"
	"bookcatalog/internal/syncer"
)

// Аннотации чтения (закладки/выделения/заметки) поверх таблицы
// reading_annotations (миграция 00005). Удаление физическое, а tombstone
// записывается в sync_journal (миграция 00006) в той же транзакции.

// GetAnnotation возвращает аннотацию пользователя.
func (store *Store) GetAnnotation(ctx context.Context, userID, annotationID uuid.UUID) (reading.Annotation, error) {
	annotation, err := scanAnnotation(store.db.Reader().QueryRowContext(ctx, `
		SELECT id, file_id, publication_id, kind, locator, color, excerpt, body,
		       version, content_hash, created_at, updated_at, device_id, hlc
		FROM reading_annotations
		WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(annotationID)))
	if errors.Is(err, sql.ErrNoRows) {
		return reading.Annotation{}, fmt.Errorf("%w: %s", reading.ErrAnnotationNotFound, annotationID)
	}
	if err != nil {
		return reading.Annotation{}, fmt.Errorf("get reading annotation: %w", err)
	}
	return annotation, nil
}

// CreateAnnotation вставляет аннотацию с серверным UUIDv7 (время-упорядочен:
// keyset-курсор списка) либо с переданным клиентом ID (sync push) и пишет
// событие в sync-журнал одной транзакцией.
func (store *Store) CreateAnnotation(
	ctx context.Context,
	userID uuid.UUID,
	annotation reading.Annotation,
) (reading.Annotation, error) {
	if annotation.ID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return reading.Annotation{}, fmt.Errorf("generate annotation UUIDv7: %w", err)
		}
		annotation.ID = id
	}
	annotation.Version = 1
	if annotation.HLC == "" {
		annotation.HLC = hlc.FromTime(annotation.UpdatedAt, annotation.DeviceID).String()
	}
	journalAt := annotation.JournalAt.UTC()
	if journalAt.IsZero() {
		journalAt = annotation.UpdatedAt.UTC()
	}
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return reading.Annotation{}, fmt.Errorf("begin create annotation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO reading_annotations (
			id, user_id, file_id, publication_id, kind, locator,
			color, excerpt, body, version, content_hash,
			created_at, updated_at, device_id, hlc
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?)
	`,
		sqlite.EncodeUUID(annotation.ID),
		sqlite.EncodeUUID(userID),
		sqlite.EncodeUUID(annotation.FileID),
		sqlite.EncodeUUID(annotation.PublicationID),
		string(annotation.Kind),
		string(annotation.Locator),
		annotation.Color,
		annotation.Excerpt,
		annotation.Body,
		annotation.ContentHash,
		annotation.CreatedAt.UnixNano(),
		annotation.UpdatedAt.UnixNano(),
		annotation.DeviceID,
		annotation.HLC,
	); err != nil {
		return reading.Annotation{}, fmt.Errorf("insert reading annotation: %w", err)
	}
	if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityAnnotation,
		annotation.ID, syncer.OpUpsert, annotation, journalAt); err != nil {
		return reading.Annotation{}, err
	}
	if err := tx.Commit(); err != nil {
		return reading.Annotation{}, fmt.Errorf("commit create annotation: %w", err)
	}
	store.changed(userID)
	return annotation, nil
}

// UpdateAnnotation применяет patch (color/body) в транзакции: вид аннотации
// читается для валидации согласованности (у заметки не бывает пустого текста,
// у закладки — цвета), затем версия инкрементируется.
func (store *Store) UpdateAnnotation(
	ctx context.Context,
	userID, annotationID uuid.UUID,
	patch reading.AnnotationPatch,
	now time.Time,
) (reading.Annotation, error) {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return reading.Annotation{}, fmt.Errorf("begin update annotation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var kind reading.AnnotationKind
	err = tx.QueryRowContext(ctx, `
		SELECT kind FROM reading_annotations WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(annotationID)).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return reading.Annotation{}, fmt.Errorf("%w: %s", reading.ErrAnnotationNotFound, annotationID)
	}
	if err != nil {
		return reading.Annotation{}, fmt.Errorf("find annotation kind: %w", err)
	}

	// Согласованность полей с видом проверяется на объединённом результате:
	// patch может опустошить текст заметки или «покрасить» закладку.
	if patch.Body != nil && *patch.Body == "" && kind == reading.AnnotationNote {
		return reading.Annotation{}, reading.ValidationError("note body must not be empty")
	}
	if patch.Color != nil && *patch.Color != "" && kind == reading.AnnotationBookmark {
		return reading.Annotation{}, reading.ValidationError("bookmark must not have color")
	}
	// Добавление текста к выделению превращает его в заметку (цвет и CFI
	// сохраняются); у закладки текста по-прежнему не бывает.
	upgraded := kind == reading.AnnotationHighlight && patch.Body != nil && *patch.Body != ""
	if patch.Body != nil && *patch.Body != "" && kind != reading.AnnotationNote && !upgraded {
		return reading.Annotation{}, reading.ValidationError("only a note can have body")
	}

	if patch.UpdatedAt != nil {
		now = patch.UpdatedAt.UTC()
	}
	hlcValue := patch.HLC
	if hlcValue == "" {
		hlcValue = hlc.FromTime(now, patch.DeviceID).String()
	}
	journalAt := patch.JournalAt.UTC()
	if journalAt.IsZero() {
		journalAt = now
	}
	set := "version = version + 1, updated_at = ?, device_id = ?, hlc = ?"
	args := []any{now.UnixNano(), patch.DeviceID, hlcValue}
	if patch.Color != nil {
		set += ", color = ?"
		args = append(args, *patch.Color)
	}
	if patch.Body != nil {
		set += ", body = ?"
		args = append(args, *patch.Body)
	}
	if upgraded {
		set += ", kind = ?"
		args = append(args, string(reading.AnnotationNote))
	}
	args = append(args, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(annotationID))
	where := "user_id = ? AND id = ?"
	if patch.BaseVersion > 0 {
		where += " AND version = ?"
		args = append(args, patch.BaseVersion)
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE reading_annotations SET `+set+`
		WHERE `+where, args...)
	if err != nil {
		return reading.Annotation{}, fmt.Errorf("update reading annotation: %w", err)
	}
	if patch.BaseVersion > 0 {
		affected, err := result.RowsAffected()
		if err != nil {
			return reading.Annotation{}, fmt.Errorf("update reading annotation rows: %w", err)
		}
		if affected == 0 {
			return reading.Annotation{}, reading.ErrAnnotationVersionConflict
		}
	}

	annotation, err := scanAnnotation(tx.QueryRowContext(ctx, `
		SELECT id, file_id, publication_id, kind, locator, color, excerpt, body,
		       version, content_hash, created_at, updated_at, device_id, hlc
		FROM reading_annotations
		WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(annotationID)))
	if err != nil {
		return reading.Annotation{}, fmt.Errorf("load updated annotation: %w", err)
	}
	if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityAnnotation,
		annotation.ID, syncer.OpUpsert, annotation, journalAt); err != nil {
		return reading.Annotation{}, err
	}
	if err := tx.Commit(); err != nil {
		return reading.Annotation{}, fmt.Errorf("commit update annotation: %w", err)
	}
	store.changed(userID)
	return annotation, nil
}

// DeleteAnnotation удаляет аннотацию пользователя (изоляция: чужая аннотация
// неотличима от несуществующей) и пишет tombstone в sync-журнал.
func (store *Store) DeleteAnnotation(ctx context.Context, userID, annotationID uuid.UUID, now time.Time) error {
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete annotation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `
		DELETE FROM reading_annotations WHERE user_id = ? AND id = ?
	`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(annotationID))
	if err != nil {
		return fmt.Errorf("delete reading annotation: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete reading annotation rows: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("%w: %s", reading.ErrAnnotationNotFound, annotationID)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	if _, err := syncer.AppendJournalTx(ctx, tx, userID, syncer.EntityAnnotation, annotationID, syncer.OpDelete, map[string]any{
		"id":        annotationID,
		"deletedAt": now,
		"hlc":       hlc.FromTime(now, "").String(),
	}, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete annotation: %w", err)
	}
	store.changed(userID)
	return nil
}

// ListAnnotations возвращает аннотации файла в порядке создания (порядок
// стабилен: created_at + id). Поддерживает page-режим (OFFSET + total) и
// keyset-cursor по (created_at, id) — направление ASC, в отличие от лент
// «свежие первыми».
func (store *Store) ListAnnotations(
	ctx context.Context,
	userID, fileID uuid.UUID,
	page reading.PageRequest,
) (reading.AnnotationPage, error) {
	where := ""
	args := []any{sqlite.EncodeUUID(userID), sqlite.EncodeUUID(fileID)}
	if page.Cursor != "" {
		cursorTime, cursorID, err := decodeKeysetCursor(page.Cursor)
		if err != nil {
			return reading.AnnotationPage{}, reading.ValidationError("cursor is not valid")
		}
		where = `AND (created_at > ? OR (created_at = ? AND id > ?))`
		args = append(args, cursorTime.UnixNano(), cursorTime.UnixNano(), sqlite.EncodeUUID(cursorID))
	}

	offset := 0
	if page.Cursor == "" {
		offset = (page.Page - 1) * page.PageSize
	}
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT id, file_id, publication_id, kind, locator, color, excerpt, body,
		       version, content_hash, created_at, updated_at, device_id, hlc
		FROM reading_annotations
		WHERE user_id = ? AND file_id = ? `+where+`
		ORDER BY created_at, id
		LIMIT ? OFFSET ?
	`, append(args, page.PageSize+1, offset)...)
	if err != nil {
		return reading.AnnotationPage{}, fmt.Errorf("query reading annotations: %w", err)
	}
	defer rows.Close()

	items := make([]reading.Annotation, 0)
	for rows.Next() {
		annotation, err := scanAnnotation(rows)
		if err != nil {
			return reading.AnnotationPage{}, fmt.Errorf("scan reading annotation: %w", err)
		}
		items = append(items, annotation)
	}
	if err := rows.Err(); err != nil {
		return reading.AnnotationPage{}, fmt.Errorf("iterate reading annotations: %w", err)
	}

	result := reading.AnnotationPage{Items: items, PageSize: page.PageSize}
	fillPage(&result.Items, &result.HasMore, page.PageSize)
	if len(result.Items) > 0 {
		last := result.Items[len(result.Items)-1]
		result.NextCursor = encodeKeysetCursor(last.CreatedAt, last.ID)
	}
	if page.Cursor == "" {
		result.Page = page.Page
		if err := store.db.Reader().QueryRowContext(ctx, `
			SELECT COUNT(*) FROM reading_annotations WHERE user_id = ? AND file_id = ?
		`, sqlite.EncodeUUID(userID), sqlite.EncodeUUID(fileID)).Scan(&result.Total); err != nil {
			return reading.AnnotationPage{}, fmt.Errorf("count reading annotations: %w", err)
		}
		result.HasMore = page.Page*page.PageSize < result.Total
	}
	return result, nil
}

// scanAnnotation читает строку reading_annotations.
func scanAnnotation(scanner progressScanner) (reading.Annotation, error) {
	var (
		annotation             reading.Annotation
		idRaw, fileRaw, pubRaw []byte
		locator                string
		createdNanos, updNanos int64
	)
	if err := scanner.Scan(
		&idRaw, &fileRaw, &pubRaw, &annotation.Kind, &locator,
		&annotation.Color, &annotation.Excerpt, &annotation.Body,
		&annotation.Version, &annotation.ContentHash,
		&createdNanos, &updNanos, &annotation.DeviceID, &annotation.HLC,
	); err != nil {
		return reading.Annotation{}, err
	}
	var err error
	if annotation.ID, err = sqlite.DecodeUUID(idRaw); err != nil {
		return reading.Annotation{}, fmt.Errorf("decode annotation ID: %w", err)
	}
	if annotation.FileID, err = sqlite.DecodeUUID(fileRaw); err != nil {
		return reading.Annotation{}, fmt.Errorf("decode annotation file ID: %w", err)
	}
	if annotation.PublicationID, err = sqlite.DecodeUUID(pubRaw); err != nil {
		return reading.Annotation{}, fmt.Errorf("decode annotation publication ID: %w", err)
	}
	annotation.Locator = []byte(locator)
	annotation.CreatedAt = time.Unix(0, createdNanos).UTC()
	annotation.UpdatedAt = time.Unix(0, updNanos).UTC()
	return annotation, nil
}
