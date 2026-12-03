-- +goose Up
-- Личные данные чтения (M2): прогресс, статусы, история-сессии и проекция
-- «прочитано». user_id НЕ ссылается FK на users: в open mode прогресс пишется
-- под синтетического пользователя с Nil UUID, которого нет в таблице users.
-- Строки удалённых пользователей остаются сиротами и вычищаются отдельной
-- задачей (вместе с reconciler'ом по content_hash).
--
-- publication_id/file_id — идентификаторы catalog.sqlite: FK между базами
-- невозможен, стабильность обеспечивается upsert'ами импорта по естественным
-- ключам. content_hash (xxh64 содержимого файла) — второй слой идентичности:
-- по нему фоновый reconciler перепривязывает строки, осиротевшие после
-- переименования файла или пересоздания библиотеки.
--
-- Время хранится INTEGER (unix nanoseconds), а не TEXT RFC3339Nano как в
-- остальных таблицах: LWW-сравнения и keyset-пагинация требуют корректного
-- порядка, а текстовый формат с переменной дробной частью лексикографически
-- не монотонен.

-- Прогресс чтения: одна строка на (пользователь, файл). locator — JSON
-- ReaderLocator ({"type":"cfi","cfi":...}; задел под "page" для PDF/CBZ).
-- version инкрементируется каждой принятой записью — base version для
-- cursor-sync M3. Конфликт решается LWW по updated_at с tie-break по
-- device_id; max(fraction) намеренно НЕ используется: возврат назад по
-- книге легален.
CREATE TABLE reading_progress (
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    file_id BLOB(16) NOT NULL CHECK (length(file_id) = 16),
    publication_id BLOB(16) NOT NULL CHECK (length(publication_id) = 16),
    format TEXT NOT NULL DEFAULT '',
    locator TEXT NOT NULL DEFAULT '',
    fraction REAL NOT NULL DEFAULT 0 CHECK (fraction >= 0 AND fraction <= 1),
    version INTEGER NOT NULL DEFAULT 1,
    content_hash TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL,
    device_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, file_id)
) WITHOUT ROWID;

-- «Продолжить чтение»: последние позиции пользователя.
CREATE INDEX reading_progress_updated_idx ON reading_progress (user_id, updated_at DESC);
-- Все позиции публикации (разные форматы/файлы) и пересчёт read_marks.
CREATE INDEX reading_progress_publication_idx ON reading_progress (user_id, publication_id);

-- Статус чтения на публикацию. Отсутствие строки = «статус не задан»,
-- поэтому статус 'none' строкой не хранится (значение API, удаляющее строку).
CREATE TABLE reading_status (
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    publication_id BLOB(16) NOT NULL CHECK (length(publication_id) = 16),
    status TEXT NOT NULL CHECK (status IN ('want', 'reading', 'done')),
    content_hash TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL,
    device_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, publication_id)
) WITHOUT ROWID;

-- Полки «Читаю»/«Хочу прочитать»/«Прочитано» с keyset-пагинацией.
CREATE INDEX reading_status_shelf_idx ON reading_status (user_id, status, updated_at DESC);

-- История чтения: одна строка = сессия чтения (коалесценция записей прогресса
-- по окну BOOKCATALOG_READING_SESSION_GAP), а не каждый поворот страницы.
-- id — UUIDv7: время-упорядочен, служит keyset-курсором истории и стабильным
-- идентификатором события для sync-журнала M3.
CREATE TABLE reading_events (
    id BLOB(16) PRIMARY KEY CHECK (length(id) = 16),
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    file_id BLOB(16) NOT NULL CHECK (length(file_id) = 16),
    publication_id BLOB(16) NOT NULL CHECK (length(publication_id) = 16),
    started_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    start_fraction REAL NOT NULL DEFAULT 0,
    end_fraction REAL NOT NULL DEFAULT 0,
    device_id TEXT NOT NULL DEFAULT ''
) WITHOUT ROWID;

CREATE INDEX reading_events_user_idx ON reading_events (user_id, id DESC);
-- Коалесценция: поиск последней сессии (пользователь, файл, устройство).
CREATE INDEX reading_events_session_idx ON reading_events (user_id, file_id, device_id, id DESC);

-- Материализованная проекция «прочитано» (status='done' ИЛИ fraction >=
-- порога по любому файлу публикации). Пересчитывается точечно в транзакции
-- записи прогресса/статуса. Источник истины для фильтра поиска hideRead:
-- Bleve-документы декорируются из этой таблицы при sync/reindex и поэтому
-- переживают полное пересоздание индекса.
CREATE TABLE read_marks (
    user_id BLOB(16) NOT NULL CHECK (length(user_id) = 16),
    publication_id BLOB(16) NOT NULL CHECK (length(publication_id) = 16),
    content_hash TEXT NOT NULL DEFAULT '',
    marked_at INTEGER NOT NULL,
    device_id TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (user_id, publication_id)
) WITHOUT ROWID;

-- Декорация поисковых документов при индексации страницы публикаций.
CREATE INDEX read_marks_publication_idx ON read_marks (publication_id);

-- +goose Down
DROP TABLE IF EXISTS read_marks;
DROP TABLE IF EXISTS reading_events;
DROP TABLE IF EXISTS reading_status;
DROP TABLE IF EXISTS reading_progress;
