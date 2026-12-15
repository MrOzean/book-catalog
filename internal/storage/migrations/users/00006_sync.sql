-- +goose Up
-- Журнал изменений личных данных для cursor-based синхронизации (M3).
-- Курсор клиента — монотонный seq записи журнала, а не время устройства:
-- это исключает пропуски при clock skew и гарантирует доставку tombstones.
-- FK на users нет (как и в reading_*): в open mode пишется Nil UUID.
-- Записи журнала добавляются в той же транзакции, что и изменение данных.
CREATE TABLE sync_journal (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    entity_type TEXT NOT NULL CHECK (entity_type IN ('progress', 'status', 'annotation', 'settings')),
    entity_id BLOB(16) NOT NULL CHECK (length(entity_id) = 16),
    operation TEXT NOT NULL CHECK (operation IN ('upsert', 'delete')),
    payload TEXT NOT NULL DEFAULT '' CHECK (payload = '' OR json_valid(payload)),
    created_at INTEGER NOT NULL
);

-- Основной путь pull: все изменения пользователя после cursor.
CREATE INDEX sync_journal_user_seq_idx ON sync_journal (user_id, seq);
-- Проверка последнего tombstone по сущности при push (правка vs удаление).
CREATE INDEX sync_journal_entity_idx ON sync_journal (user_id, entity_type, entity_id, seq DESC);

-- Идемпотентность push: повторная доставка операции с тем же operation_id
-- и хэшем тела возвращает сохранённый ответ без повторного применения.
CREATE TABLE sync_operations (
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    operation_id TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    response TEXT NOT NULL CHECK (json_valid(response)),
    created_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, operation_id)
) WITHOUT ROWID;

-- +goose Down
DROP TABLE IF EXISTS sync_operations;
DROP TABLE IF EXISTS sync_journal;
