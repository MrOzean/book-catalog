-- +goose Up
CREATE TABLE libraries (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    kind TEXT NOT NULL CHECK (kind IN ('books', 'comics')),
    source_type TEXT NOT NULL CHECK (source_type IN ('inpx', 'folder')),
    root_path TEXT NOT NULL CHECK (length(trim(root_path)) > 0),
    catalog_path TEXT NOT NULL DEFAULT '',
    parser_profile TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    active_generation_id BLOB(16) CHECK (active_generation_id IS NULL OR length(active_generation_id) = 16),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE TABLE import_generations (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    library_id BLOB(16) NOT NULL REFERENCES libraries(id) ON DELETE CASCADE CHECK (length(library_id) = 16),
    revision INTEGER NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('staging', 'published', 'failed', 'archived')),
    fingerprint TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL,
    finished_at TEXT,
    error TEXT NOT NULL DEFAULT '',
    UNIQUE (library_id, revision)
) WITHOUT ROWID;

CREATE INDEX import_generations_library_status_idx
    ON import_generations (library_id, status);

CREATE TABLE publications (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    library_id BLOB(16) NOT NULL REFERENCES libraries(id) ON DELETE CASCADE CHECK (length(library_id) = 16),
    generation_id BLOB(16) REFERENCES import_generations(id) ON DELETE SET NULL CHECK (generation_id IS NULL OR length(generation_id) = 16),
    source_item_key TEXT NOT NULL CHECK (length(trim(source_item_key)) > 0),
    title TEXT NOT NULL CHECK (length(trim(title)) > 0),
    sort_title TEXT NOT NULL,
    language TEXT NOT NULL DEFAULT '',
    publication_type TEXT NOT NULL DEFAULT '',
    year INTEGER,
    rating INTEGER NOT NULL DEFAULT 0 CHECK (rating BETWEEN 0 AND 10),
    isbn TEXT NOT NULL DEFAULT '',
    series_name TEXT NOT NULL DEFAULT '',
    sort_series_name TEXT NOT NULL DEFAULT '',
    series_number TEXT NOT NULL DEFAULT '',
    genres TEXT NOT NULL DEFAULT '[]',
    keywords TEXT NOT NULL DEFAULT '[]',
    raw_data TEXT NOT NULL DEFAULT '{}',
    deleted INTEGER NOT NULL DEFAULT 0 CHECK (deleted IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (library_id, source_item_key)
) WITHOUT ROWID;

CREATE INDEX publications_library_sort_idx
    ON publications (library_id, sort_title, title);

CREATE INDEX publications_library_series_idx
    ON publications (library_id, series_name, series_number);

CREATE INDEX publications_generation_idx
    ON publications (generation_id);

CREATE TABLE contributors (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    canonical_name TEXT NOT NULL COLLATE NOCASE,
    sort_name TEXT NOT NULL DEFAULT '',
    UNIQUE (canonical_name)
) WITHOUT ROWID;

CREATE INDEX contributors_canonical_name_idx
    ON contributors (canonical_name);

CREATE TABLE publication_contributors (
    publication_id BLOB(16) NOT NULL REFERENCES publications(id) ON DELETE CASCADE CHECK (length(publication_id) = 16),
    contributor_id BLOB(16) NOT NULL REFERENCES contributors(id) ON DELETE CASCADE CHECK (length(contributor_id) = 16),
    role TEXT NOT NULL CHECK (length(trim(role)) > 0),
    PRIMARY KEY (publication_id, contributor_id, role)
) WITHOUT ROWID;

CREATE TABLE media_files (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    publication_id BLOB(16) NOT NULL REFERENCES publications(id) ON DELETE CASCADE CHECK (length(publication_id) = 16),
    generation_id BLOB(16) REFERENCES import_generations(id) ON DELETE SET NULL CHECK (generation_id IS NULL OR length(generation_id) = 16),
    source_item_key TEXT NOT NULL DEFAULT '',
    relative_path TEXT NOT NULL DEFAULT '',
    archive_path TEXT NOT NULL DEFAULT '',
    inner_path TEXT NOT NULL DEFAULT '',
    insno INTEGER NOT NULL DEFAULT 0,
    container_kind TEXT NOT NULL DEFAULT '',
    format TEXT NOT NULL CHECK (length(trim(format)) > 0),
    size INTEGER NOT NULL DEFAULT 0,
    mtime INTEGER NOT NULL DEFAULT 0,
    hash TEXT NOT NULL DEFAULT '',
    availability TEXT NOT NULL DEFAULT 'available' CHECK (availability IN ('available', 'missing')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (publication_id, relative_path)
) WITHOUT ROWID;

CREATE INDEX media_files_publication_idx
    ON media_files (publication_id);

CREATE INDEX media_files_generation_idx
    ON media_files (generation_id);

CREATE TABLE scan_issues (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    library_id BLOB(16) NOT NULL REFERENCES libraries(id) ON DELETE CASCADE CHECK (length(library_id) = 16),
    generation_id BLOB(16) REFERENCES import_generations(id) ON DELETE SET NULL CHECK (generation_id IS NULL OR length(generation_id) = 16),
    path TEXT NOT NULL,
    code TEXT NOT NULL,
    message TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
) WITHOUT ROWID;

CREATE INDEX scan_issues_library_idx
    ON scan_issues (library_id, code);

-- +goose Down
DROP TABLE IF EXISTS scan_issues;
DROP TABLE IF EXISTS media_files;
DROP TABLE IF EXISTS publication_contributors;
DROP TABLE IF EXISTS contributors;
DROP TABLE IF EXISTS publications;
DROP TABLE IF EXISTS import_generations;
DROP TABLE IF EXISTS libraries;
