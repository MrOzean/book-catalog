-- +goose Up
-- Внешние обложки Traum: каталог covers/images относительно корня библиотеки
-- или абсолютный путь. LIBID публикации нужен для адресации обложки
-- внешнего каталога по имени <LIBID>.<ext>.
ALTER TABLE libraries ADD COLUMN covers_path TEXT NOT NULL DEFAULT '';
ALTER TABLE publications ADD COLUMN libid TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE libraries DROP COLUMN covers_path;
ALTER TABLE publications DROP COLUMN libid;
