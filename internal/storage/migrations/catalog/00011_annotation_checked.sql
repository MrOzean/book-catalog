-- +goose Up
-- Признак «аннотация уже извлекалась»: отличает «аннотации в файле нет»
-- от «ещё не смотрели». Импорт folder-источников разбирает метаданные
-- файла и ставит 1 сразу; записи INPX приходят без аннотации (0) — их
-- догоняет фоновая задача library.annotations, разбирая файлы из архивов.
-- Без флага задача перечитывала бы книги без аннотаций при каждом прогоне.
ALTER TABLE publications ADD COLUMN annotation_checked INTEGER NOT NULL DEFAULT 0
    CHECK (annotation_checked IN (0, 1));

-- Непустая аннотация могла появиться только из разбора метаданных —
-- такие записи повторно проверять не нужно.
UPDATE publications SET annotation_checked = 1 WHERE annotation != '';

-- +goose Down
ALTER TABLE publications DROP COLUMN annotation_checked;
