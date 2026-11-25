-- +goose Up
-- Развитие материализации доступности (00005): вместо булева флага —
-- формат доступного файла активного поколения ('' — доступного файла нет).
-- Колонка покрывает и чистый режим availability=available
-- (available_format != ''), и комбинацию availability=available&format=...
-- (available_format = ?), которая раньше шла в Bleve и стоила ~секунду
-- полного обхода совпадений на страницу, см. docs/bleve-browse-performance.md.
DROP INDEX IF EXISTS publications_available_title_idx;
DROP INDEX IF EXISTS publications_available_created_idx;
DROP INDEX IF EXISTS publications_available_id_idx;
ALTER TABLE publications DROP COLUMN has_available_file;

ALTER TABLE publications ADD COLUMN available_format TEXT NOT NULL DEFAULT '';

-- Бэкфилл тем же условием, что join файла в листинге: файл активного
-- поколения с availability='available'. MAX — детерминированный выбор при
-- теоретических нескольких доступных файлах; тот же агрегат используют
-- импорт и пересчёт availability.
UPDATE publications SET available_format = COALESCE((
    SELECT MAX(f.format) FROM media_files f
    WHERE f.publication_id = publications.id
      AND f.generation_id = publications.generation_id
      AND f.availability = 'available'
), '');

-- Частичные индексы чистого дефолтного режима (available_format != '').
CREATE INDEX publications_available_title_idx
    ON publications (sort_title, id)
    WHERE deleted = 0 AND available_format != '';

CREATE INDEX publications_available_created_idx
    ON publications (created_at, id)
    WHERE deleted = 0 AND available_format != '';

CREATE INDEX publications_available_id_idx
    ON publications (id)
    WHERE deleted = 0 AND available_format != '';

-- Частичные индексы режима availability=available&format=...: ведущая
-- колонка available_format сужает скан до одного формата, дальше — порядок
-- сортировки.
CREATE INDEX publications_available_format_title_idx
    ON publications (available_format, sort_title, id)
    WHERE deleted = 0 AND available_format != '';

CREATE INDEX publications_available_format_created_idx
    ON publications (available_format, created_at, id)
    WHERE deleted = 0 AND available_format != '';

CREATE INDEX publications_available_format_id_idx
    ON publications (available_format, id)
    WHERE deleted = 0 AND available_format != '';

-- +goose Down
DROP INDEX IF EXISTS publications_available_format_id_idx;
DROP INDEX IF EXISTS publications_available_format_created_idx;
DROP INDEX IF EXISTS publications_available_format_title_idx;
DROP INDEX IF EXISTS publications_available_id_idx;
DROP INDEX IF EXISTS publications_available_created_idx;
DROP INDEX IF EXISTS publications_available_title_idx;
ALTER TABLE publications DROP COLUMN available_format;
ALTER TABLE publications ADD COLUMN has_available_file INTEGER NOT NULL DEFAULT 0
    CHECK (has_available_file IN (0, 1));
UPDATE publications SET has_available_file = 1
WHERE EXISTS (
    SELECT 1 FROM media_files f
    WHERE f.publication_id = publications.id
      AND f.generation_id = publications.generation_id
      AND f.availability = 'available'
);
CREATE INDEX publications_available_title_idx
    ON publications (sort_title, id)
    WHERE deleted = 0 AND has_available_file = 1;
CREATE INDEX publications_available_created_idx
    ON publications (created_at, id)
    WHERE deleted = 0 AND has_available_file = 1;
CREATE INDEX publications_available_id_idx
    ON publications (id)
    WHERE deleted = 0 AND has_available_file = 1;
