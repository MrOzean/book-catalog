-- +goose Up
-- Внешние идентичности (OIDC) выносятся из колонок users в отдельную
-- таблицу: у пользователя может быть несколько привязок, а смена
-- провайдера больше не требует правки базы руками.
CREATE TABLE user_identities (
    user_id    BLOB(16) NOT NULL REFERENCES users(id) ON DELETE CASCADE CHECK (length(user_id) = 16),
    issuer     TEXT NOT NULL CHECK (length(trim(issuer)) > 0),
    subject    TEXT NOT NULL CHECK (length(trim(subject)) > 0),
    created_at TEXT NOT NULL,
    PRIMARY KEY (issuer, subject)
) WITHOUT ROWID;

CREATE INDEX user_identities_user_idx ON user_identities (user_id);

-- Переносим существующие OIDC-привязки из колонок users.
INSERT INTO user_identities (user_id, issuer, subject, created_at)
    SELECT id, oidc_issuer, oidc_subject, created_at
    FROM users
    WHERE oidc_subject != '';

-- Индекс ссылается на удаляемые колонки — сначала удаляем его.
DROP INDEX users_oidc_identity_idx;
ALTER TABLE users DROP COLUMN oidc_issuer;
ALTER TABLE users DROP COLUMN oidc_subject;

-- +goose Down
ALTER TABLE users ADD COLUMN oidc_issuer TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN oidc_subject TEXT NOT NULL DEFAULT '';

-- В колонки users помещается только одна привязка: берём самую раннюю.
UPDATE users SET
    oidc_issuer = COALESCE((
        SELECT issuer FROM user_identities
        WHERE user_id = users.id
        ORDER BY created_at, issuer, subject
        LIMIT 1
    ), ''),
    oidc_subject = COALESCE((
        SELECT subject FROM user_identities
        WHERE user_id = users.id
        ORDER BY created_at, issuer, subject
        LIMIT 1
    ), '');

CREATE UNIQUE INDEX users_oidc_identity_idx
    ON users (oidc_issuer, oidc_subject)
    WHERE oidc_subject != '';

DROP TABLE IF EXISTS user_identities;
