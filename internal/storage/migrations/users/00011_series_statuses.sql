-- +goose Up
-- Независимые статусы чтения комиксных серий (comic_series.id) и элементы
-- ручных полок для серий. Статусы серий не трогают статусы выпусков и
-- проекцию read_marks: ключ — стабильный comic_series.id (сохраняется
-- переимпортами по (library_id, source_key)), content_hash не нужен.
CREATE TABLE series_reading_status (
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    series_id BLOB(16) NOT NULL CHECK (length(series_id) = 16),
    status TEXT NOT NULL CHECK (status IN ('want', 'reading', 'done')),
    updated_at INTEGER NOT NULL,
    device_id TEXT NOT NULL DEFAULT '',
    hlc TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, series_id)
) WITHOUT ROWID;

CREATE INDEX series_reading_status_shelf_idx ON series_reading_status (user_id, status, updated_at DESC);

-- Элемент полки хранит XOR publication_id (книга/выпуск) или series_id
-- (комиксная серия). SQLite не умеет менять ограничения ALTER TABLE, поэтому
-- таблица пересобирается с сохранением строк и id.
CREATE TABLE shelf_items_new (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    shelf_id BLOB(16) NOT NULL CHECK (length(shelf_id) = 16),
    publication_id BLOB(16) CHECK (publication_id IS NULL OR length(publication_id) = 16),
    series_id BLOB(16) CHECK (series_id IS NULL OR length(series_id) = 16),
    position TEXT NOT NULL DEFAULT '',
    added_at INTEGER NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    updated_at INTEGER NOT NULL,
    device_id TEXT NOT NULL DEFAULT '',
    hlc TEXT NOT NULL DEFAULT '',
    CHECK ((publication_id IS NOT NULL) != (series_id IS NOT NULL))
) WITHOUT ROWID;

INSERT INTO shelf_items_new (
    id, user_id, shelf_id, publication_id, series_id, position, added_at, version, updated_at, device_id, hlc
)
SELECT id, user_id, shelf_id, publication_id, NULL, position, added_at, version, updated_at, device_id, hlc
FROM shelf_items;

DROP TABLE shelf_items;
ALTER TABLE shelf_items_new RENAME TO shelf_items;

CREATE UNIQUE INDEX shelf_items_pub_uniq ON shelf_items (user_id, shelf_id, publication_id) WHERE publication_id IS NOT NULL;
CREATE UNIQUE INDEX shelf_items_series_uniq ON shelf_items (user_id, shelf_id, series_id) WHERE series_id IS NOT NULL;
CREATE INDEX shelf_items_shelf_idx ON shelf_items (user_id, shelf_id, position, added_at, id);
CREATE INDEX shelf_items_publication_idx ON shelf_items (user_id, publication_id);
CREATE INDEX shelf_items_series_idx ON shelf_items (user_id, series_id);

-- Расширение sync_journal типом seriesStatus с сохранением seq
-- (как в 00008: явный INSERT seq обновляет sqlite_sequence до max(seq)).
CREATE TABLE sync_journal_new (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    entity_type TEXT NOT NULL CHECK (entity_type IN (
        'progress', 'status', 'annotation', 'settings',
        'shelf', 'shelfItem', 'smartList', 'seriesStatus'
    )),
    entity_id BLOB(16) NOT NULL CHECK (length(entity_id) = 16),
    operation TEXT NOT NULL CHECK (operation IN ('upsert', 'delete')),
    payload TEXT NOT NULL DEFAULT '' CHECK (payload = '' OR json_valid(payload)),
    created_at INTEGER NOT NULL
);
INSERT INTO sync_journal_new (seq, user_id, entity_type, entity_id, operation, payload, created_at)
SELECT seq, user_id, entity_type, entity_id, operation, payload, created_at FROM sync_journal;
DROP TABLE sync_journal;
ALTER TABLE sync_journal_new RENAME TO sync_journal;
CREATE INDEX sync_journal_user_seq_idx ON sync_journal (user_id, seq);
CREATE INDEX sync_journal_entity_idx ON sync_journal (user_id, entity_type, entity_id, seq DESC);

-- +goose Down
CREATE TABLE shelf_items_old (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    shelf_id BLOB(16) NOT NULL CHECK (length(shelf_id) = 16),
    publication_id BLOB(16) NOT NULL CHECK (length(publication_id) = 16),
    position TEXT NOT NULL DEFAULT '',
    added_at INTEGER NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    updated_at INTEGER NOT NULL,
    device_id TEXT NOT NULL DEFAULT '',
    hlc TEXT NOT NULL DEFAULT '',
    UNIQUE (user_id, shelf_id, publication_id)
) WITHOUT ROWID;

INSERT INTO shelf_items_old (
    id, user_id, shelf_id, publication_id, position, added_at, version, updated_at, device_id, hlc
)
SELECT id, user_id, shelf_id, publication_id, position, added_at, version, updated_at, device_id, hlc
FROM shelf_items
WHERE publication_id IS NOT NULL;

DROP TABLE shelf_items;
ALTER TABLE shelf_items_old RENAME TO shelf_items;
CREATE INDEX shelf_items_shelf_idx ON shelf_items (user_id, shelf_id, position, added_at, id);
CREATE INDEX shelf_items_publication_idx ON shelf_items (user_id, publication_id);

CREATE TABLE sync_journal_old (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    entity_type TEXT NOT NULL CHECK (entity_type IN (
        'progress', 'status', 'annotation', 'settings',
        'shelf', 'shelfItem', 'smartList'
    )),
    entity_id BLOB(16) NOT NULL CHECK (length(entity_id) = 16),
    operation TEXT NOT NULL CHECK (operation IN ('upsert', 'delete')),
    payload TEXT NOT NULL DEFAULT '' CHECK (payload = '' OR json_valid(payload)),
    created_at INTEGER NOT NULL
);
INSERT INTO sync_journal_old (seq, user_id, entity_type, entity_id, operation, payload, created_at)
SELECT seq, user_id, entity_type, entity_id, operation, payload, created_at
FROM sync_journal
WHERE entity_type != 'seriesStatus';
DROP TABLE sync_journal;
ALTER TABLE sync_journal_old RENAME TO sync_journal;
CREATE INDEX sync_journal_user_seq_idx ON sync_journal (user_id, seq);
CREATE INDEX sync_journal_entity_idx ON sync_journal (user_id, entity_type, entity_id, seq DESC);

DROP TABLE IF EXISTS series_reading_status;
