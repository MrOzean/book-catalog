-- +goose Up
-- Разделение западных комиксов и манги: medium определяется по ComicInfo.Manga,
-- профилю библиотеки и направлению чтения, чтобы различать их даже внутри
-- одной смешанной библиотеки.
ALTER TABLE comic_series
    ADD COLUMN medium TEXT NOT NULL DEFAULT '' CHECK (medium IN ('', 'comic', 'manga'));

ALTER TABLE comic_publication_metadata
    ADD COLUMN medium TEXT NOT NULL DEFAULT '' CHECK (medium IN ('', 'comic', 'manga'));

-- Бэкфилл выпусков: приоритет ComicInfo.Manga → профиль библиотеки → RTL.
UPDATE comic_publication_metadata
SET medium = CASE
    WHEN json_valid(comic_info_json) = 1
         AND lower(trim(COALESCE(json_extract(comic_info_json, '$.manga'), ''))) IN ('yes', 'yesandrighttoleft')
        THEN 'manga'
    WHEN json_valid(comic_info_json) = 1
         AND lower(trim(COALESCE(json_extract(comic_info_json, '$.manga'), ''))) = 'no'
        THEN 'comic'
    WHEN (
        SELECT l.parser_profile
        FROM publications p
        JOIN libraries l ON l.id = p.library_id
        WHERE p.id = comic_publication_metadata.publication_id
    ) = 'manga' THEN 'manga'
    WHEN reading_direction = 'rtl' THEN 'manga'
    ELSE 'comic'
END;

-- Бэкфилл серий: манга, если хотя бы один её выпуск отнесён к манге.
UPDATE comic_series
SET medium = CASE
    WHEN EXISTS (
        SELECT 1 FROM comic_publication_metadata m
        WHERE m.series_id = comic_series.id AND m.medium = 'manga'
    ) THEN 'manga'
    ELSE 'comic'
END;

CREATE INDEX comic_series_library_medium_sort_idx
    ON comic_series (library_id, medium, sort_name, name);

-- +goose Down
DROP INDEX IF EXISTS comic_series_library_medium_sort_idx;

ALTER TABLE comic_series DROP COLUMN medium;
ALTER TABLE comic_publication_metadata DROP COLUMN medium;
