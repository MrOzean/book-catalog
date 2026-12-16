-- +goose NO TRANSACTION
-- +goose Up
-- Убираем избыточные колонки code у групп и жанров: у жанров id и был
-- кодом, у групп code всегда выводился из id (group:<code>). Пересборка
-- таблиц обязательна: SQLite не умеет DROP COLUMN для UNIQUE-колонок.
PRAGMA foreign_keys = OFF;

CREATE TABLE genre_groups_new (
    id TEXT PRIMARY KEY,
    sort_order INTEGER NOT NULL DEFAULT 0,
    origin TEXT NOT NULL DEFAULT 'builtin' CHECK (origin IN ('builtin', 'custom')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

INSERT INTO genre_groups_new (id, sort_order, origin, created_at, updated_at)
SELECT id, sort_order, origin, created_at, updated_at FROM genre_groups;

CREATE TABLE genres_new (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES genre_groups(id) ON DELETE CASCADE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    origin TEXT NOT NULL DEFAULT 'builtin' CHECK (origin IN ('builtin', 'custom')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

INSERT INTO genres_new (id, group_id, sort_order, origin, created_at, updated_at)
SELECT id, group_id, sort_order, origin, created_at, updated_at FROM genres;

DROP TABLE genres;
DROP TABLE genre_groups;
ALTER TABLE genre_groups_new RENAME TO genre_groups;
ALTER TABLE genres_new RENAME TO genres;

CREATE INDEX genres_group_sort_idx
    ON genres (group_id, sort_order, id);

PRAGMA foreign_keys = ON;

-- +goose Down
PRAGMA foreign_keys = OFF;

CREATE TABLE genre_groups_old (
    id TEXT PRIMARY KEY,
    code TEXT NOT NULL UNIQUE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    origin TEXT NOT NULL DEFAULT 'builtin' CHECK (origin IN ('builtin', 'custom')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

INSERT INTO genre_groups_old (id, code, sort_order, origin, created_at, updated_at)
SELECT
    id,
    CASE WHEN id LIKE 'group:%' THEN substr(id, 7) ELSE id END,
    sort_order,
    origin,
    created_at,
    updated_at
FROM genre_groups;

CREATE TABLE genres_old (
    id TEXT PRIMARY KEY,
    group_id TEXT NOT NULL REFERENCES genre_groups(id) ON DELETE CASCADE,
    code TEXT NOT NULL UNIQUE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    origin TEXT NOT NULL DEFAULT 'builtin' CHECK (origin IN ('builtin', 'custom')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

INSERT INTO genres_old (id, group_id, code, sort_order, origin, created_at, updated_at)
SELECT id, group_id, id, sort_order, origin, created_at, updated_at FROM genres;

DROP TABLE genres;
DROP TABLE genre_groups;
ALTER TABLE genre_groups_old RENAME TO genre_groups;
ALTER TABLE genres_old RENAME TO genres;

CREATE INDEX genres_group_sort_idx
    ON genres (group_id, sort_order, id);

PRAGMA foreign_keys = ON;
