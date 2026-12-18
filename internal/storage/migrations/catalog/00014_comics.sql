-- +goose Up
-- Серии комиксов и манги: отдельная таблица, чтобы одноимённые серии
-- из разных папок/издателей не сливались молча (идентичность по папке).
CREATE TABLE comic_series (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    library_id BLOB(16) NOT NULL REFERENCES libraries(id) ON DELETE CASCADE CHECK (length(library_id) = 16),
    generation_id BLOB(16) REFERENCES import_generations(id) ON DELETE SET NULL CHECK (generation_id IS NULL OR length(generation_id) = 16),
    source_key TEXT NOT NULL CHECK (length(trim(source_key)) > 0),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    localized_name TEXT NOT NULL DEFAULT '',
    sort_name TEXT NOT NULL,
    publisher TEXT NOT NULL DEFAULT '',
    imprint TEXT NOT NULL DEFAULT '',
    folder_path TEXT NOT NULL DEFAULT '',
    starting_year INTEGER,
    summary TEXT NOT NULL DEFAULT '',
    age_rating TEXT NOT NULL DEFAULT '',
    language TEXT NOT NULL DEFAULT '',
    deleted INTEGER NOT NULL DEFAULT 0 CHECK (deleted IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (library_id, source_key)
) WITHOUT ROWID;

CREATE INDEX comic_series_library_sort_idx
    ON comic_series (library_id, sort_name, name);

CREATE INDEX comic_series_generation_idx
    ON comic_series (generation_id);

-- Метаданные комиксного выпуска (1:1 к publications).
CREATE TABLE comic_publication_metadata (
    publication_id BLOB(16) PRIMARY KEY REFERENCES publications(id) ON DELETE CASCADE CHECK (length(publication_id) = 16),
    series_id BLOB(16) REFERENCES comic_series(id) ON DELETE SET NULL CHECK (series_id IS NULL OR length(series_id) = 16),
    publisher TEXT NOT NULL DEFAULT '',
    imprint TEXT NOT NULL DEFAULT '',
    volume TEXT NOT NULL DEFAULT '',
    volume_sort REAL,
    number TEXT NOT NULL DEFAULT '',
    number_sort REAL,
    chapter TEXT NOT NULL DEFAULT '',
    chapter_sort REAL,
    issue_kind TEXT NOT NULL DEFAULT 'regular' CHECK (issue_kind IN ('regular', 'special', 'annual', 'one_shot', 'tpb', 'omnibus', 'extra', 'artbook')),
    is_special INTEGER NOT NULL DEFAULT 0 CHECK (is_special IN (0, 1)),
    format TEXT NOT NULL DEFAULT '',
    story_arc TEXT NOT NULL DEFAULT '',
    story_arc_number TEXT NOT NULL DEFAULT '',
    age_rating TEXT NOT NULL DEFAULT '',
    page_count INTEGER NOT NULL DEFAULT 0,
    reading_direction TEXT NOT NULL DEFAULT '' CHECK (reading_direction IN ('', 'ltr', 'rtl')),
    sort_key TEXT NOT NULL DEFAULT '',
    parser_version INTEGER NOT NULL DEFAULT 1,
    comic_info_json TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE INDEX comic_metadata_series_sort_idx
    ON comic_publication_metadata (series_id, sort_key, publication_id);

CREATE INDEX comic_metadata_series_number_idx
    ON comic_publication_metadata (series_id, volume_sort, number_sort);

-- +goose Down
DROP TABLE IF EXISTS comic_publication_metadata;
DROP TABLE IF EXISTS comic_series;
