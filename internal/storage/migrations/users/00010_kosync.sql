-- +goose Up
-- KOSync (M5 KOReader): отдельные отзываемые пароли устройств и позиции чтения
-- протокола KOSync v1. В kosync_credentials.password_hash хранится Argon2id-хэш
-- от клиентского ключа x-auth-key (lowercase hex MD5 пароля, который считает
-- сам клиент KOReader); ни открытый пароль, ни сырой MD5 в базе не хранятся.
CREATE TABLE kosync_credentials (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    user_id BLOB(16) NOT NULL REFERENCES users(id) ON DELETE CASCADE CHECK (length(user_id) = 16),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    password_hash TEXT NOT NULL CHECK (length(password_hash) > 0),
    created_at TEXT NOT NULL,
    last_used_at TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;

CREATE INDEX kosync_credentials_user_idx
    ON kosync_credentials (user_id, created_at, id);

CREATE UNIQUE INDEX kosync_credentials_user_name_idx
    ON kosync_credentials (user_id, name COLLATE NOCASE);

-- Нативные позиции KOSync по паре (пользователь, document). document — 32 hex
-- partialMD5 файла (или MD5 имени файла в режиме FILENAME).
-- user_id НЕ ссылается FK на users: в open mode синхронизация пишется под
-- синтетического пользователя с Nil UUID (как reading_progress).
-- timestamp — серверное время последней записи в unix-секундах (KOSync
-- сравнивает его со своим os.time()). progress всегда строка (xpointer CRe
-- либо номер страницы десятичной строкой).
CREATE TABLE kosync_progress (
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    document TEXT NOT NULL CHECK (length(document) > 0 AND instr(document, ':') = 0),
    progress TEXT NOT NULL,
    percentage REAL NOT NULL CHECK (percentage >= 0 AND percentage <= 1),
    device TEXT NOT NULL,
    device_id TEXT NOT NULL DEFAULT '',
    timestamp INTEGER NOT NULL,
    PRIMARY KEY (user_id, document)
) WITHOUT ROWID;

-- +goose Down
DROP TABLE IF EXISTS kosync_progress;
DROP TABLE IF EXISTS kosync_credentials;
