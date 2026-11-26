-- +goose Up
-- Частичные индексы дефолтного browse-режима в скоупе одной библиотеки
-- (availability=available + libraryId, опционально format): ведущая колонка
-- library_id, дальше — формат (для комбинации с фильтром формата) и порядок
-- сортировки. Без них типичный запрос UI с выбранной библиотекой уходил
-- в Bleve (~секунда полного обхода совпадений на страницу, см.
-- docs/bleve-browse-performance.md и индексы 00006 для глобального режима).
CREATE INDEX publications_library_available_title_idx
    ON publications (library_id, sort_title, id)
    WHERE deleted = 0 AND available_format != '';

CREATE INDEX publications_library_available_created_idx
    ON publications (library_id, created_at, id)
    WHERE deleted = 0 AND available_format != '';

CREATE INDEX publications_library_available_id_idx
    ON publications (library_id, id)
    WHERE deleted = 0 AND available_format != '';

-- Комбинация с фильтром формата: ведущие колонки library_id+available_format
-- сужают скан до одной библиотеки и формата, дальше — порядок сортировки.
CREATE INDEX publications_library_available_format_title_idx
    ON publications (library_id, available_format, sort_title, id)
    WHERE deleted = 0 AND available_format != '';

CREATE INDEX publications_library_available_format_created_idx
    ON publications (library_id, available_format, created_at, id)
    WHERE deleted = 0 AND available_format != '';

CREATE INDEX publications_library_available_format_id_idx
    ON publications (library_id, available_format, id)
    WHERE deleted = 0 AND available_format != '';

-- +goose Down
DROP INDEX IF EXISTS publications_library_available_format_id_idx;
DROP INDEX IF EXISTS publications_library_available_format_created_idx;
DROP INDEX IF EXISTS publications_library_available_format_title_idx;
DROP INDEX IF EXISTS publications_library_available_id_idx;
DROP INDEX IF EXISTS publications_library_available_created_idx;
DROP INDEX IF EXISTS publications_library_available_title_idx;
