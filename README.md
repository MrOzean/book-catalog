# Book Catalog

Self-hosted сервер книг и комиксов: Go API, Angular UI, SQLite и встраиваемый поиск. Целевая архитектура описана в [ARCHITECTURE.md](ARCHITECTURE.md).

## Структура

```text
.
├── cmd/book-catalog/    # точка входа Go-приложения
├── internal/
│   ├── catalog/         # домен каталога: библиотеки, публикации, импорт
│   │   ├── importing/   # folder scanner и сценарии импорта
│   │   └── sqlite/      # SQLite-реализация репозитория catalog
│   ├── archives/        # ZIP/7z/RAR и одиночные compressed streams
│   ├── config/          # конфигурация из переменных окружения
│   ├── httpserver/      # HTTP API и middleware
│   ├── jobs/            # фоновые задачи долгих операций: импорт, удаление, реиндекс
│   └── storage/         # lifecycle SQLite, пулы и embedded-миграции
│       ├── migrations/  # SQL-миграции catalog/users
│       └── sqlite/      # pure-Go SQLite: writer/readers
└── web/                 # Angular standalone application
```

Go-пакеты развиваются по доменным возможностям (`catalog`, `sources`, `reading`, `sync`), а не по универсальным слоям вроде `models` и `utils`. Пакет `pkg/` не нужен: публичной Go-библиотеки проект сейчас не предоставляет.

## Требования

- Go 1.27+
- Node.js 26+
- npm 11+

## Установленные зависимости

### Backend

| Пакет | Версия | Назначение |
|---|---|---|
| `modernc.org/sqlite` | `1.62.0` | Pure-Go SQLite с FTS5, без обязательного CGO |
| `github.com/blevesearch/bleve/v2` | `2.6.3` | Встраиваемый полнотекстовый поиск и русский анализатор |
| `github.com/pressly/goose/v3` | `3.30.1` | Версионирование и применение SQL-миграций |
| `github.com/maypok86/otter` | `1.2.4` | In-memory cache с лимитами и стоимостью записей |
| `golang.org/x/sync/singleflight` | `0.25.0` | Объединение параллельной одинаковой фоновой работы |
| `github.com/google/uuid` | `1.6.0` | Стабильные внешние идентификаторы сущностей |
| `github.com/swaggo/swag` | `1.16.6` | Генерация OpenAPI/Swagger из аннотаций Go |
| `github.com/swaggo/http-swagger/v2` | `2.0.2` | Встроенный Swagger UI для `net/http` |
| `golang.org/x/net` | `0.63.0` | Поддержка declared encoding в XML |
| `github.com/bodgit/sevenzip` | `1.6.5` | Pure-Go чтение 7z, включая PPMd внутри 7z |
| `github.com/nwaples/rardecode/v2` | `2.4.6` | Pure-Go чтение RAR/CBR |
| `github.com/ulikunitz/xz` | `0.5.17` | Pure-Go чтение xz streams |

ORM и Redis не используются. Доступ к SQLite будет через `database/sql`; Bleve собирается без build tag `vectors`.

### Frontend

| Пакет | Версия | Назначение |
|---|---|---|
| `@signaldb/core` | `2.0.2` | Local-first коллекции и реактивное состояние |
| `@signaldb/angular` | `2.0.0` | Интеграция SignalDB с Angular Signals |
| `@signaldb/indexeddb` | `2.0.0` | Постоянные метаданные и outbox |
| `@signaldb/opfs` | `2.0.0` | Персистентность коллекций SignalDB в OPFS |
| `@signaldb/sync` | `2.0.0` | Pull/push синхронизация |
| `@angular/service-worker` | `22.2.6` | Кэширование application shell для offline-режима |
| `foliate-js` | `1.0.1` | Браузерный engine для электронных книг |
| `pdfjs-dist` | `6.5.438` | Отображение PDF через PDF.js |
| `openapi-typescript-codegen` | `0.31.0` | Генерация Angular API-клиента из Swagger/OpenAPI без Java |

Backend SQLite и Bleve уже подключены к lifecycle приложения. Кэши, читалки и frontend offline/adapters пока не подключены; они будут доступны через собственные интерфейсы приложения, а не напрямую из HTTP handlers и компонентов. Большие книги и комиксы будет записывать в OPFS отдельный DownloadManager, а не SignalDB-коллекции.

### Идентификаторы

Идентификаторы сущностей генерируются как **UUIDv7** через `uuid.NewV7()` и являются единственными первичными ключами. В SQLite они хранятся как `BLOB(16)`, таблицы создаются `WITHOUT ROWID`; отдельные integer rowid и дублирующий текстовый UUID не используются. JSON API отдаёт UUID в обычном строковом виде, а внутренние связи между сущностями выполняются через те же UUID.

## Запуск backend

```shell
go run ./cmd/book-catalog
```

По умолчанию сервер слушает только `127.0.0.1:8080`.

Проверка:

```shell
curl http://127.0.0.1:8080/api/v1/health
```

Конфигурация через окружение:

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `BOOKCATALOG_HTTP_HOST` | `127.0.0.1` | Адрес прослушивания |
| `BOOKCATALOG_HTTP_PORT` | `8080` | HTTP-порт |
| `BOOKCATALOG_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `BOOKCATALOG_DATA_DIR` | `data` | Каталог `catalog.sqlite` и `users.sqlite` |
| `BOOKCATALOG_CACHE_DIR` | `cache` | Каталог обложек, prepared books и временных файлов |
| `BOOKCATALOG_DB_READERS` | `8` | Максимум reader-подключений на SQLite-файл |
| `BOOKCATALOG_SHUTDOWN_TIMEOUT` | `10s` | Лимит graceful shutdown |
| `BOOKCATALOG_DISABLE_EXTERNAL_ARCHIVERS` | — | Если `1`, отключает external 7z fallback для ZIP/PPMd |

При запуске применяются embedded-миграции catalog. Для SQLite включаются WAL, `synchronous=NORMAL`, `foreign_keys=1` и `busy_timeout=5000`; writer ограничен одним подключением, readers используют отдельный пул.

### Archive adapters

Пакет `internal/archives` определяет формат по magic bytes и даёт единый доступ к записям:

- ZIP Store/Deflate — стандартный Go;
- 7z — `bodgit/sevenzip`, включая PPMd внутри 7z;
- RAR/CBR — `rardecode`;
- gzip/bzip2/xz — одиночные compressed streams.

ZIP/PPMd (method 98, PPMd I1) пока открывается через optional external `7z`, если он есть в `PATH`. Это fallback: при отсутствии внешнего archiver метод явно возвращает `ErrUnsupportedCompression`. В отличие от PPMdH/H7Z внутри 7z, ZIP method 98 — это другой вариант PPMd; pure-Go decoder для него будет добавлен позже. Отключить external fallback можно через `BOOKCATALOG_DISABLE_EXTERNAL_ARCHIVERS=1`.

### Swagger / OpenAPI

После запуска backend:

- Swagger UI: `http://127.0.0.1:8080/swagger/`;
- OpenAPI JSON: `http://127.0.0.1:8080/api/v1/openapi.json`.

Спецификация генерируется из аннотаций рядом с Go handlers:

```shell
go generate ./cmd/book-catalog
```

Результат фиксируется в `docs/`:

- `docs/docs.go` — embedded spec для Go;
- `docs/swagger.json`;
- `docs/swagger.yaml`.

Сгенерированный `docs/swagger.json` можно использовать для генерации TypeScript API-клиента Angular или передачи контракта внешним системам.

Angular client создаётся автоматически перед production build:

```shell
cd web
npm run api:generate
```

Результат генерируется в `web/src/app/api/generated/` и не коммитится. Для генерации используется Angular HTTP client, поэтому типы и services напрямую совместимы с текущим приложением.

### API источников библиотек

Список источников:

```http
GET /api/v1/libraries
```

Folder-источник для FB2/EPUB:

```http
POST /api/v1/libraries
Content-Type: application/json

{
  "name": "Own books",
  "kind": "books",
  "sourceType": "folder",
  "rootPath": "F:\\library\\own"
}
```

INPX-источник:

```json
{
  "name": "Flibusta",
  "kind": "books",
  "sourceType": "inpx",
  "rootPath": "F:\\library\\flibusta",
  "catalogPath": "F:\\library\\flibusta\\flibusta.inpx"
}
```

Комиксный источник:

```json
{
  "name": "Comics",
  "kind": "comics",
  "sourceType": "folder",
  "rootPath": "F:\\library\\comics",
  "parserProfile": "comic"
}
```

`parserProfile`: `manga`, `comic` или `comic_vine`.

### Импорт библиотеки

Импорт выполняется JSON-телом, чтобы не смешивать параметры операции с иерархией ресурсов:

```http
POST /api/v1/libraries/import
Content-Type: application/json

{
  "libraryId": "01a1ed29-5063-7c52-a713-92ee831aa040",
  "options": {
    "formats": ["fb2", "epub"],
    "includeSubdirectories": true
  }
}
```

Настройки можно опустить — по умолчанию сканируются `fb2` и `epub` рекурсивно. Символические ссылки не следуются. Для folder-источника `sourceItemKey` равен относительному пути; повторный импорт сохраняет UUID публикации и файла, а исчезнувшие файлы исключаются из активного поколения.

Импорт — долгая операция (минуты на больших каталогах), поэтому endpoint не ждёт её завершения: ответ всегда `202 Accepted` с созданной фоновой задачей, а результат читается через [фоновые задачи](#фоновые-задачи):

```json
{
  "id": "01a1f335-858c-7870-8fb3-e3aa1dda55a1",
  "kind": "library.import",
  "status": "queued",
  "libraryId": "01a1ed29-5063-7c52-a713-92ee831aa040",
  "createdAt": "2026-11-19T09:48:53Z"
}
```

После `succeeded` в `result` лежит итог импорта: `generation`, `importedCount`, `issueCount` и `skippedCount` — количество ошибок сканирования/разбора, которые не прервали весь импорт, и намеренно пропущенных записей (удалённые `DEL=1`, фильтр форматов; заполняется INPX-импортом). При ошибке задача переходит в `failed`, а текст ошибки — в `error`.

Для INPX-источника разбирается `.inpx`-каталог (ZIP-контейнер с `.inp`-файлами): поддерживаются `structure.info` и автоопределение структуры по числу полей (Flibusta 17 полей, LibRusEc 16 полей, старый MyHomeLib 14 полей), кодировки UTF-8 (с BOM) и CP1251, признак удаления `DEL`, разделители `:`. Книжные архивы при импорте не открываются: корень библиотеки индексируется по именам `.7z`/`.zip`, а в локатор файла сохраняются `archivePath`, `innerPath`, `insno` и `containerKind`. Записи, ссылающиеся на отсутствующий архив, импортируются с `availability="missing"` и попадают в отчёт как `archive_missing`.

Живой прогресс длительного импорта (счётчики растут по мере разбора):

```http
GET /api/v1/libraries/import/status
GET /api/v1/libraries/import/status?libraryId=<uuid>
```

Возвращает последнее состояние импорта по каждой библиотеке: `status` (`staging` — идёт, `published` — успех, `failed` — ошибка), `startedAt`/`finishedAt`, `importedCount`, `skippedCount`, `issueCount`, `error`. Состояние в памяти процесса; персистентная история — в `GET /api/v1/libraries/generations`.

### Скачивание файла

UI (DownloadManager/OPFS) скачивает книгу по файловому локатору из карточки публикации:

```http
GET /api/v1/publications/file?fileId=<publication.file.id>&format=fb2
```

`format` опционален; при указании должен совпадать с форматом файла. Для folder-источника ответ идёт через `http.ServeContent` с поддержкой HTTP Range; для записей внутри архивов (INPX) — потоковая отдача всего файла без Range. Файл из отсутствующего архива отдаётся со статусом `410 Gone`, неизвестный `fileId` — `404`.

### История импортов

```http
GET /api/v1/libraries/generations
GET /api/v1/libraries/generations?libraryId=...
```

Параметр `libraryId` опционален. Список возвращается от последних generation к первым и содержит `id`, `revision`, `status`, `startedAt`, `finishedAt` и `error`.

### Очистка и удаление

Очистить старые данные библиотеки, сохранив активный каталог:

```http
POST /api/v1/libraries/cleanup
Content-Type: application/json

{
  "libraryId": "..."
}
```

Очистка выполняется фоновой задачей (`202 Accepted`, см. [Фоновые задачи](#фоновые-задачи)); после `succeeded` в `result` возвращается количество удалённых публикаций, файлов, поколений, ошибок и неиспользуемых авторов.

Удалить неактивные и уже неиспользуемые generations:

```http
POST /api/v1/libraries/generations/cleanup
Content-Type: application/json

{
  "libraryId": "..."
}
```

Удалить scan issues по фильтру:

```http
POST /api/v1/libraries/issues/cleanup
Content-Type: application/json

{
  "libraryId": "..."
}
```

или:

```json
{
  "generationId": "..."
}
```

Полностью удалить библиотеку и её catalog-данные можно только при явном совпадении `confirm` с текущим именем этой библиотеки:

```http
POST /api/v1/libraries/delete
Content-Type: application/json

{
  "libraryId": "...",
  "confirm": "Имя удаляемой библиотеки"
}
```

Существование библиотеки и совпадение `confirm` проверяются синхронно (`404`/`400`), само удаление и синхронизация поискового индекса идут фоновой задачей (`202 Accepted`), результат — `{"deleted": true}` в `result` задачи.

### Фоновые задачи

Импорт, удаление и очистка библиотек, перестроение поискового индекса — фоновые задачи. Endpoint'ы этих операций сразу возвращают `202 Accepted` с задачей и не держат HTTP-соединение минутами:

```json
{
  "id": "01a1f335-858c-7870-8fb3-e3aa1dda55a1",
  "kind": "library.import",
  "status": "running",
  "libraryId": "01a1ed29-5063-7c52-a713-92ee831aa040",
  "createdAt": "2026-11-19T09:48:53Z",
  "startedAt": "2026-11-19T09:48:53Z"
}
```

`status`: `queued` → `running` → `succeeded` | `failed` | `canceled`. У завершённых задач заполнен `finishedAt`; у `failed` — текст в `error`; у `succeeded` — итог операции в `result`. Состояние задач живёт в памяти процесса (история импортов переживает перезапуск в `import_generations`), хранятся последние ~100 завершённых задач.

Список и статус задач:

```http
GET /api/v1/jobs
GET /api/v1/jobs?kind=library.import&status=running&libraryId=...&limit=20
GET /api/v1/jobs/status?jobId=01a1f335-858c-7870-8fb3-e3aa1dda55a1
```

Отмена выполняющейся задачи:

```http
POST /api/v1/jobs/cancel
Content-Type: application/json

{
  "jobId": "01a1f335-858c-7870-8fb3-e3aa1dda55a1"
}
```

Повторный запуск той же операции по библиотеке, пока предыдущая активна, и запуск операций над поисковым индексом параллельно друг другу отклоняются `409 Conflict`: поисковый движок обслуживает одну синхронизацию за раз. Живой прогресс импорта (счётчики по записям) дополнительно доступен в `GET /api/v1/libraries/import/status`.

### Ошибки импорта

```http
GET /api/v1/libraries/issues
GET /api/v1/libraries/issues?libraryId=...
GET /api/v1/libraries/issues?generationId=...
```

Параметры `libraryId` и `generationId` опциональны. Поддерживаются `page` и `pageSize`.

Сейчас фиксируются коды:

- `file_read_error` — ошибка доступа к файлу во время обхода;
- `file_info_error` — не удалось получить размер/mtime файла;
- `metadata_parse_error` — FB2/EPUB не удалось разобрать; публикация в этом случае получает fallback-название из имени файла;
- `archive_missing` — запись INPX ссылается на архив, отсутствующий под корнем библиотеки; запись импортирована с `availability="missing"`;
- `inpx_parse_error` — повреждённая или не соответствующая структуре строка `.inp`;
- `duplicate_record` — повтор ключа `LIBID` внутри одной коллекции (шум метаданных; импортируется первая запись).

### Фоновое обслуживание SQLite

Сервис обслуживания работает внутри процесса по расписанию, ручной запуск не нужен. Периодически выполняет:

1. `PRAGMA wal_checkpoint(TRUNCATE)` — переносит накопленный WAL в основной файл и усекает его;
2. `PRAGMA optimize` — обновляет статистику планировщика для таблиц, заметно изменившихся с прошлого анализа.

Первый прогон выполняется синхронно при старте — это чекпоинтит WAL, оставшийся после некорректного завершения. Настройки — через env:

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `BOOKCATALOG_MAINTENANCE_ENABLED` | `true` | Включение/выключение обслуживания |
| `BOOKCATALOG_MAINTENANCE_INTERVAL` | `1h` | Периодичность цикла |

Проверка, что сервис жив:

```http
GET /api/v1/maintenance/status
```

```json
{
  "enabled": true,
  "interval": "1h0m0s",
  "startedAt": "...",
  "runCount": 12,
  "lastRunAt": "...",
  "lastDurationMs": 1540,
  "lastError": "",
  "nextRunAt": "..."
}
```

Непустой `lastError` или отсутствие роста `runCount`/`lastRunAt` — сигнал разбираться.

### Статистика библиотеки

```http
GET /api/v1/libraries/stats?libraryId=<uuid>
```

Тяжёлые агрегаты по требованию (без кэша; запросы выполняются параллельно по пулу readers, на больших библиотеках занимает единицы секунд):

```json
{
  "libraryId": "...",
  "publications": 664208,
  "availableFiles": 664000,
  "missingFiles": 208,
  "authors": 210543,
  "series": 45012,
  "issues": 17097,
  "formats": [{"name": "fb2", "count": 600000}, {"name": "epub", "count": 64208}],
  "languages": [{"name": "ru", "count": 640000}],
  "genres": [{"name": "sf", "count": 120000}],
  "lastImport": {"id": "...", "revision": 3, "status": "published", "skippedCount": 24551, "startedAt": "..."}
}
```

- `publications` — записи активного поколения;
- `availableFiles` / `missingFiles` — файлы по `availability` (ссылки на отсутствующие архивы);
- `authors` / `series` — уникальные авторы и серии в активном поколении;
- `formats` / `languages` — полное распределение;
- `genres` — топ-100 жанров по частоте;
- `lastImport.skippedCount` — пропущенные записи последнего импорта (DEL=1, фильтр форматов), персистентно хранится в `import_generations`.

### Публикации библиотеки

Базовый запрос:

```http
GET /api/v1/libraries/publications?libraryId=01a1ed29-5063-7c52-a713-92ee831aa040
```

Параметры:

| Параметр | По умолчанию | Назначение |
|---|---|---|
| `libraryId` | нет | Фильтр по UUID библиотеки; без него возвращаются публикации всех библиотек |
| `page` | `1` | Номер страницы для постраничного UI |
| `pageSize` | `50` | Размер страницы, максимум `200` |
| `cursor` | нет | Режим бесконечного скролла; нельзя сочетать с `page` |
| `query` | нет | Простой поиск по названию и пути |
| `format` | нет | Фильтр формата: `fb2`, `epub` |
| `sort` | `id` | `id`, `title` или `createdAt` |
| `order` | `asc` | `asc` или `desc` |

Пример нумерованных страниц:

```http
GET /api/v1/libraries/publications?libraryId=...&page=2&pageSize=50&sort=id&order=asc
```

Пример бесконечного скролла:

```http
GET /api/v1/libraries/publications?libraryId=...&pageSize=50
GET /api/v1/libraries/publications?libraryId=...&pageSize=50&cursor=<nextCursor>
```

Ответ:

```json
{
  "items": [],
  "page": 2,
  "pageSize": 50,
  "hasMore": true,
  "nextCursor": "..."
}
```

Для `cursor`-режима поле `page` опускается. При смене `query`, `format`, `sort` или `order` текущий курсор нужно сбрасывать. Курсор несовместим с изменёнными параметрами и возвращает `400`.

### Полнотекстовый поиск

Bleve возвращает ID подходящих публикаций, карточки загружаются из SQLite:

```http
GET /api/v1/search/publications?query=Хорус
GET /api/v1/search/publications?query=Horus&libraryId=...&format=epub&language=en&page=1&pageSize=50
```

`query` выполняется через Bleve по названию, авторам, серии, жанрам и ключевым словам. Дополнительные необязательные фильтры:

| Параметр | Назначение |
|---|---|
| `author` | точный автор |
| `series` | точная серия |
| `genre` | жанр |
| `keyword` | ключевое слово |
| `isbn` | нормализованный ISBN |
| `year` | год издания |
| `rating` | точная оценка `0–10` |
| `ratingMin` | минимальная оценка `0–10` |
| `format` | тип файла: `fb2`, `epub` |
| `language` | язык метаданных |
| `hideDuplicates` | скрыть дубликаты: `true`/`false`, по умолчанию `false` |

Дедупликация (`hideDuplicates=true`) сворачивает копии одной книги в одну запись. Группа дубликатов определяется стабильным ключом из нормализованного названия (Unicode NFKC, нижний регистр, схлопывание пробелов), нормализованного языка (`rus` и `ru` — одинаковые) и полного состава авторов без учёта порядка. Библиотека, серия, год, ISBN, рейтинг, жанры, формат и доступность файла на ключ не влияют. Из группы возвращается первая доступная копия (`availability=available`) в текущем порядке сортировки; если доступных копий нет — первая найденная. Все текстовые условия и фильтры (`author`, `format`, `language`, `availability` и прочие) применяются до группировки: например, `availability=missing` вернёт первую подходящую missing-копию. Группировка выполняется до пагинации, поэтому страницы остаются полными, без повторов между страницами, с корректным `hasMore`.

Ключ дубликата хранится в поисковом индексе, поэтому после обновления сервера нужно один раз полностью пересоздать индекс:

```http
POST /api/v1/search/reindex
Content-Type: application/json

{}
```

Запрос `hideDuplicates=true` к индексу старой схемы возвращает `409` с указанием выполнить полный reindex. Обычный поиск (без флага) на старом индексе продолжает работать без перестроения. Параметр доступен только на поисковом endpoint `/api/v1/search/publications`; `/api/v1/libraries/publications` его не принимает, формат ответа не меняется — группы, списки копий и дополнительные поля не добавляются.

Для assisted search в UI есть справочник значений фильтров:

```http
GET /api/v1/search/filters?field=authors&query=Дэн&libraryId=...&limit=20
GET /api/v1/search/filters?field=series&query=Horus
GET /api/v1/search/filters?field=genres&query=sf
GET /api/v1/search/filters?field=keywords&query=heresy
GET /api/v1/search/filters?field=languages
GET /api/v1/search/filters?field=formats
```

Ответ:

```json
{
  "items": ["Дэн Абнетт", "Грэм Макнилл"]
}
```

Значения подсказок читаются из Bleve из raw/display keyword-полей; `DISTINCT` по миллиону публикаций в SQLite не выполняется.

Язык текста выбирается по метаданным книги:

- `ru` — русский analyzer;
- `en` — английский;
- `de` — немецкий;
- `es` — испанский;
- `zh`, `ko`, `ja` — CJK analyzer;
- `uk`, `be`, `kk` и прочие без отдельного analyzer в Bleve — standard Unicode analyzer без неправильного русского стемминга;
- пустой/неизвестный язык — standard analyzer.

Импорт автоматически синхронизирует индекс библиотеки. Ручное перестроение:

```http
POST /api/v1/search/reindex
Content-Type: application/json

{}
```

Reindex — фоновая задача: endpoint возвращает `202 Accepted` с задачей, а число перестроенных библиотек появляется в её `result` как `reindexedLibraries`. Пока идёт импорт или другая задача на индекс, повторный reindex отклоняется `409`.

Без `libraryId` индекс полностью пересоздаётся: старый Bleve-индекс закрывается и удаляется, создаётся с нуля с актуальной схемой, после чего последовательно индексируются все библиотеки. Это требуется при смене схемы индекса (например, для `hideDuplicates`) и может занять заметное время. С `libraryId` выполняется инкрементальная синхронизация одной библиотеки: её документы удаляются и переиндексируются, остальные библиотеки не трогаются:

```json
{
  "libraryId": "..."
}
```

## Запуск Angular

```shell
cd web
npm install
npm start
```

Откройте `http://localhost:4200`. Dev-server проксирует `/api` и `/healthz` на Go backend, поэтому CORS в development не требуется.

## Проверки

```shell
go test ./...
go vet ./...

cd web
npm test -- --watch=false
npm run build
```

## Ближайшие шаги

1. Сделать страницу списка источников и первую страницу каталога в Angular.
2. Подключить production-сборку Angular через `go:embed` и multi-stage Dockerfile.
3. Заменить page/pageSize поиска на SearchAfter/cursor для глубоких выдач.
