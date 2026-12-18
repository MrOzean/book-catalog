-- +goose Up
-- Индексы для OPDS-навигации на миллионных каталогах.
-- Авторы перечисляются в порядке sort_name/canonical_name именно через этот
-- индекс: запрос с GROUP BY по тем же колонкам читает индекс потоково и
-- останавливается после LIMIT групп, не строя TEMP B-TREE по всему каталогу.
CREATE INDEX contributors_sort_name_idx
    ON contributors (sort_name, canonical_name, id);

-- Связь автор → публикации для быстрого COUNT по одному автору и обхода
-- publication_contributors без чтения ролей, отличных от author.
CREATE INDEX publication_contributors_author_idx
    ON publication_contributors (contributor_id, publication_id)
    WHERE role = 'author';

-- Серии доступных публикаций: частичный индекс покрывает фильтр и порядок
-- GROUP BY/ORDER BY по sort_series_name.
CREATE INDEX publications_available_series_idx
    ON publications (sort_series_name, series_name)
    WHERE deleted = 0 AND available_format != '' AND sort_series_name != '';

-- +goose Down
DROP INDEX IF EXISTS publications_available_series_idx;
DROP INDEX IF EXISTS publication_contributors_author_idx;
DROP INDEX IF EXISTS contributors_sort_name_idx;
