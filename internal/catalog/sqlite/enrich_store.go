package catalogsqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// Выборки и батч-запись для фоновой задачи library.enrich (см.
// internal/enrich): контентные хэши файлов и аннотации публикаций
// досчитываются одним проходом по библиотеке. Архивы обрабатываются
// блочно — один архив открывается один раз, поэтому файлы выбираются
// сгруппированными по архиву, а не постранично по id. Признак
// необработанной записи: пустой media_files.hash (хэш) и
// publications.annotation_checked = 0 для разбираемых форматов
// (аннотация; у txt/md её нет по определению).

// annotationExtractableFormats — форматы с разбираемыми метаданными
// (список литералом в SQL: параметризовать IN-список из двух значений
// незачем, а так условие видно целиком).
const annotationExtractableFormats = "('fb2', 'epub')"

// servedDigestsMissingCondition — для файла ещё нет свежего дайджеста
// отдаваемого файла ('partial') с текущими size/mtime в media_file_digests.
const servedDigestsMissingCondition = `
	NOT EXISTS (
		SELECT 1 FROM media_file_digests d
		WHERE d.file_id = f.id AND d.kind = 'partial' AND d.size = f.size AND d.mtime = f.mtime
	)`

// enrichNeededCondition — условие «файлу нужно обогащение»: нет хэша,
// нет свежего дайджеста KOSync или публикация не проверена на аннотацию
// (для разбираемых форматов).
const enrichNeededCondition = `
	(f.hash = '' OR ` + servedDigestsMissingCondition + ` OR (p.annotation_checked = 0 AND f.format IN ` + annotationExtractableFormats + `))`

// ListArchivesMissingEnrich возвращает архивы библиотеки, в которых
// остались доступные файлы, требующие обогащения (порядок — по пути
// архива, детерминированный).
func (store *PublicationStore) ListArchivesMissingEnrich(
	ctx context.Context,
	libraryID uuid.UUID,
) ([]string, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT DISTINCT f.archive_path
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND f.availability = 'available'
			AND f.archive_path != ''
			AND `+enrichNeededCondition+`
		ORDER BY f.archive_path
	`, encodeUUID(libraryID))
	if err != nil {
		return nil, fmt.Errorf("query archives missing enrich: %w", err)
	}
	defer rows.Close()

	archives := make([]string, 0)
	for rows.Next() {
		var archivePath string
		if err := rows.Scan(&archivePath); err != nil {
			return nil, fmt.Errorf("scan archive path: %w", err)
		}
		archives = append(archives, archivePath)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate archives missing enrich: %w", err)
	}
	return archives, nil
}

// ListEnrichFilesInArchive возвращает доступные файлы одного архива,
// требующие обогащения, — порция одного блочного прохода по архиву.
func (store *PublicationStore) ListEnrichFilesInArchive(
	ctx context.Context,
	libraryID uuid.UUID,
	archivePath string,
) ([]catalog.EnrichFile, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT f.id, f.publication_id, f.inner_path, f.format, f.size, f.mtime, f.hash,
			(f.hash = '') AS need_hash,
			(`+servedDigestsMissingCondition+`) AS need_digests,
			(p.annotation_checked = 0 AND f.format IN `+annotationExtractableFormats+`) AS need_annotation
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND f.archive_path = ?
			AND f.availability = 'available'
			AND `+enrichNeededCondition+`
		ORDER BY f.inner_path
	`, encodeUUID(libraryID), archivePath)
	if err != nil {
		return nil, fmt.Errorf("query archive files missing enrich: %w", err)
	}
	defer rows.Close()
	return scanEnrichFiles(rows, func(file *catalog.EnrichFile, entryPath string) {
		file.InnerPath = entryPath
	})
}

// ListPlainEnrichFiles возвращает порцию обычных файлов (folder-источники),
// требующих обогащения; keyset-курсор по id.
func (store *PublicationStore) ListPlainEnrichFiles(
	ctx context.Context,
	libraryID uuid.UUID,
	afterID uuid.UUID,
	limit int,
) ([]catalog.EnrichFile, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT f.id, f.publication_id, f.relative_path, f.format, f.size, f.mtime, f.hash,
			(f.hash = '') AS need_hash,
			(`+servedDigestsMissingCondition+`) AS need_digests,
			(p.annotation_checked = 0 AND f.format IN `+annotationExtractableFormats+`) AS need_annotation
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND f.availability = 'available'
			AND f.archive_path = '' AND f.id > ?
			AND `+enrichNeededCondition+`
		ORDER BY f.id
		LIMIT ?
	`, encodeUUID(libraryID), encodeUUID(afterID), limit)
	if err != nil {
		return nil, fmt.Errorf("query plain files missing enrich: %w", err)
	}
	defer rows.Close()
	return scanEnrichFiles(rows, func(file *catalog.EnrichFile, entryPath string) {
		file.RelativePath = entryPath
	})
}

// CountEnrichFiles возвращает общее число файлов, требующих обогащения, —
// знаменатель прогресса задачи.
func (store *PublicationStore) CountEnrichFiles(
	ctx context.Context,
	libraryID uuid.UUID,
) (int64, error) {
	var total int64
	err := store.db.Reader().QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND f.availability = 'available'
			AND `+enrichNeededCondition+`
	`, encodeUUID(libraryID)).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("count files missing enrich: %w", err)
	}
	return total, nil
}

// SetMediaFileHashes записывает порцию хэшей одной транзакцией (батч
// снимает поштучный fsync на файл). Каждая запись защищена от гонки
// с импортом: применяется, только если строка всё ещё без хэша и
// size/mtime не изменились с момента чтения. Возвращает число
// применённых записей.
func (store *PublicationStore) SetMediaFileHashes(
	ctx context.Context,
	updates []catalog.MediaFileHashUpdate,
) (int, error) {
	if len(updates) == 0 {
		return 0, nil
	}
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin media file hashes transaction: %w", err)
	}
	rollback := func(err error) (int, error) {
		_ = tx.Rollback()
		return 0, err
	}

	statement, err := tx.PrepareContext(ctx, `
		UPDATE media_files SET hash = ?
		WHERE id = ? AND hash = '' AND size = ? AND mtime = ?
	`)
	if err != nil {
		return rollback(fmt.Errorf("prepare media file hash update: %w", err))
	}
	defer statement.Close()

	applied := 0
	for _, update := range updates {
		result, err := statement.ExecContext(ctx,
			update.Hash, encodeUUID(update.FileID), update.ExpectedSize, update.ExpectedMtime.Unix())
		if err != nil {
			return rollback(fmt.Errorf("set media file hash: %w", err))
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return rollback(fmt.Errorf("check media file hash update: %w", err))
		}
		if affected > 0 {
			applied++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit media file hashes: %w", err)
	}
	return applied, nil
}

// SetPublicationAnnotations записывает порцию аннотаций одной
// транзакцией. Запись защищена от гонки с импортом: применяется, только
// если запись всё ещё не проверена и файл не изменился с момента чтения
// (size/mtime). Возвращает число применённых записей.
func (store *PublicationStore) SetPublicationAnnotations(
	ctx context.Context,
	updates []catalog.PublicationAnnotationUpdate,
) (int, error) {
	if len(updates) == 0 {
		return 0, nil
	}
	tx, err := store.db.Writer().BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin publication annotations transaction: %w", err)
	}
	rollback := func(err error) (int, error) {
		_ = tx.Rollback()
		return 0, err
	}

	statement, err := tx.PrepareContext(ctx, `
		UPDATE publications SET annotation = ?, annotation_checked = 1
		WHERE id = ? AND annotation_checked = 0
			AND EXISTS (
				SELECT 1 FROM media_files f
				WHERE f.id = ? AND f.size = ? AND f.mtime = ?
			)
	`)
	if err != nil {
		return rollback(fmt.Errorf("prepare publication annotation update: %w", err))
	}
	defer statement.Close()

	applied := 0
	for _, update := range updates {
		result, err := statement.ExecContext(ctx,
			update.Annotation, encodeUUID(update.PublicationID),
			encodeUUID(update.FileID), update.ExpectedSize, update.ExpectedMtime.Unix())
		if err != nil {
			return rollback(fmt.Errorf("set publication annotation: %w", err))
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return rollback(fmt.Errorf("check publication annotation update: %w", err))
		}
		if affected > 0 {
			applied++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit publication annotations: %w", err)
	}
	return applied, nil
}

// scanEnrichFiles читает строки выборок файлов для обогащения. Путь
// кладётся через assignPath — inner_path у архивных файлов, relative_path
// у обычных.
func scanEnrichFiles(
	rows interface {
		Next() bool
		Scan(dest ...any) error
		Err() error
	},
	assignPath func(file *catalog.EnrichFile, entryPath string),
) ([]catalog.EnrichFile, error) {
	files := make([]catalog.EnrichFile, 0)
	for rows.Next() {
		var (
			file           catalog.EnrichFile
			idRaw          []byte
			pubIDRaw       []byte
			entryPath      string
			mtime          int64
			needHash       int
			needDigests    int
			needAnnotation int
		)
		if err := rows.Scan(
			&idRaw, &pubIDRaw, &entryPath, &file.Format, &file.Size, &mtime,
			&file.Hash, &needHash, &needDigests, &needAnnotation,
		); err != nil {
			return nil, fmt.Errorf("scan media file missing enrich: %w", err)
		}
		var err error
		if file.ID, err = decodeUUID(idRaw); err != nil {
			return nil, fmt.Errorf("decode media file ID: %w", err)
		}
		if file.PublicationID, err = decodeUUID(pubIDRaw); err != nil {
			return nil, fmt.Errorf("decode media file publication ID: %w", err)
		}
		assignPath(&file, entryPath)
		file.Mtime = time.Unix(mtime, 0).UTC()
		file.NeedHash = needHash != 0
		file.NeedDigests = needDigests != 0
		file.NeedAnnotation = needAnnotation != 0
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate media files missing enrich: %w", err)
	}
	return files, nil
}
