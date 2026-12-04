-- +goose Up
-- Аннотация публикации для карточек каталога: заполняется импортом из
-- метаданных файла (FB2 title-info/annotation, EPUB dc:description),
-- у INPX-записей аннотации нет — колонка остаётся пустой.
ALTER TABLE publications ADD COLUMN annotation TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE publications DROP COLUMN annotation;
