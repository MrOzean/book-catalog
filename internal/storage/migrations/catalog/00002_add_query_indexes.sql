-- +goose Up
-- Индекс покрывает JOIN publications -> media_files по обоим условиям
-- (publication_id AND generation_id). Без него оптимизатор выбирал
-- media_files_generation_idx, где одна generation содержит все файлы
-- библиотеки, что давало квадратичную сложность выборки страниц.
CREATE INDEX media_files_publication_generation_idx
    ON media_files (publication_id, generation_id);

-- Индекс покрывает фильтр по библиотеке с сортировкой по id
-- (каталог, keyset-пагинация, постраничная синхронизация поискового индекса).
-- Без него требовалась TEMP B-TREE сортировка всех строк библиотеки
-- на каждую страницу.
CREATE INDEX publications_library_id_idx
    ON publications (library_id, id);

-- Персистентный счётчик пропущенных записей (DEL=1, фильтр форматов) для
-- статистики библиотеки; раньше значение жило только в ответе импорта.
ALTER TABLE import_generations ADD COLUMN skipped_count INTEGER NOT NULL DEFAULT 0;

-- +goose Down
DROP INDEX IF EXISTS publications_library_id_idx;
DROP INDEX IF EXISTS media_files_publication_generation_idx;
ALTER TABLE import_generations DROP COLUMN skipped_count;
