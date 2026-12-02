-- +goose Up
-- Персональные настройки пользователя (настройки читалки и прочие клиентские
-- предпочтения): один JSON-документ на пользователя. Хранение в users.sqlite
-- защищает данные от перестроения каталога и удаляется вместе с пользователем.
CREATE TABLE user_settings (
    user_id BLOB(16) PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE CHECK (length(user_id) = 16),
    settings TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(settings)),
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

-- +goose Down
DROP TABLE IF EXISTS user_settings;
