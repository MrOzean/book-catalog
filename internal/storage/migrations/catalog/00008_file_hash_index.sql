-- +goose Up
-- Частичный индекс под фоновую задачу library.hash_files: выборки файлов
-- без контентного хэша по архиву (блочный проход) и по пустому archive_path
-- (folder-файлы). Частичный индекс крошечный: строки покидают его сразу
-- после записи хэша.
CREATE INDEX media_files_missing_hash_idx
    ON media_files (archive_path, publication_id)
    WHERE hash = '';

-- +goose Down
DROP INDEX IF EXISTS media_files_missing_hash_idx;
