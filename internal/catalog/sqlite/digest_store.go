package catalogsqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// Таблица media_file_digests (миграция catalog/00018): дайджесты отдаваемых
// вариантов файла (исходный нормализованный файл и сконвертированный FB2),
// а не сырых записей архива. См. internal/kosync и docs/agents/kosync.md.

// SetMediaFileDigests записывает дайджесты порции файлов одной транзакцией.
// Каждая строка вставляется только если media_files всё ещё имеет те же
// size/mtime (защита от гонки с импортом) — иначе строка пропускается.
// Возвращает число файлов, для которых записан хотя бы один новый дайджест.
func (store *PublicationStore) SetMediaFileDigests(ctx context.Context, batches []catalog.MediaFileDigestBatch) (int, error) {
	if len(batches) == 0 {
		return 0, nil
	}
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin media file digests transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	statement, err := tx.PrepareContext(ctx, `
		INSERT INTO media_file_digests (file_id, kind, digest, size, mtime)
		SELECT ?, ?, ?, ?, ?
		WHERE EXISTS (
			SELECT 1 FROM media_files WHERE id = ? AND size = ? AND mtime = ?
		)
		ON CONFLICT (file_id, kind, digest) DO NOTHING
	`)
	if err != nil {
		return 0, fmt.Errorf("prepare media file digests insert: %w", err)
	}
	defer statement.Close()

	applied := 0
	for _, batch := range batches {
		mtimeUnix := batch.ExpectedMtime.Unix()
		fileIDRaw := encodeUUID(batch.FileID)
		wroteForFile := false
		for _, item := range batch.Items {
			if item.Digest == "" {
				continue
			}
			result, err := statement.ExecContext(ctx,
				fileIDRaw, item.Kind, item.Digest, batch.ExpectedSize, mtimeUnix,
				fileIDRaw, batch.ExpectedSize, mtimeUnix)
			if err != nil {
				return 0, fmt.Errorf("insert media file digest: %w", err)
			}
			affected, err := result.RowsAffected()
			if err != nil {
				return 0, fmt.Errorf("check media file digest affected: %w", err)
			}
			if affected > 0 {
				wroteForFile = true
			}
		}
		if wroteForFile {
			applied++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit media file digests: %w", err)
	}
	return applied, nil
}

// findFileIDByDigestSQL — точечный поиск по обычному индексу digest
// (не partial index — параметр не требует повторения предиката индекса).
// Совпадение по size/mtime исключает дайджесты устаревшей версии файла.
const findFileIDByDigestSQL = `
	SELECT f.id
	FROM media_file_digests d
	JOIN media_files f ON f.id = d.file_id AND f.size = d.size AND f.mtime = d.mtime
	JOIN publications p ON p.id = f.publication_id
	WHERE d.digest = ?
		AND p.deleted = 0 AND f.availability = 'available'
		AND (p.generation_id IS NULL OR f.generation_id = p.generation_id)
	ORDER BY f.id
	LIMIT 1
`

// FindMediaFileByDigest ищет доступный файл актуального поколения неудалённой
// публикации по любому известному дайджесту (partialMD5 исходного отдаваемого
// файла, partialMD5 сконвертированного FB2 или MD5 имени файла). При
// нескольких копиях побеждает меньший file_id. Возвращает (file, libraryID,
// err) как GetMediaFile; ErrMediaFileNotFound — если файл не найден.
func (store *PublicationStore) FindMediaFileByDigest(ctx context.Context, digest string) (catalog.MediaFile, uuid.UUID, error) {
	if digest == "" {
		return catalog.MediaFile{}, uuid.Nil, catalog.ErrMediaFileNotFound
	}
	var idRaw []byte
	err := store.db.Reader().QueryRowContext(ctx, findFileIDByDigestSQL, digest).Scan(&idRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.MediaFile{}, uuid.Nil, catalog.ErrMediaFileNotFound
	}
	if err != nil {
		return catalog.MediaFile{}, uuid.Nil, fmt.Errorf("query media file by digest: %w", err)
	}
	fileID, err := decodeUUID(idRaw)
	if err != nil {
		return catalog.MediaFile{}, uuid.Nil, fmt.Errorf("decode digest media file ID: %w", err)
	}
	return store.GetMediaFile(ctx, fileID)
}

// RecordMediaFileDigests — горячая запись дайджеста, снятого прямо с потока
// отдачи файла. size/mtime берутся из текущей строки media_files (а не от
// потока), чтобы всегда совпадать с JOIN'ом в FindMediaFileByDigest.
// Повторная запись того же дайджеста — no-op по первичному ключу.
func (store *PublicationStore) RecordMediaFileDigests(ctx context.Context, fileID uuid.UUID, items []catalog.MediaFileDigestItem) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin record served digests: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO media_file_digests (file_id, kind, digest, size, mtime)
		SELECT id, ?, ?, size, mtime FROM media_files WHERE id = ?
		ON CONFLICT (file_id, kind, digest) DO NOTHING
	`)
	if err != nil {
		return fmt.Errorf("prepare record served digest: %w", err)
	}
	defer stmt.Close()
	for _, item := range items {
		if item.Digest == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, item.Kind, item.Digest, encodeUUID(fileID)); err != nil {
			return fmt.Errorf("record served digest: %w", err)
		}
	}
	return tx.Commit()
}

// MediaFileDigestValues возвращает все актуальные дайджесты файла (исходный и
// сконвертированный варианты, имя) для моста web → KOSync.
func (store *PublicationStore) MediaFileDigestValues(ctx context.Context, fileID uuid.UUID) ([]string, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT DISTINCT d.digest
		FROM media_file_digests d
		JOIN media_files f ON f.id = d.file_id AND f.size = d.size AND f.mtime = d.mtime
		WHERE f.id = ?
		ORDER BY d.digest
	`, encodeUUID(fileID))
	if err != nil {
		return nil, fmt.Errorf("query media file digests: %w", err)
	}
	defer rows.Close()
	result := make([]string, 0)
	for rows.Next() {
		var digest string
		if err := rows.Scan(&digest); err != nil {
			return nil, fmt.Errorf("scan media file digest: %w", err)
		}
		result = append(result, digest)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate media file digests: %w", err)
	}
	return result, nil
}
