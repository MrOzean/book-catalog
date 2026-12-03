package catalogsqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// Выборки и запись контентных хэшей media-файлов для фоновой задачи
// library.hash_files (см. internal/filehash). Хэши строятся блочно —
// архив открывается один раз на проход, поэтому файлы выбираются
// сгруппированными по архиву, а не постранично по id.

// ListArchivesMissingHash возвращает архивы библиотеки, в которых остались
// доступные файлы без хэша (порядок — по пути архива, детерминированный).
func (store *PublicationStore) ListArchivesMissingHash(
	ctx context.Context,
	libraryID uuid.UUID,
) ([]string, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT DISTINCT f.archive_path
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND f.hash = '' AND f.availability = 'available'
			AND f.archive_path != ''
		ORDER BY f.archive_path
	`, encodeUUID(libraryID))
	if err != nil {
		return nil, fmt.Errorf("query archives missing hash: %w", err)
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
		return nil, fmt.Errorf("iterate archives missing hash: %w", err)
	}
	return archives, nil
}

// ListMediaFilesMissingHashInArchive возвращает доступные файлы одного
// архива без хэша — порция одного блочного прохода по архиву.
func (store *PublicationStore) ListMediaFilesMissingHashInArchive(
	ctx context.Context,
	libraryID uuid.UUID,
	archivePath string,
) ([]catalog.MediaFile, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT f.id, f.publication_id, f.inner_path, f.size, f.mtime
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND f.archive_path = ?
			AND f.hash = '' AND f.availability = 'available'
		ORDER BY f.inner_path
	`, encodeUUID(libraryID), archivePath)
	if err != nil {
		return nil, fmt.Errorf("query archive files missing hash: %w", err)
	}
	defer rows.Close()
	return scanFilesMissingHash(rows, func(file *catalog.MediaFile, entryPath string) {
		file.InnerPath = entryPath
	})
}

// ListPlainMediaFilesMissingHash возвращает порцию обычных файлов
// (folder-источники) без хэша; keyset-курсор по id.
func (store *PublicationStore) ListPlainMediaFilesMissingHash(
	ctx context.Context,
	libraryID uuid.UUID,
	afterID uuid.UUID,
	limit int,
) ([]catalog.MediaFile, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT f.id, f.publication_id, f.relative_path, f.size, f.mtime
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND f.hash = '' AND f.availability = 'available'
			AND f.archive_path = '' AND f.id > ?
		ORDER BY f.id
		LIMIT ?
	`, encodeUUID(libraryID), encodeUUID(afterID), limit)
	if err != nil {
		return nil, fmt.Errorf("query plain files missing hash: %w", err)
	}
	defer rows.Close()
	return scanFilesMissingHash(rows, func(file *catalog.MediaFile, entryPath string) {
		file.RelativePath = entryPath
	})
}

// SetMediaFileHash записывает хэш файла. Запись защищена от гонки с
// импортом: обновление применяется, только если строка всё ещё без хэша
// и size/mtime не изменились с момента чтения (иначе импорт успел
// подменить файл, и хэш пересчитает следующий прогон). Возвращает признак
// применения.
func (store *PublicationStore) SetMediaFileHash(
	ctx context.Context,
	fileID uuid.UUID,
	hash string,
	expectedSize int64,
	expectedMtime time.Time,
) (bool, error) {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE media_files SET hash = ?
		WHERE id = ? AND hash = '' AND size = ? AND mtime = ?
	`, hash, encodeUUID(fileID), expectedSize, expectedMtime.Unix())
	if err != nil {
		return false, fmt.Errorf("set media file hash: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("check media file hash update: %w", err)
	}
	return affected > 0, nil
}

// scanFilesMissingHash читает строки выборок файлов без хэша: заполнены
// только поля, нужные задаче хэширования (ID, путь, size, mtime). Путь
// кладётся через assignPath — inner_path у архивных файлов, relative_path
// у обычных.
func scanFilesMissingHash(
	rows interface {
		Next() bool
		Scan(dest ...any) error
		Err() error
	},
	assignPath func(file *catalog.MediaFile, entryPath string),
) ([]catalog.MediaFile, error) {
	files := make([]catalog.MediaFile, 0)
	for rows.Next() {
		var (
			file      catalog.MediaFile
			idRaw     []byte
			pubIDRaw  []byte
			entryPath string
			mtime     int64
		)
		if err := rows.Scan(&idRaw, &pubIDRaw, &entryPath, &file.Size, &mtime); err != nil {
			return nil, fmt.Errorf("scan media file missing hash: %w", err)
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
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate media files missing hash: %w", err)
	}
	return files, nil
}
