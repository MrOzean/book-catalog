-- +goose Up
-- HLC (Hybrid Logical Clock) для LWW-разрешения конфликтов M3.
-- Строка фиксированной ширины: физическая часть (unix nanos), логический
-- счётчик и deviceId; лексикографический порядок совпадает с порядком меток.
-- updated_at остаётся для отображения, истории и keyset-пагинации.
ALTER TABLE reading_progress ADD COLUMN hlc TEXT NOT NULL DEFAULT '';
ALTER TABLE reading_status ADD COLUMN hlc TEXT NOT NULL DEFAULT '';
ALTER TABLE reading_annotations ADD COLUMN hlc TEXT NOT NULL DEFAULT '';

-- Backfill существующих строк: физическая часть из updated_at, счётчик 0,
-- устройство из device_id.
UPDATE reading_progress
SET hlc = printf('%020d:000000000:%s', updated_at, device_id)
WHERE hlc = '';

UPDATE reading_status
SET hlc = printf('%020d:000000000:%s', updated_at, device_id)
WHERE hlc = '';

UPDATE reading_annotations
SET hlc = printf('%020d:000000000:%s', updated_at, device_id)
WHERE hlc = '';

-- +goose Down
-- SQLite не поддерживает DROP COLUMN в старых версиях; столбцы безвредны.
