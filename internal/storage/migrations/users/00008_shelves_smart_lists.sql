-- +goose Up
-- Личные полки и умные списки (M2). Полки — ручные именованные списки книг
-- с ручным порядком; умные списки — сохранённые динамические правила
-- фильтров каталога. Обе сущности синхронизируются через sync_journal (M3).
-- Идентификаторы генерируются клиентом (офлайн-создание), время — unix nanos,
-- как в остальных таблицах личных данных.
CREATE TABLE shelves (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    version INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    device_id TEXT NOT NULL DEFAULT '',
    hlc TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;

CREATE INDEX shelves_user_idx ON shelves (user_id, created_at, id);

-- Элемент полки. id — детерминированный UUID (клиент и сервер выводят его
-- из shelf_id + publication_id), поэтому добавление одной книги с двух
-- устройств офлайн сходится в одну запись. position — лексикографический
-- fractional-index ключ ручного порядка (пустой — по дате добавления).
CREATE TABLE shelf_items (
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

CREATE INDEX shelf_items_shelf_idx ON shelf_items (user_id, shelf_id, position, added_at, id);
CREATE INDEX shelf_items_publication_idx ON shelf_items (user_id, publication_id);

-- Умный список: rule — канонический JSON параметров фильтров каталога
-- (валидируется на сервере тем же парсером, что /search/publications).
CREATE TABLE smart_lists (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    name TEXT NOT NULL,
    rule TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(rule)),
    version INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    device_id TEXT NOT NULL DEFAULT '',
    hlc TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;

CREATE INDEX smart_lists_user_idx ON smart_lists (user_id, created_at, id);

-- Расширение sync_journal новыми типами сущностей: SQLite не умеет менять
-- CHECK-ограничение, поэтому таблица пересобирается с сохранением seq
-- (AUTOINCREMENT-последовательность SQLite обновляет по max(seq) сама).
CREATE TABLE sync_journal_new (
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
INSERT INTO sync_journal_new (seq, user_id, entity_type, entity_id, operation, payload, created_at)
SELECT seq, user_id, entity_type, entity_id, operation, payload, created_at FROM sync_journal;
DROP TABLE sync_journal;
ALTER TABLE sync_journal_new RENAME TO sync_journal;
CREATE INDEX sync_journal_user_seq_idx ON sync_journal (user_id, seq);
CREATE INDEX sync_journal_entity_idx ON sync_journal (user_id, entity_type, entity_id, seq DESC);

-- +goose Down
DROP TABLE IF EXISTS smart_lists;
DROP TABLE IF EXISTS shelf_items;
DROP TABLE IF EXISTS shelves;
