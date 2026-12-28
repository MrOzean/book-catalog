-- +goose Up
-- Дайджесты файлов для сопоставления документов KOReader (KOSync, M5):
-- partial_md5 — partialMD5 содержимого файла по алгоритму KOReader
-- (12 окон по 1024 байта), filename_md5 — MD5 basename файла (режим
-- checksum_method=filename). Пустая строка — дайджест ещё не вычислен;
-- заполняются фоновой задачей library.enrich в общем потоке чтения.
ALTER TABLE media_files
    ADD COLUMN partial_md5 TEXT NOT NULL DEFAULT '';

ALTER TABLE media_files
    ADD COLUMN filename_md5 TEXT NOT NULL DEFAULT '';

CREATE INDEX media_files_partial_md5_idx
    ON media_files (partial_md5) WHERE partial_md5 != '';

CREATE INDEX media_files_filename_md5_idx
    ON media_files (filename_md5) WHERE filename_md5 != '';

-- +goose Down
DROP INDEX IF EXISTS media_files_filename_md5_idx;
DROP INDEX IF EXISTS media_files_partial_md5_idx;
ALTER TABLE media_files DROP COLUMN filename_md5;
ALTER TABLE media_files DROP COLUMN partial_md5;
