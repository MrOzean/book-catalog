-- +goose Up
-- Именованные OPDS-пароли: отдельные отзываемые учётные данные для
-- OPDS-клиентов. Основной пароль пользователя для Basic Auth OPDS не
-- используется; в базе хранится только Argon2id-хэш.
CREATE TABLE opds_credentials (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    user_id BLOB(16) NOT NULL REFERENCES users(id) ON DELETE CASCADE CHECK (length(user_id) = 16),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    password_hash TEXT NOT NULL CHECK (length(password_hash) > 0),
    created_at TEXT NOT NULL,
    last_used_at TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;

CREATE INDEX opds_credentials_user_idx
    ON opds_credentials (user_id, created_at, id);

CREATE UNIQUE INDEX opds_credentials_user_name_idx
    ON opds_credentials (user_id, name COLLATE NOCASE);

-- +goose Down
DROP TABLE IF EXISTS opds_credentials;
