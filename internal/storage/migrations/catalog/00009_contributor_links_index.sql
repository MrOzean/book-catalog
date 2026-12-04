-- +goose Up
-- Индекс под выборки и удаления по contributor_id. Без него очистка
-- контрибуторов-сирот (DELETE FROM contributors WHERE NOT EXISTS ...) на
-- большом каталоге вырождалась в полный SCAN publication_contributors на
-- каждого контрибутора (сотни тысяч × миллионы строк) и фактически
-- навсегда блокировала writer внутри транзакции library.delete/cleanup.
CREATE INDEX publication_contributors_contributor_idx
    ON publication_contributors (contributor_id);

-- +goose Down
DROP INDEX IF EXISTS publication_contributors_contributor_idx;
