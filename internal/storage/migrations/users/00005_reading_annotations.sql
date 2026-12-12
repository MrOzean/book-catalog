-- +goose Up
-- Аннотации чтения (M2): закладки, выделения и заметки. Якорь — стабильные
-- file_id/publication_id каталога (FK между базами невозможен), content_hash —
-- второй слой идентичности для reconciler'а, как в 00004_reading.sql.
--
-- locator — JSON ReaderLocator: для выделения это CFI-диапазон, для закладки —
-- CFI позиции; локаторы форматно-специфичны (CFI одного формата не переносится
-- на другой), поэтому аннотации привязаны к файлу, а не к публикации.
-- excerpt — снимок выделенного текста: список аннотаций читается без открытия
-- книги и переживает мелкие правки файла.
--
-- id — UUIDv7: время-упорядочен и служит keyset-курсором списков и стабильным
-- идентификатором для sync M3 (merge по UUID; tombstones удалений добавит
-- sync-журнал M3, до него удаление физическое). version инкрементируется
-- каждой правкой — base version для push-конфликтов M3.
-- Время — INTEGER unix nanoseconds (та же причина, что в 00004).
CREATE TABLE reading_annotations (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    file_id BLOB(16) NOT NULL CHECK (length(file_id) = 16),
    publication_id BLOB(16) NOT NULL CHECK (length(publication_id) = 16),
    kind TEXT NOT NULL CHECK (kind IN ('bookmark', 'highlight', 'note')),
    locator TEXT NOT NULL,
    color TEXT NOT NULL DEFAULT '',
    excerpt TEXT NOT NULL DEFAULT '',
    body TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 1,
    content_hash TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    device_id TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;

-- Список аннотаций книги в читалке (в порядке создания) и keyset-пагинация.
CREATE INDEX reading_annotations_file_idx ON reading_annotations (user_id, file_id, created_at, id);

-- +goose Down
DROP TABLE IF EXISTS reading_annotations;
