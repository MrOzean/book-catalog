# Технический справочник Book Catalog

Здесь собраны подробности установки из исходников, конфигурации, HTTP API и эксплуатации. Краткое введение находится в [README](../README.md), пользовательское руководство по релизам, обновлению, откату, HTTPS и backup — в [docs/deployment.md](deployment.md), планы развития — в [ROADMAP](../ROADMAP.md), целевая архитектура — в [ARCHITECTURE](../ARCHITECTURE.md).

Все команды и пути к исходникам ниже предполагают запуск из корня репозитория.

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
│   ├── content/         # файловый слой: открытие книг по локатору
│   ├── covers/          # извлечение и дисковый кэш обложек
│   ├── bookimages/      # внешние иллюстрации FLibrary (images/covers, packed EPUB)
│   ├── httpserver/      # HTTP API, middleware, аутентификация
│   ├── jobs/            # фоновые задачи долгих операций: импорт, удаление, реиндекс
│   ├── oidc/            # вход через внешних OIDC-провайдеров (PKCE, JWKS)
│   ├── users/           # пользователи, Argon2id-пароли, долгоживущие сессии
│   ├── webui/           # embedded Angular build, static files и SPA fallback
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
| `github.com/zitadel/oidc/v3` | `3.52.0` | OIDC-клиент (RP): discovery, JWKS с ротацией ключей, PKCE, валидация токенов |
| `github.com/swaggo/http-swagger/v2` | `2.0.2` | Встроенный Swagger UI для `net/http` |
| `golang.org/x/net` | `0.63.0` | Поддержка declared encoding в XML |
| `github.com/bodgit/sevenzip` | `1.6.5` | Pure-Go чтение 7z, включая PPMd внутри 7z |
| `github.com/nwaples/rardecode/v2` | `2.4.6` | Pure-Go чтение RAR/CBR |
| `github.com/ulikunitz/xz` | `0.5.17` | Pure-Go чтение xz streams |
| `golang.org/x/crypto` | `0.59.0` | Argon2id-хэширование паролей |
| `golang.org/x/sync/singleflight` | `0.25.0` | Объединение параллельного извлечения обложек |

ORM не используются, доступ к SQLite через `database/sql`; Bleve собирается без build tag `vectors`.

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

Backend SQLite и Bleve уже подключены к lifecycle приложения, как и кэш обложек с аутентификацией (пользователи, сессии, OIDC). Читалки и frontend offline/adapters пока не подключены; они будут доступны через собственные интерфейсы приложения, а не напрямую из HTTP handlers и компонентов.


## Запуск backend

```shell
go run ./cmd/book-catalog
```

По умолчанию сервер слушает только `127.0.0.1:8080`. Тот же процесс раздаёт встроенный Angular UI на `http://127.0.0.1:8080/`, API, healthchecks и Swagger.

Проверка через CLI самим бинарником:

```shell
./book-catalog healthcheck
./book-catalog healthcheck -url http://127.0.0.1:8080/readyz -timeout 3s
```

Без `-url` команда обращается к `http://127.0.0.1:<BOOKCATALOG_HTTP_PORT>/healthz`; `-timeout` по умолчанию равен `5s`. Успехом считается только HTTP 200, при другом статусе, ошибке соединения или таймауте команда завершается с ненулевым кодом. `/healthz` проверяет liveness процесса, `/readyz` дополнительно пингует reader-пулы SQLite с таймаутом 2 с (writer, занятый длительным импортом, готовность не роняет — чтение при этом работает).

Проверка через HTTP:

```shell
curl http://127.0.0.1:8080/api/v1/health
```

Конфигурация через окружение:

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `BOOKCATALOG_HTTP_HOST` | `127.0.0.1` | Адрес прослушивания |
| `BOOKCATALOG_HTTP_PORT` | `8080` | HTTP-порт |
| `BOOKCATALOG_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `BOOKCATALOG_PPMD_MAX_MODEL_MEM_MB` | `128` | Лимит памяти модели PPMd на одну открытую ZIP-запись (метод 98); записи с чрезмерными параметрами отклоняются до выделения памяти |
| `BOOKCATALOG_DATA_DIR` | `data` | Каталог `catalog.sqlite` и `users.sqlite` |
| `BOOKCATALOG_CACHE_DIR` | `cache` | Каталог обложек, prepared books и временных файлов |
| `BOOKCATALOG_DB_READERS` | `8` | Максимум reader-подключений на SQLite-файл |
| `BOOKCATALOG_SHUTDOWN_TIMEOUT` | `10s` | Лимит graceful shutdown |
| `BOOKCATALOG_API_TIMEOUT` | `30s` | Дедлайн обработки JSON API-запросов: по истечении клиент получает `503` + `Retry-After` вместо бесконечного ожидания занятой базы; не ограничиваются потоковые endpoint'ы (файл, обложка, ресурс книги) и тяжёлые аналитические выборки (`libraries/stats`, `libraries/publications`); `0` отключает лимит |
| `BOOKCATALOG_EXTRACT_TIMEOUT` | `60s` | Лимит одного извлечения обложки/ресурса из книги или архива; `0` отключает лимит |
| `BOOKCATALOG_EXTRACT_MAX_PARALLEL` | `2` | Сколько извлечений обложек/ресурсов выполняется одновременно (общий лимитер); лишние запросы ждут слот, не забивая диск |
| `BOOKCATALOG_ENRICH_ARCHIVE_WORKERS` | `4` | Сколько архивов фоновая задача `library.enrich` (хэши + аннотации) распаковывает одновременно: один воркер = один архив со своим декомпрессором (LZMA/RAR/PPMd однопоточны, параллелизм — только между архивами). Прогоны enrich нескольких библиотек выполняются последовательно (Serial-группа менеджера задач). Пул отделён от интерактивного лимитера обложек. Для простых HDD стоит снизить до `2`, для RAID1/5/6 приемлимо `3-4` , для SSD/NVMe можно поднять до `6`–`8` |
| `BOOKCATALOG_BACKGROUND_MAX_CPU_PERCENT` | `25` | Потолок CPU всего процесса для тяжёлых фоновых операций, в процентах от всей мощности машины: при превышении фоновые воркеры притормаживают (замер — фактический CPU процесса через runtime/metrics, скользящее среднее). Лимит по фактическому CPU, а не по числу воркеров: на двухъядерном NAS даже один тяжёлый поток — уже половина машины. Лимитер общий для любых CPU-ёмких фоновых задач (сейчас подключён к `library.enrich`). Побочный эффект — фон уступает CPU интерактивной отдаче контента. `0` выключить лимит |
| `BOOKCATALOG_IMPORT_CHUNK_SIZE` | `5000` | Сколько записей импорта накапливается в одной транзакции staging-сессии (см. [ARCHITECTURE.md](../ARCHITECTURE.md#11-атомарные-поколения-импорта)). Меньше — чаще паузы writer; сильно меньше (сотни) — заметно медленнее импорт: «горячие» страницы индексов переписываются в WAL на каждом коммите |
| `BOOKCATALOG_SLOW_REQUEST_THRESHOLD` | `5s` | Порог Warn-логирования медленных запросов (`slow HTTP request` с методом, путём, статусом и длительностью); потоковые endpoint'ы (файл, обложка, ресурс) исключены; `0` отключает |
| `BOOKCATALOG_AUTH_MODE` | `auto` | `auto` — открыто, пока нет пользователей; `open` — всегда открыто; `required` — всегда требовать вход |
| `BOOKCATALOG_OPDS_ENABLED` | `true` | Включает OPDS 1.2 (`/opds`); `false` отдаёт 404 на всё `/opds*` |
| `BOOKCATALOG_OPDS_PASSWORD_POLICY` | `standard` | Политика именованных OPDS-паролей: `standard` (8–128 символов, не равен логину), `strict` (≥12 и ≥3 класса символов), `off` (любой непустой ≤128) |
| `BOOKCATALOG_KOSYNC_ENABLED` | `true` | Включает сервер KOSync v1 для KOReader (`/kosync`); `false` отдаёт 404 на всё `/kosync*` |
| `BOOKCATALOG_KOSYNC_PASSWORD_POLICY` | `standard` | Политика паролей устройств KOSync: `standard`, `strict`, `off` (те же уровни, что у OPDS) |
| `BOOKCATALOG_PUBLIC_URL` | — | Внешний URL сервера для абсолютных ссылок OPDS за reverse proxy, например `https://books.example.com` |
| `BOOKCATALOG_DEFAULT_LANGUAGE` | `ru` | Язык сервера и OPDS-навигации по умолчанию (`ru`/`en`), если клиент не передал поддерживаемый `Accept-Language`; неподдерживаемое значение — ошибка старта |
| `BOOKCATALOG_ADMIN_USERNAME` / `BOOKCATALOG_ADMIN_PASSWORD` | — | Bootstrap admin: создаётся при первом старте, если пользователей ещё нет |
| `BOOKCATALOG_SESSION_TTL` | `180d` | Срок жизни сессии с продлением при активности; должен переживать длительное offline-чтение |
| `BOOKCATALOG_OIDC_ISSUER` | — | Включение OIDC-входа (Authelia, Keycloak, Authentik, PocketID, etc.); URL issuer'а — **без** `/.well-known/openid-configuration` на конце (суффикс срезается автоматически с Warn-логом, но лучше сразу без него). См. «OIDC-вход» ниже про терминологию разных провайдеров |
| `BOOKCATALOG_OIDC_CLIENT_ID` / `BOOKCATALOG_OIDC_CLIENT_SECRET` | — | Клиентские настройки OIDC (обязательны с OIDC) |
| `BOOKCATALOG_OIDC_REDIRECT_URI` | — | Зарегистрированный у провайдера callback, например `http://127.0.0.1:8080/api/v1/auth/oidc/callback` |
| `BOOKCATALOG_OIDC_UI_BASE_URL` | `/` | Куда перенаправлять браузер после успешного OIDC-входа |
| `BOOKCATALOG_OIDC_SCOPES` | `openid profile email` | Пробел-разделённый список scope |
| `BOOKCATALOG_OIDC_USERNAME_CLAIM` | `preferred_username` | Claim для локального логина пользователя |
| `BOOKCATALOG_OIDC_ADMIN_CLAIM` / `BOOKCATALOG_OIDC_ADMIN_VALUE` | — | Маппинг роли admin: если у пользователя claim равен значению, выдаётся admin |

При запуске применяются embedded-миграции catalog. Для SQLite включаются WAL, `synchronous=NORMAL`, `foreign_keys=1` и `busy_timeout=5000`; writer ограничен одним подключением, readers используют отдельный пул.

### Archive adapters

Пакет `internal/archives` определяет формат по magic bytes и даёт единый доступ к записям:

- ZIP Store/Deflate — стандартный Go;
- 7z — `bodgit/sevenzip`, включая PPMd внутри 7z;
- RAR/CBR — `rardecode`;
- gzip/bzip2/xz — одиночные compressed streams.

ZIP/PPMd (method 98, PPMd I1) открывается нативным pure-Go декодером `MrOzean/go-zip-ppmd` (port Ppmd8 из 7-Zip, проверен byte-for-byte против C-реализации). Это тот же вариант PPMd, что внутри 7z-контейнера, но с другим контейнерным форматом свойств (2-байтовый блок в потоке). Память модели PPMd ограничена `BOOKCATALOG_PPMD_MAX_MODEL_MEM_MB` (по умолчанию 128 МБ) на запись: записи с чрезмерными параметрами отклоняются до выделения памяти. Неподдерживаемые случаи (restore method 2/freeze, шифрованные записи) возвращают `ErrUnsupportedCompression`.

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

Комиксный источник (сканер CBZ/CBR/CB7/ZIP/RAR/7z):

```json
{
  "name": "Comics",
  "kind": "comics",
  "sourceType": "folder",
  "rootPath": "F:\\library\\comics",
  "parserProfile": "comic"
}
```

INPX-источник с внешними обложками Traum (файлы `<LIBID>.jpg` в каталоге `covers` рядом с архивами):

```json
{
  "name": "Traum",
  "kind": "books",
  "sourceType": "inpx",
  "rootPath": "F:\\library\\traum",
  "catalogPath": "F:\\library\\traum\\traum.inpx",
  "coversPath": "covers"
}
```

`coversPath` — абсолютный путь или относительно `rootPath`; поддерживается только для книжных INPX-библиотек. Обложка ищется как `<coversPath>/<LIBID>.<jpg|jpeg|png|gif|webp>`, при отсутствии — извлекается встроенная обложка книги.

`parserProfile`: `manga`, `comic` или `comic_vine`.

### Пользователи и аутентификация

Режим по умолчанию — **open mode** (`BOOKCATALOG_AUTH_MODE=auto`): пока в системе нет ни одного пользователя, API работает без авторизации. Это удобно для домашнего NAS и разработки. Как только создан первый пользователь (bootstrap через env или OIDC-вход), весь `/api/v1` начинает требовать сессию; исключения — только health и login.

Локальный вход (Argon2id, rate limit 5 попыток/минуту):

```http
POST /api/v1/auth/login
{"login": "admin", "password": "…"}

→ {"token": "…", "expiresAt": "…", "user": {"login": "admin", "role": "admin"}}
```

Ответ устанавливает HttpOnly-куки `bookcatalog_session` и возвращает Bearer-токен для API-клиентов (KOReader, будущий sync). Дальше авторизация — заголовок `Authorization: Bearer <token>` или куки. OPDS использует собственную схему — HTTP Basic с именованными OPDS-паролями (см. «OPDS 1.2» ниже); обычный пароль аккаунта и Bearer-сессия для OPDS не подходят.

```http
GET  /api/v1/auth/me      — текущий пользователь
POST /api/v1/auth/logout  — завершить текущую сессию
```

Сессии долгоживущие: TTL `BOOKCATALOG_SESSION_TTL` (по умолчанию 180 дней) с продлением при активности, поэтому сценарий «скачал книгу и читаешь офлайн неделю» работает без повторного входа. В базе хранится SHA-256 токена; при смене пароля все сессии пользователя завершаются.

Управление пользователями (только admin):

```http
GET  /api/v1/users
POST /api/v1/users                      {"login", "password", "role": "admin|reader"}
POST /api/v1/users/password             {"userId", "password"}
POST /api/v1/users/role                 {"userId", "role"}
```

Роли: `admin` управляет источниками, импортом, индексом и пользователями; `reader` читает каталог, ищет и скачивает книги.

### OPDS 1.2

Каталог опубликован по `/opds`: корневая навигация (новинки, названия, библиотеки, авторы, серии, жанры, поиск, персональное «Моё чтение»), `/opds/new`, `/opds/titles`, `/opds/libraries`, `/opds/authors`, `/opds/series`, `/opds/genres`, `/opds/search`, персональные ленты `/opds/me` (`reading`, `statuses/{want|reading|done}`, `shelves`, `smart-lists`), фасеты формата и сортировки (`format`, `sort`) на acquisition-лентах, постоянные записи `/opds/publications/{uuid}`, обложки `/opds/publications/{uuid}/cover` и скачивание `/opds/files/{fileUuid}/{filename}` (оригиналы и подготовленный FB2 для TXT/Markdown через `?convert=fb2`). Для OPDS 1.2 используется формат Atom/OPDS 1.2 с OpenSearch (`/opds/opensearch.xml`), пагинацией `page`/`pageSize` и ссылками `next`/`previous`. Поиск `/opds/search` поддерживает `q` (базовый полнотекстовый), `title`, `author`, `contributor` и `isbn`; OpenSearch-шаблон описывает расширенные параметры `title`/`author`/`contributor`/`isbn`. Доступные файлы отдаются с `rel="http://opds-spec.org/acquisition/open-access"`. В лентах отдаются `opensearch:itemsPerPage` и, где total берётся из Bleve дёшево, `opensearch:totalResults`. Публичные ответы OPDS в open mode кэшируются (`Cache-Control: public, max-age=60`, `Vary: Authorization, Accept-Language, User-Agent`) и поддерживают `ETag`/`Last-Modified`/`304 Not Modified`. Псевдо-записи пагинации «Назад»/«Далее» в навигационных лентах авторов/серий/жанров отдаются только клиентам из UA-исключений (сейчас Thorium), остальные листают по стандартным `next`/`previous`/`first`. Навигация и названия жанров локализуются по `Accept-Language` (`ru`/`en`).

Доступ подчиняется режиму авторизации: в open mode каталог открыт, в закрытом режиме всё `/opds*` требует HTTP Basic. Для Basic используются **именованные отзываемые OPDS-пароли**, а не пароль аккаунта: пользователь создаёт их в профиле (или через API):

```http
GET  /api/v1/profile/opds-credentials          — список (id, name, createdAt, lastUsedAt)
POST /api/v1/profile/opds-credentials          {"name": "KOReader", "password": "…"}
POST /api/v1/profile/opds-credentials/delete   {"credentialId": "…"}
```

У пользователя может быть несколько паролей (по одному на клиент), в базе хранится только Argon2id-хэш. Политика задаётся `BOOKCATALOG_OPDS_PASSWORD_POLICY`, включение — `BOOKCATALOG_OPDS_ENABLED`; неудачные Basic-попытки ограничиваются rate limit'ом (5 в минуту на IP+логин). В закрытом режиме и для персональных лент ответы OPDS отдаются с `Cache-Control: private, no-store` и без ETag. Вне localhost Basic следует использовать только за HTTPS reverse proxy; за ним задайте `BOOKCATALOG_PUBLIC_URL` для корректных абсолютных ссылок в лентах.

### Сброс администратора

Если доступ к admin утрачен, не нужно править `users.sqlite` вручную — есть служебная команда бинарника:

```shell
book-catalog reset-admin -login admin -password "новый пароль"
```

Команда создаёт admin, если его нет, иначе устанавливает новый пароль и гарантирует роль `admin`; все прежние сессии этого пользователя завершаются. Путь к базам берётся из `BOOKCATALOG_DATA_DIR`, сервер при этом запускать не нужно.

### OIDC-вход

Включён заданием `BOOKCATALOG_OIDC_ISSUER`. Клиент построен на `zitadel/oidc v3`: authorization code flow с PKCE, верификация ID-токена по JWKS со скачиванием ключей при неизвестном `kid` (ротация), сверка iss/aud/exp/at_hash/nonce, допуск по времени ±1 минута. Алгоритмы подписи берутся из discovery-документа провайдера (`id_token_signing_alg_values_supported`) — работают RS256/ES256/EdDSA и т.д., а не только RS256.

#### Что такое issuer и где его взять

`BOOKCATALOG_OIDC_ISSUER` — это идентификатор провайдера (значение claim `iss` в токенах), а **не** URL discovery-документа. Терминология у провайдеров разная:

| Провайдер | Где взять issuer | Пример |
|---|---|---|
| Authentik | Provider → поле **OpenID Configuration Issuer** (в документации также «OpenID Configuration URL» без хвоста `/.well-known/...`) | `https://sso.example.com/application/o/book-catalog/` (со слэшем!) |
| Keycloak | URL realm'а | `https://sso.example.com/realms/main` |
| Authelia | Корень инсталляции | `https://auth.example.com` |
| PocketID | URL инстанса | `https://id.example.com` |

Точное значение всегда можно подсмотреть в discovery-документе (`<issuer>/.well-known/openid-configuration`, поле `issuer`) — оно сверяется строго, включая слэш на конце. Если случайно указать полный URL документа, суффикс `.well-known/openid-configuration` срезается автоматически с Warn-логом.

#### Провизионирование и привязки

Внешние идентичности хранятся в таблице `user_identities` (users.sqlite): у пользователя может быть несколько привязок `(issuer, subject)` — например, старого и нового провайдера после переезда.

- Первый вход создаёт пользователя: локальный логин берётся из `BOOKCATALOG_OIDC_USERNAME_CLAIM` (`preferred_username` по умолчанию). Если логин уже занят существующей учёткой, дубликат **не** создаётся — браузер возвращается на `/login?error=oidc_login_taken` с инструкцией: войти по паролю и привязать OIDC в профиле, либо администратор переносит привязку в `/admin/users`.
- Привязка/отвязка: self-service в профиле («Способы входа», `GET /api/v1/auth/oidc/link`, `POST /api/v1/profile/oidc/unlink`) и у администратора (`POST /api/v1/users/oidc/relink`, `POST /api/v1/users/oidc/unlink`). Отвязать последний способ входа нельзя (409).
- OIDC-only пользователь задаёт первый локальный пароль в профиле без текущего — страховка на случай недоступности/замены провайдера; администратор может установить пароль любому пользователю в `/admin/users`.
- Роль `admin` выдаётся через маппинг claim (`BOOKCATALOG_OIDC_ADMIN_CLAIM`/`_VALUE`, например группу `book-catalog-admins`) и перечитывается при каждом входе, пока маппинг настроен; без маппинга ролью управляет администратор. Повторные входы той же идентичности не создают дубликатов.

#### Отладка

`BOOKCATALOG_LOG_LEVEL=debug` включает лог `OIDC identity resolved` на каждый callback: имена всех пришедших claims, значения настроенных username/admin claim'ов и итоговые `login`/`admin`/`role_mapped`. Итог входа виден на info-уровне (`user logged in via OIDC ... role=...`).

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

Импорт пишет staging-данные чанками (`BOOKCATALOG_IMPORT_CHUNK_SIZE`, по умолчанию 500 записей на транзакцию), поэтому writer SQLite свободен всё время сканирования, а каталог остаётся видимым до активации поколения. Транзакционная модель, семантика отката и recovery прерванных импортов описаны в [ARCHITECTURE.md](../ARCHITECTURE.md#11-атомарные-поколения-импорта).

### Скачивание файла

UI (DownloadManager/OPFS) скачивает книгу по файловому локатору из карточки публикации:

```http
GET /api/v1/publications/file?fileId=<publication.file.id>&format=fb2
```

`format` опционален; при указании должен совпадать с форматом файла. Для folder-источника ответ идёт через `http.ServeContent` с поддержкой HTTP Range; для записей внутри архивов (INPX) — потоковая отдача всего файла без Range. Файл из отсутствующего архива отдаётся со статусом `410 Gone`, неизвестный `fileId` — `404`.

### Обложки

```http
GET /api/v1/publications/cover?fileId=<publication.file.id>
```

Источники по приоритету: внешний каталог обложек библиотеки (`coversPath`, адресация по LIBID — дёшево, без распаковки архивов), затем встроенная обложка FB2 (`<coverpage>` → `<binary>`) или EPUB (manifest `cover-image` / `meta name="cover"`; записи архивов сбрасываются во временный файл, а не в память). Результат кэшируется на диске (`cache/covers/<fileId>.<mtime>.<ext>`, атомарная публикация `.part → rename`, singleflight на файл) — повторные запросы не трогают архивы. Ответ — `image/jpeg|png|gif|webp` с `Cache-Control: private, max-age=86400`; `404`, если обложки нет, `410` для записей с отсутствующим архивом.

### Внешние иллюстрации книг (FLibrary images)

Реальные коллекции (Flibusta, Traum) хранят иллюстрации вне книг — во вложенных ZIP рядом с архивами:

```text
images/<имя-книжного-архива>.zip   записи <FILE>/<n>   — иллюстрации
covers/<имя-книжного-архива>.zip   запись <FILE>       — обложка
```

Книги ссылаются на них двумя способами: FB2 — через `<image l:href="#cover">` и `<image l:href="#N">` при полностью вырезанных `<binary>`-секциях; «packed EPUB» (запись `.epub` в архиве — вложенный 7z с распакованным контентом) — через манифест `FLibraryImageIndex.json` вида `[{"id":"coverpg.jpg","num":-1},…]`, где `num=-1` — обложка, `num≥0` — иллюстрация `<FILE>/<num>`.

```http
GET /api/v1/publications/resource?fileId=<publication.file.id>
→ {"items":[{"id":"cover","num":-1},{"id":"1","num":1},…]}

GET /api/v1/publications/resource?fileId=…&name=cover
→ байты ресурса (image/jpeg|png|gif|webp)
```

Самодостаточные EPUB возвращают пустой список. Ресурсы кэшируются на диске (`cache/resources`), манифест packed EPUB — отдельно. Контент-тайп определяется по magic bytes, т.к. записи в архивах без расширений.

### Публикация и файлы

Карточка одной публикации:

```http
GET /api/v1/publications?id=<uuid>
```

Частичное обновление библиотеки (переименование, правка путей, coversPath, enabled; тип библиотеки неизменяем):

```http
PATCH /api/v1/libraries
{"id": "…", "name": "Flibusta", "coversPath": "covers"}
```

Пересчёт доступности архивов после дозакачки файлов (без полного импорта; фоновая задача):

```http
POST /api/v1/libraries/refresh-availability
{"libraryId": "…"}
```

Диагностика происхождения файла — расположение, состояние архива на диске и сведения самого документа (для FB2: document-info/OCR, язык оригинала, оглавление, статистика текста; для EPUB: OPF-метаданные, обложка, состав манифеста):

```http
GET /api/v1/publications/origin?fileId=<publication.file.id>
```

### Backup и восстановление

```shell
book-catalog backup -out F:\backups\book-catalog-2026-11-19
book-catalog restore -from F:\backups\book-catalog-2026-11-19
```

`backup` выполняет онлайн-копию `catalog.sqlite` и `users.sqlite` через `VACUUM INTO` (консистентный снапшот без WAL-остатков, с компактификацией) и пишет `backup.json`-манифест. Существующие файлы в целевом каталоге не перезаписываются. `restore` требует остановленного сервера: текущие базы сохраняются как `*.bak-<timestamp>`, на их место копируются файлы копии. Поисковые индексы Bleve и кэши не копируются — они перестраиваются. Для баз размером в десятки гигабайт учитывайте, что `VACUUM INTO` перезаписывает весь объём; это компромисс периодического ручного копирования (file-level копия живого WAL-файла ненадёжна).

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

Дополнительно можно передать `"codes": ["no_pages", "archive_read_error"]` — удаляются только записи указанных кодов (до 100 значений, дубликаты и пустые строки отбрасываются).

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

Задачи не отклоняются из-за занятости: они встают в очередь (`queued`) и запускаются по мере освобождения в порядке постановки. Операции, меняющие поисковый индекс (импорт, удаление библиотеки, reindex), эксклюзивны: такая задача ждёт завершения всех активных зависимых задач, а пока она выполняется, остальные зависимые стоят в очереди — поисковый движок обслуживает одну синхронизацию за раз. Остальные задачи (cleanup, refresh availability) выполняются параллельно, если не активна эксклюзивная. Обогащение файлов (`library.enrich`: контентные хэши + аннотации одним проходом) независимо: не ждёт другие операции и не задерживает их; сообщает прогресс (обработано/всего/байт) в `GET /api/v1/jobs`. При этом прогоны enrich для разных библиотек сериализованы (Serial-группа менеджера задач): одновременно выполняется только один, остальные ждут в очереди — параллельные декомпрессоры нескольких библиотек выжирали бы CPU. `409 Conflict` возвращается только на повторный запуск той же операции по той же библиотеке, пока предыдущая активна или ждёт в очереди. Живой прогресс импорта (счётчики по записям) дополнительно доступен в `GET /api/v1/libraries/import/status`.

### Ошибки импорта

```http
GET /api/v1/libraries/issues
GET /api/v1/libraries/issues?libraryId=...&active=true
GET /api/v1/libraries/issues?generationId=...
GET /api/v1/libraries/issues?libraryId=...&code=no_pages&code=archive_read_error
```

Доступен только администратору (пути файлов раскрывают структуру сервера). Параметры `libraryId` и `generationId` опциональны. Повторяемый `code` (до 100 уникальных значений) фильтрует записи по кодам; `active=true` ограничивает выборку активным поколением и требует `libraryId` (`400` без него). Поддерживаются `page` и `pageSize`. Ответ `ScanIssuePage` дополнительно содержит `byCode` — количество записей по каждому коду в рамках фильтров `libraryId`/`generationId`/`active`, но без учёта фильтра `code`.

Сейчас фиксируются коды:

- `file_read_error` — ошибка доступа к файлу во время обхода;
- `file_info_error` — не удалось получить размер/mtime файла;
- `metadata_parse_error` — FB2/EPUB не удалось разобрать; публикация в этом случае получает fallback-название из имени файла;
- `archive_missing` — запись INPX ссылается на архив, отсутствующий под корнем библиотеки; запись импортирована с `availability="missing"`;
- `inpx_parse_error` — повреждённая или не соответствующая структуре строка `.inp`;
- `duplicate_record` — повтор ключа `LIBID` внутри одной коллекции (шум метаданных; импортируется первая запись).

### Фоновое обслуживание SQLite

Сервис обслуживания работает внутри процесса по расписанию, ручной запуск не нужен. Периодически выполняет:

1. `PRAGMA wal_checkpoint(PASSIVE)` — переносит доступные кадры WAL в основной файл без ожидания активных читателей/писателей и без блокировки новых записей. Выполняется через reader-пул, поэтому копирование большого WAL не занимает writer-пул приложения. Если база занята, чекпоинт завершается с `busy=1` и продолжится следующим прогоном;
2. `PRAGMA optimize` — обновляет статистику планировщика для таблиц, заметно изменившихся с прошлого анализа (пишет `sqlite_stat1`, поэтому идёт через writer-пул).

Длительность каждого шага логируется отдельно (`wal checkpoint complete` / `sqlite optimize complete` с полем `duration`; у чекпоинта также `mode`).

Авточекпоинт WAL на коммитах отключён (`wal_autocheckpoint=0` в DSN): чанкованный импорт коммитит сотни раз, и синхронная копия WAL на каждом коммите замедляла его примерно вдвое. Вместо него чекпоинт выполняется по расписанию и внеочередным прогоном сразу после каждого импорта (`TriggerAsync`) — именно тогда WAL максимален.

Первый прогон выполняется синхронно при старте и использует `wal_checkpoint(TRUNCATE)`: пока остальные воркеры и HTTP-сервер ещё не запущены, можно безопасно дождаться читателей и усекать WAL, оставшийся после некорректного завершения. В работающем сервере `FULL`/`RESTART`/`TRUNCATE` не используются: они блокируют новые SQLite-записи и на большом WAL могли приводить импорт к `SQLITE_BUSY` после `busy_timeout`. Настройки — через env:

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
GET /api/v1/search/publications?query=Хорус&cursor=<nextCursor>
```

Пагинация двух видов: номерные страницы (`page`/`pageSize`, OFFSET) и курсорная (`cursor` из `nextCursor`, Bleve SearchAfter без глубокого OFFSET — рекомендуется для бесконечного скролла и глубоких выдач). Курсор несовместим с изменёнными параметрами запроса и возвращает `400`.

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

Reindex — фоновая задача: endpoint возвращает `202 Accepted` с задачей, а число перестроенных библиотек появляется в её `result` как `reindexedLibraries`. Пока идёт импорт или другая задача на индекс, reindex ждёт в очереди; `409` возвращается только на повторный reindex той же библиотеки, пока предыдущий активен.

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

### Embedded production UI

```shell
cd web
npm ci
npm run build
cd ..
go build -o bin/book-catalog ./cmd/book-catalog
```

Postbuild-скрипт `web/scripts/sync-embedded.mjs` заменяет содержимое `internal/webui/dist` файлами из `web/dist/book-catalog/browser`. Сгенерированное содержимое игнорируется Git и `.dockerignore`; в репозитории остаётся только `.gitkeep`, необходимый для компиляции `go:embed` из чистого checkout. Без production UI backend запускается, но корневой UI-маршрут возвращает `503` с инструкцией по сборке. Пакет `internal/webui` встраивает сгенерированные файлы через `go:embed`, раздаёт вложенные reader assets и выполняет SPA fallback на `index.html` только для extensionless client-side маршрутов. Неизвестные `/api/*`, `/swagger/*`, `/healthz/*`, `/readyz/*`, равно как отсутствующие `.js`/`.css` и другие файлы с расширением, получают `404`, а не HTML. Hashed-ресурсы Angular отдаются с immutable cache, остальные файлы и `index.html` — с `Cache-Control: no-cache`.

## Чистая Docker-сборка и развёртывание

Docker не участвует в локальном цикле разработки: backend запускается через `go run`, frontend — через `npm start`. Multi-stage `Dockerfile` предназначен для воспроизводимой сборки и развёртывания: он не использует локальные `web/dist`, `internal/webui/dist` или каталог `docker/`, а создаёт frontend и s6-конфигурацию внутри build stage. Angular собирается в `node:26-alpine`, статический Go-бинарник компилируется с `CGO_ENABLED=0` в `golang:1.27-alpine`, runtime формируется на `ghcr.io/linuxserver/baseimage-alpine:3.24`. На хосте нужны только Docker и Docker Compose.

```shell
cp .env.example .env
# Обязательно задать BOOKCATALOG_LIBRARY_PATH; проверить PUID/PGID.
docker compose up -d --build
```

Пример `.env` для Linux-хоста:

```dotenv
BOOKCATALOG_LIBRARY_PATH=/srv/books
PUID=1000
PGID=1000
TZ=Europe/Moscow
BOOKCATALOG_BIND_ADDRESS=127.0.0.1
BOOKCATALOG_PORT=8080
BOOKCATALOG_AUTH_MODE=auto
BOOKCATALOG_ADMIN_USERNAME=admin
BOOKCATALOG_ADMIN_PASSWORD=replace-with-a-long-password
```

Не храните реальный `.env` в Git. Узнать UID/GID текущего пользователя можно командой `id`. Схема соответствует LinuxServer.io:

1. `init-adduser` меняет UID/GID внутреннего пользователя `abc` на `PUID`/`PGID`;
2. `init-book-catalog-config` создаёт `/data` и `/cache` и рекурсивно назначает их `abc:abc`;
3. `svc-book-catalog` запускает `/usr/local/bin/book-catalog` через `s6-setuidgid abc`;
4. `/library` монтируется с флагом `ro`, не переназначается и никогда не изменяется приложением.

Пользователь с выбранными UID:GID должен иметь доступ на чтение к `BOOKCATALOG_LIBRARY_PATH`. При смене `PUID`/`PGID` существующие `/data` и `/cache` переназначаются при следующем запуске; на больших индексах и кэше это может увеличить время инициализации. Не используйте Compose-поле `user`: оно обходит стандартную init-схему LinuxServer.io.

Тома и сетевые значения по умолчанию:

| Настройка | Значение | Назначение |
|---|---|---|
| `book-catalog-data` | `/data` | SQLite, пользователи и Bleve-индекс |
| `book-catalog-cache` | `/cache` | Обложки, ресурсы и временные файлы |
| `BOOKCATALOG_LIBRARY_PATH` | `/library:ro` | Read-only исходные библиотеки |
| `BOOKCATALOG_BIND_ADDRESS` | `127.0.0.1` | Адрес хоста для публикации порта |
| `BOOKCATALOG_PORT` | `8080` | Порт на хосте |
| `PUID` / `PGID` | `1000` / `1000` | UID:GID процесса и файлов данных |

Для доступа с других устройств LAN задайте `BOOKCATALOG_BIND_ADDRESS=0.0.0.0`. Не публикуйте открытый каталог напрямую в интернет: настройте аутентификацию и reverse proxy/HTTPS. Внутри контейнера путь к источнику должен начинаться с `/library`, например `/library/flibusta` и `/library/flibusta/flibusta.inpx`.

Runtime image объявляет `HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3`, вызывающий `/usr/local/bin/book-catalog healthcheck -timeout=4s`. Проверка выполняется без curl/wget и не открывает SQLite. Текущее состояние отображается в `docker compose ps`; restart policy сам по себе не перезапускает контейнер только из-за статуса unhealthy.

```shell
docker compose logs -f book-catalog
docker compose stop       # SIGTERM, graceful shutdown, stop_grace_period=30s
docker compose up -d      # повторный запуск с теми же томами
docker compose down       # удаляет контейнер, но сохраняет именованные тома
```

Не выполняйте `docker compose down -v`, если нужно сохранить каталог и пользовательские данные. Для переноса на другой хост дополнительно используйте backup/restore.

## GitHub Actions и релизы

Workflow `.github/workflows/ci.yml` выполняется для push в `master`, pull request и вручную через `workflow_dispatch`. Он собирает production Angular, запускает frontend tests, `go test ./...`, `go vet ./...` и чистую Docker-сборку `linux/amd64` без локальных UI-артефактов. Smoke-тест запускает образ с `PUID=1234`/`PGID=2345`, ждёт Docker healthy, проверяет UID процесса и наличие embedded Angular UI. Production UI сохраняется во временный workflow artifact для кросс-компиляции релизов.

Workflow `.github/workflows/release.yml` запускается push-тега `v*`, повторно использует CI как reusable workflow и имеет три независимых результата:

1. **Standalone:** кросс-компиляция с `CGO_ENABLED=0`, архив с бинарником, README и LICENSE, отдельный `.sha256` для каждого архива.
2. **GHCR:** образ `ghcr.io/<owner>/<repository>:<version>` для `linux/amd64` и `linux/arm64`, теги `<major>.<minor>` и `latest` для стабильных semver-релизов.
3. **GitHub Release:** повторная проверка SHA-256 и публикация всех standalone-архивов с автоматически сформированными notes.

Поддерживаемые standalone-цели:

| GOOS | Архитектуры | Архив |
|---|---|---|
| `windows` | `amd64`, `arm64` | ZIP |
| `linux` | `amd64`, `arm64` | tar.gz |
| `darwin` | `amd64`, `arm64` | tar.gz |


```shell
git tag v0.1.0
git push origin v0.1.0
```

Релизный GitHub job получает `contents: write`. Повторный запуск для существующего тега обновляет файлы release с `--clobber`, а не создаёт дубликат.

Чтобы Compose использовал GHCR вместо локальной сборки:

```dotenv
BOOKCATALOG_IMAGE=ghcr.io/owner/book-catalog:v0.1.0
```

После этого выполните `docker compose pull && docker compose up -d` без `--build`. Проверка локального standalone-архива на Linux/macOS: `sha256sum -c <archive>.sha256` из каталога с архивом и checksum-файлом.

## Проверки

```shell
go test ./...
go vet ./...

cd web
npm test -- --watch=false
npm run build
```

## Дальнейшее развитие

Актуальные приоритеты и критерии готовности следующих этапов находятся в [ROADMAP.md](../ROADMAP.md).
