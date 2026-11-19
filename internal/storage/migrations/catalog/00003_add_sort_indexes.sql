-- +goose Up
-- Покрывают сортировку каталога (и browse-запросы поискового API) по
-- sort_title/created_at с пагинацией без TEMP B-TREE сортировки всех строк
-- каталога на каждый запрос.
CREATE INDEX publications_sort_title_idx
    ON publications (sort_title, id);

CREATE INDEX publications_created_at_idx
    ON publications (created_at, id);

-- +goose Down
DROP INDEX IF EXISTS publications_created_at_idx;
DROP INDEX IF EXISTS publications_sort_title_idx;
