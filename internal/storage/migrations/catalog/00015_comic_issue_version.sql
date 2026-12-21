-- +goose Up
-- Номер ревизии выпуска ((v1), (v2), "Series 001 v2"): отличает разные
-- версии одной главы/номера от настоящих дубликатов и задаёт их порядок.
ALTER TABLE comic_publication_metadata
    ADD COLUMN version INTEGER NOT NULL DEFAULT 0 CHECK (version >= 0);

-- +goose Down
ALTER TABLE comic_publication_metadata DROP COLUMN version;
