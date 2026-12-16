-- +goose Up
-- Денормализованные связи публикаций с каноническими и сырыми жанрами.
-- Заменяют json_each по publications.genres в фильтрах и фасетках:
-- колонка publications.genres остаётся только как источник для одноразового
-- бэкфилла (internal/genres.BackfillCatalog) и новыми записями не используется.

CREATE TABLE publication_genres (
    publication_id BLOB(16) NOT NULL REFERENCES publications(id) ON DELETE CASCADE CHECK (length(publication_id) = 16),
    genre_id TEXT NOT NULL CHECK (length(trim(genre_id)) > 0),
    source TEXT NOT NULL DEFAULT 'import' CHECK (length(trim(source)) > 0),
    PRIMARY KEY (publication_id, genre_id)
) WITHOUT ROWID;

CREATE INDEX publication_genres_genre_idx
    ON publication_genres (genre_id, publication_id);

CREATE TABLE raw_genres (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    norm TEXT NOT NULL UNIQUE CHECK (length(norm) > 0),
    display TEXT NOT NULL CHECK (length(trim(display)) > 0)
);

CREATE TABLE publication_raw_genres (
    publication_id BLOB(16) NOT NULL REFERENCES publications(id) ON DELETE CASCADE CHECK (length(publication_id) = 16),
    raw_id INTEGER NOT NULL REFERENCES raw_genres(id) ON DELETE CASCADE,
    source TEXT NOT NULL DEFAULT 'import' CHECK (length(trim(source)) > 0),
    PRIMARY KEY (publication_id, raw_id)
) WITHOUT ROWID;

CREATE INDEX publication_raw_genres_raw_idx
    ON publication_raw_genres (raw_id, publication_id);

-- Исходные значения жанров публикации по источникам. Нужны для пересчёта
-- сопоставлений после правок алиасов без повторного разбора файлов.
CREATE TABLE publication_genre_inputs (
    publication_id BLOB(16) NOT NULL REFERENCES publications(id) ON DELETE CASCADE CHECK (length(publication_id) = 16),
    value_norm TEXT NOT NULL CHECK (length(value_norm) > 0),
    value_display TEXT NOT NULL CHECK (length(trim(value_display)) > 0),
    source TEXT NOT NULL DEFAULT 'import' CHECK (length(trim(source)) > 0),
    PRIMARY KEY (publication_id, value_norm, source)
) WITHOUT ROWID;

CREATE INDEX publication_genre_inputs_norm_idx
    ON publication_genre_inputs (value_norm, publication_id);

-- +goose Down
DROP TABLE IF EXISTS publication_genre_inputs;
DROP TABLE IF EXISTS publication_raw_genres;
DROP TABLE IF EXISTS raw_genres;
DROP TABLE IF EXISTS publication_genres;
