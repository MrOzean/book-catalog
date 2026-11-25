-- +goose Up
-- Материализация доступности файла для дефолтного browse-режима
-- (availability=available): флаг «у публикации есть доступный файл активного
-- поколения» плюс частичные индексы сортировки только по доступным записям.
-- Листинг дефолтного режима становится keyset-сканом по частичному индексу
-- (миллисекунды на любой странице) вместо полного обхода совпадений в Bleve
-- (~секунда на страницу), см. docs/bleve-browse-performance.md.
-- Флаг поддерживается импортом и пересчётом availability архивов.
ALTER TABLE publications ADD COLUMN has_available_file INTEGER NOT NULL DEFAULT 0
    CHECK (has_available_file IN (0, 1));

-- Бэкфилл тем же условием, что join файла в листинге: файл активного
-- поколения публикации с availability='available'.
UPDATE publications SET has_available_file = 1
WHERE EXISTS (
    SELECT 1 FROM media_files f
    WHERE f.publication_id = publications.id
      AND f.generation_id = publications.generation_id
      AND f.availability = 'available'
);

-- Частичные индексы покрывают keyset-листинг идентификаторов дефолтного
-- режима: скан только доступных записей в порядке сортировки, без TEMP
-- B-TREE и без чтения недоступных строк.
CREATE INDEX publications_available_title_idx
    ON publications (sort_title, id)
    WHERE deleted = 0 AND has_available_file = 1;

CREATE INDEX publications_available_created_idx
    ON publications (created_at, id)
    WHERE deleted = 0 AND has_available_file = 1;

CREATE INDEX publications_available_id_idx
    ON publications (id)
    WHERE deleted = 0 AND has_available_file = 1;

-- +goose Down
DROP INDEX IF EXISTS publications_available_id_idx;
DROP INDEX IF EXISTS publications_available_created_idx;
DROP INDEX IF EXISTS publications_available_title_idx;
ALTER TABLE publications DROP COLUMN has_available_file;
