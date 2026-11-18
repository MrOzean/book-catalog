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

Ответ импорта содержит `issueCount` — количество ошибок сканирования/разбора, которые не прервали весь импорт.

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

Ответ возвращает количество удалённых публикаций, файлов, поколений, ошибок и неиспользуемых авторов.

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
- `metadata_parse_error` — FB2/EPUB не удалось разобрать; публикация в этом случае получает fallback-название из имени файла.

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

или для одной библиотеки:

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
