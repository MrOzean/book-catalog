-- +goose Up
-- Заменяем колонки 00017 на полноценную таблицу дайджестов ОТДАВАЕМЫХ файлов:
-- KOReader считает partialMD5 от файла, который скачал на устройство — это либо
-- исходный файл в том виде, как его отдаёт OpenFile (нормализованный), либо
-- сконвертированный сервером FB2 для txt/md (?convert=fb2 в OPDS и вебе).
-- kind:
--   'partial'      — partialMD5 исходного отдаваемого файла;
--   'partial_fb2'  — partialMD5 сконвертированного FB2 (только txt/md);
--   'filename'     — MD5 имени исходного файла (режим checksum=filename);
--   'filename_fb2' — MD5 имени сконвертированного .fb2 файла.
-- size/mtime фиксируют версию строки media_files: lookup сверяет их через
-- JOIN, поэтому при изменении или повторном импорте файла устаревшие дайджесты
-- перестают сопоставляться сами, без хрупких хуков удаления.
DROP INDEX IF EXISTS media_files_filename_md5_idx;
DROP INDEX IF EXISTS media_files_partial_md5_idx;
ALTER TABLE media_files DROP COLUMN filename_md5;
ALTER TABLE media_files DROP COLUMN partial_md5;

CREATE TABLE media_file_digests (
    file_id BLOB(16) NOT NULL CHECK (length(file_id) = 16),
    kind TEXT NOT NULL CHECK (kind IN ('partial', 'filename', 'partial_fb2', 'filename_fb2')),
    digest TEXT NOT NULL CHECK (length(digest) = 32),
    size INTEGER NOT NULL,
    mtime INTEGER NOT NULL,
    PRIMARY KEY (file_id, kind, digest)
) WITHOUT ROWID;

CREATE INDEX media_file_digests_digest_idx
    ON media_file_digests (digest);

-- +goose Down
DROP TABLE IF EXISTS media_file_digests;
ALTER TABLE media_files ADD COLUMN filename_md5 TEXT NOT NULL DEFAULT '';
ALTER TABLE media_files ADD COLUMN partial_md5 TEXT NOT NULL DEFAULT '';
CREATE INDEX media_files_partial_md5_idx ON media_files (partial_md5) WHERE partial_md5 != '';
CREATE INDEX media_files_filename_md5_idx ON media_files (filename_md5) WHERE filename_md5 != '';
