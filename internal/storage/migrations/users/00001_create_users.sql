-- +goose Up
CREATE TABLE users (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    login TEXT NOT NULL UNIQUE COLLATE NOCASE CHECK (length(trim(login)) > 0),
    display_name TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT 'reader' CHECK (role IN ('admin', 'reader')),
    oidc_issuer TEXT NOT NULL DEFAULT '',
    oidc_subject TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

-- Локальные пользователи имеют пустой oidc_subject; уникальность внешней
-- идентичности проверяется только для OIDC-пользователей.
CREATE UNIQUE INDEX users_oidc_identity_idx
    ON users (oidc_issuer, oidc_subject)
    WHERE oidc_subject != '';

CREATE TABLE sessions (
    id BLOB(32) PRIMARY KEY,
    user_id BLOB(16) NOT NULL REFERENCES users(id) ON DELETE CASCADE CHECK (length(user_id) = 16),
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    last_seen_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE INDEX sessions_user_idx ON sessions (user_id);

-- +goose Down
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS users;
