-- +goose Up
-- Справочник жанров: группы (только навигация), листовые жанры,
-- локализованные названия, алиасы сопоставления и служебные метаданные.
-- Заполняется из встроенного JSON при старте (internal/genres.Seed).
CREATE TABLE genre_groups (
    id TEXT PRIMARY KEY,
    code TEXT NOT NULL UNIQUE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    origin TEXT NOT NULL DEFAULT 'builtin' CHECK (origin IN ('builtin', 'custom')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE genres (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES genre_groups(id) ON DELETE CASCADE,
    code TEXT NOT NULL UNIQUE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    origin TEXT NOT NULL DEFAULT 'builtin' CHECK (origin IN ('builtin', 'custom')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE INDEX genres_group_sort_idx
    ON genres (group_id, sort_order, id);

CREATE TABLE genre_names (
    entity_type TEXT NOT NULL CHECK (entity_type IN ('group', 'genre')),
    entity_id TEXT NOT NULL,
    lang TEXT NOT NULL,
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    PRIMARY KEY (entity_type, entity_id, lang)
) WITHOUT ROWID;

CREATE TABLE genre_aliases (
    id TEXT PRIMARY KEY,
    genre_id TEXT NOT NULL REFERENCES genres(id) ON DELETE CASCADE,
    alias TEXT NOT NULL CHECK (length(trim(alias)) > 0),
    alias_norm TEXT NOT NULL UNIQUE CHECK (length(alias_norm) > 0),
    origin TEXT NOT NULL DEFAULT 'custom' CHECK (origin IN ('builtin', 'custom')),
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE INDEX genre_aliases_genre_idx
    ON genre_aliases (genre_id);

CREATE TABLE meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;

-- +goose Down
DROP TABLE IF EXISTS meta;
DROP TABLE IF EXISTS genre_aliases;
DROP TABLE IF EXISTS genre_names;
DROP TABLE IF EXISTS genres;
DROP TABLE IF EXISTS genre_groups;
