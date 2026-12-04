package catalogsqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"bookcatalog/internal/catalog"
)

// Выборки и запись аннотаций для фоновой задачи library.annotations
// (см. internal/annotation). Структура повторяет file_hash_store.go:
// архивы обрабатываются блочно — один архив открывается один раз, поэтому
// файлы выбираются сгруппированными по архиву, а не постранично по id.
// Признак необработанной записи — publications.annotation_checked = 0;
// форматы ограничены fb2/epub (у txt/md аннотации нет по определению).

// annotationExtractableFormats — форматы с разбираемыми метаданными
// (список литералом в SQL: параметризовать IN-список из двух значений
// незачем, а так условие видно целиком).
const annotationExtractableFormats = "('fb2', 'epub')"

// ListArchivesMissingAnnotation возвращает архивы библиотеки, в которых
// остались доступные файлы публикаций без извлечённой аннотации
// (порядок — по пути архива, детерминированный).
func (store *PublicationStore) ListArchivesMissingAnnotation(
	ctx context.Context,
	libraryID uuid.UUID,
) ([]string, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT DISTINCT f.archive_path
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND p.annotation_checked = 0
			AND f.format IN `+annotationExtractableFormats+`
			AND f.availability = 'available'
			AND f.archive_path != ''
		ORDER BY f.archive_path
	`, encodeUUID(libraryID))
	if err != nil {
		return nil, fmt.Errorf("query archives missing annotation: %w", err)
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
		return nil, fmt.Errorf("iterate archives missing annotation: %w", err)
	}
	return archives, nil
}

// ListMediaFilesMissingAnnotationInArchive возвращает доступные файлы
// одного архива, чьи публикации ещё без аннотации, — порция одного
// блочного прохода по архиву.
func (store *PublicationStore) ListMediaFilesMissingAnnotationInArchive(
	ctx context.Context,
	libraryID uuid.UUID,
	archivePath string,
) ([]catalog.MediaFile, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT f.id, f.publication_id, f.inner_path, f.format, f.size, f.mtime
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND p.annotation_checked = 0
			AND f.archive_path = ?
			AND f.format IN `+annotationExtractableFormats+`
			AND f.availability = 'available'
		ORDER BY f.inner_path
	`, encodeUUID(libraryID), archivePath)
	if err != nil {
		return nil, fmt.Errorf("query archive files missing annotation: %w", err)
	}
	defer rows.Close()
	return scanFilesMissingAnnotation(rows, func(file *catalog.MediaFile, entryPath string) {
		file.InnerPath = entryPath
	})
}

// ListPlainMediaFilesMissingAnnotation возвращает порцию обычных файлов
// (folder-источники) публикаций без аннотации; keyset-курсор по id.
// Folder-импорт разбирает метаданные сам (annotation_checked = 1), поэтому
// выборка обычно пуста — она догоняет каталоги, импортированные до
// появления аннотаций.
func (store *PublicationStore) ListPlainMediaFilesMissingAnnotation(
	ctx context.Context,
	libraryID uuid.UUID,
	afterID uuid.UUID,
	limit int,
) ([]catalog.MediaFile, error) {
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT f.id, f.publication_id, f.relative_path, f.format, f.size, f.mtime
		FROM media_files f
		JOIN publications p ON p.id = f.publication_id
		WHERE p.library_id = ? AND p.deleted = 0
			AND p.annotation_checked = 0
			AND f.format IN `+annotationExtractableFormats+`
			AND f.availability = 'available'
			AND f.archive_path = '' AND f.id > ?
		ORDER BY f.id
		LIMIT ?
	`, encodeUUID(libraryID), encodeUUID(afterID), limit)
	if err != nil {
		return nil, fmt.Errorf("query plain files missing annotation: %w", err)
	}
	defer rows.Close()
	return scanFilesMissingAnnotation(rows, func(file *catalog.MediaFile, entryPath string) {
		file.RelativePath = entryPath
	})
}

// SetPublicationAnnotation записывает извлечённую аннотацию (возможно
// пустую — «в файле аннотации нет») и помечает запись проверенной. Запись
// защищена от гонки с импортом: применяется, только если запись всё ещё
// не проверена и файл не изменился с момента чтения (size/mtime). Возвращает
// признак применения.
func (store *PublicationStore) SetPublicationAnnotation(
	ctx context.Context,
	publicationID uuid.UUID,
	fileID uuid.UUID,
	annotation string,
	expectedSize int64,
	expectedMtime time.Time,
) (bool, error) {
	result, err := store.db.Writer().ExecContext(ctx, `
		UPDATE publications SET annotation = ?, annotation_checked = 1
		WHERE id = ? AND annotation_checked = 0
			AND EXISTS (
				SELECT 1 FROM media_files f
				WHERE f.id = ? AND f.size = ? AND f.mtime = ?
			)
	`, annotation, encodeUUID(publicationID), encodeUUID(fileID), expectedSize, expectedMtime.Unix())
	if err != nil {
		return false, fmt.Errorf("set publication annotation: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("check publication annotation update: %w", err)
	}
	return affected > 0, nil
}

// scanFilesMissingAnnotation читает строки выборок файлов без аннотации:
// заполнены только поля, нужные задаче (ID, публикация, путь, формат,
// size, mtime). Путь кладётся через assignPath — inner_path у архивных
// файлов, relative_path у обычных.
func scanFilesMissingAnnotation(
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
		if err := rows.Scan(&idRaw, &pubIDRaw, &entryPath, &file.Format, &file.Size, &mtime); err != nil {
			return nil, fmt.Errorf("scan media file missing annotation: %w", err)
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
		return nil, fmt.Errorf("iterate media files missing annotation: %w", err)
	}
	return files, nil
}
