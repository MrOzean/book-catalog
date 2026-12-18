# Book Catalog

Self-hosted каталог домашней библиотеки книг и комиксов. Проект объединяет INPX-коллекции и обычные папки с книгами/документами и комиксами, предоставляет быстрый поиск, скачивание, чтение и многопользовательский доступ.

Проект написан на Go + Angular, и представляет собой монолитный бинарный файл, способный запускаться на большинстве известных архитектур и ОС (протестированы Win/Linus/MacOS x64/arm64)

> **Статус:** проект находится в активной разработке. Встроенный web-интерфейс (русский и английский) покрывает основной сценарий: вход, каталог с поиском и фильтрами, страницы публикаций, скачивание, чтение FB2/EPUB/TXT/Markdown во встроенной читалке, администрирование библиотек, пользователей и фоновых задач. OPDS 1.2 (`/opds`) и OPDS 2.0 (`/opds/v2`) вместе с личными полками уже доступны; остальные возможности — в [roadmap](ROADMAP.md).

## Возможности

- Неограниченное количество независимых "библиотек" с разными источниками.
- Импорт INPX-каталогов Flibusta, LibRusEc и MyHomeLib, включая UTF-8 и CP1251, из ZIP (включая ZIP/PPMd) и 7z; базовый файловый слой также поддерживает RAR и сжатые потоки gzip, bzip2 и xz.
- Рекурсивное сканирование папок с FB2, EPUB, TXT и Markdown.
- Внешние обложки и иллюстрации FLibrary, восстановление ресурсов packed EPUB.
- Поиск по названиям, авторам, сериям, жанрам и ключевым словам.
- Фильтры, подсказки, сортировка, постраничная и курсорная навигация, скрытие дубликатов.
- Встроенный web-интерфейс: каталог, поиск, карточки публикаций, скачивание, администрирование библиотек и пользователей.
- Встроенная читалка FB2/EPUB/TXT/Markdown: постраничный и ленточный режимы, темы оформления (включая произвольную с фон-картинкой), настройки шрифта, полей и панелей, оглавление, сноски, сохранение позиции чтения и офлайн-кэш открытых к
- offline-режим и синхронизация прогресса между устройствами
- Скачивание книг и получение обложек через HTTP API.
- OPDS 1.2 (`/opds`) и OPDS 2.0 (`/opds/v2`) каталоги с навигацией по библиотекам, авторам, сериям, жанрам и новинкам, поиском OpenSearch / URI template и именованными отзываемыми OPDS-паролями.
- Локальные пользователи, роли администратора и читателя, долгоживущие сессии и вход через OIDC.
- Фоновые задачи импорта, очистки и переиндексации с отслеживанием статуса.
- Диагностика ошибок импорта, статистика библиотек, backup и restore.
- OpenAPI-спецификация и встроенный Swagger UI.

План развития и приоритеты следующих возможностей описаны в [ROADMAP.md](ROADMAP.md).

## Требования

Для запуска из исходников:

- Go 1.27 или новее;
- Node.js 26 или новее и npm 11 или новее — только для web-интерфейса.

Для установки без сборки из исходников доступны:

- standalone-архивы для Windows (AMD64/ARM64/x86), Linux (AMD64/ARM64/ARMv7) и macOS (AMD64/ARM64) на странице [GitHub Releases](https://github.com/MrOzean/book-catalog/releases);
- multi-arch Docker-образ `ghcr.io/mrozean/book-catalog` (`linux/amd64`, `linux/arm64`).

Docker-образ также можно собрать локально из Dockerfile репозитория.

## Установка и запуск

Полное руководство по установке релиза, обновлению, откату, reverse proxy/HTTPS и резервному копированию находится в [docs/deployment.md](docs/deployment.md).

### Backend

Из корня репозитория:

```shell
go run ./cmd/book-catalog
```

По умолчанию сервер слушает `127.0.0.1:8080`. Встроенный web-интерфейс доступен на <http://127.0.0.1:8080/>. Проверить API:

```shell
curl http://127.0.0.1:8080/api/v1/health
```

Тот же бинарник выполняет healthcheck без Go, curl и доступа к SQLite:

```shell
./book-catalog healthcheck
./book-catalog healthcheck -url http://127.0.0.1:8080/readyz -timeout 3s
```

По умолчанию используются `BOOKCATALOG_HTTP_PORT`, endpoint `/healthz` и таймаут `5s`. `/readyz` дополнительно проверяет доступность SQLite.

При первом запуске автоматически применяются миграции SQLite. Данные сохраняются в `data/`, кэши — в `cache/`. Для backend-разработки frontend собирать не требуется: без production UI, корневой маршрут возвращает `503` с инструкцией, API и healthchecks работают штатно.

### Web-интерфейс

В другом терминале:

```shell
cd web
npm ci
npm start
```

Откройте <http://localhost:4200>. В режиме разработки Angular проксирует запросы к Go backend.

### Production-сборка с встроенным UI

```shell
cd web
npm ci
npm run build
cd ..
go build -o bin/book-catalog ./cmd/book-catalog
```

`npm run build` создаёт production-сборку Angular и синхронизирует browser-файлы в игнорируемый Git каталог `internal/webui/dist` (в репозитории хранится только `.gitkeep`). Go включает их в бинарник через `go:embed`: отдельная папка `static`, Node.js и Angular CLI для запуска собранного сервера не нужны.

### Чистая Docker-сборка и развёртывание

Docker не нужен для локальной разработки: используйте `go run` и `npm start`, как описано выше. Для воспроизводимой сборки и развёртывания нужны только Docker и Docker Compose:

```shell
cp .env.example .env
# Укажите BOOKCATALOG_LIBRARY_PATH, PUID и PGID в .env.
docker compose up -d --build
```

Например, для библиотеки `/srv/books` задайте `BOOKCATALOG_LIBRARY_PATH=/srv/books`. Значения `PUID` и `PGID` можно получить на Linux командой `id`: это UID и GID пользователя, которому должны принадлежать создаваемые файлы. Как и в образах LinuxServer.io, init-система применяет их к пользователю `abc`, при этом сам сервер запускается и работает без root-прав. `/data` и `/cache` по умолчанию хранятся в именованных томах; файлы библиотек монтируется в `/library` только для чтения и её владелец НЕ изменяется. Выбранные UID:GID должны иметь право читать исходные книги.

По умолчанию порт опубликован только на `127.0.0.1:8080`. Для доступа из локальной сети установите `BOOKCATALOG_BIND_ADDRESS=0.0.0.0` в `.env`; для доступа из интернета используйте reverse proxy с HTTPS и включённой аутентификацией.

Образ содержит `HEALTHCHECK`, который вызывает `book-catalog healthcheck` каждые 30 секунд. Состояние видно через `docker compose ps`.

Остановка с graceful shutdown и ожиданием активных запросов:

```shell
docker compose stop
```

## Первичная настройка

По умолчанию действует режим `BOOKCATALOG_AUTH_MODE=auto`: пока нет пользователей, API открыт. После создания первого пользователя требуется вход.

Администратора можно создать при первом запуске переменными окружения:

- `BOOKCATALOG_ADMIN_USERNAME`;
- `BOOKCATALOG_ADMIN_PASSWORD` — минимум 8 символов.

Для входа используется `POST /api/v1/auth/login`; API принимает Bearer-токен или установленную сервером HttpOnly-куки. Поддерживаются также OIDC-провайдеры Keycloak, Authelia, Authentik, PocketID и совместимые с ними.

Если пароль администратора утрачен:

```shell
go run ./cmd/book-catalog reset-admin -login admin -password "новый пароль"
```

## Использование

Основной способ работы с каталогом — встроенный web-интерфейс: откройте <http://127.0.0.1:8080/> после запуска сервера. Через него выполняются первичная настройка, создание библиотек и импорт, поиск с фильтрами, скачивание книг, управление пользователями и фоновыми задачами.

Все возможности также доступны через HTTP API — например, для автоматизации и интеграций. После включения авторизации добавьте к запросам заголовок `Authorization: Bearer <token>`. Ниже — типовые сценарии через `curl`.

### Добавить INPX-библиотеку

```shell
curl -X POST http://127.0.0.1:8080/api/v1/libraries \
  -H "Content-Type: application/json" \
  -d '{
    "name": "Flibusta",
    "kind": "books",
    "sourceType": "inpx",
    "rootPath": "/mnt/library/flibusta",
    "catalogPath": "/mnt/library/flibusta/flibusta.inpx"
  }'
```

Для обычной папки с FB2/EPUB укажите `"sourceType": "folder"` и передайте только `rootPath`.

### Запустить импорт

Подставьте `id` созданной библиотеки:

```shell
curl -X POST http://127.0.0.1:8080/api/v1/libraries/import \
  -H "Content-Type: application/json" \
  -d '{"libraryId": "<UUID-библиотеки>"}'
```

Импорт выполняется в фоне. Его состояние доступно через `GET /api/v1/jobs` и `GET /api/v1/libraries/import/status`.

### Найти книгу

```shell
curl "http://127.0.0.1:8080/api/v1/search/publications?query=Хорус&pageSize=20"
```

Ссылки на файл и обложку находятся в карточке публикации. Подробные примеры источников, скачивания, поиска и администрирования приведены в [техническом справочнике](docs/reference.md).

## Основные настройки

| Переменная | По умолчанию | Назначение |
|---|---|---|
| `BOOKCATALOG_HTTP_HOST` | `127.0.0.1` | Адрес прослушивания |
| `BOOKCATALOG_HTTP_PORT` | `8080` | HTTP-порт |
| `BOOKCATALOG_DATA_DIR` | `data` | SQLite-базы и поисковый индекс |
| `BOOKCATALOG_CACHE_DIR` | `cache` | Обложки, ресурсы и временные файлы |
| `BOOKCATALOG_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `BOOKCATALOG_AUTH_MODE` | `auto` | `auto`, `open` или `required` |
| `BOOKCATALOG_SESSION_TTL` | `180d` | Срок жизни сессии |

[Полный список настроек, включая OIDC и обслуживание SQLite](docs/reference.md#запуск-backend).

## API-документация

После запуска backend:

- Swagger UI: <http://127.0.0.1:8080/swagger/>;
- OpenAPI JSON: <http://127.0.0.1:8080/api/v1/openapi.json>.

## Резервное копирование

Создание консистентной копии SQLite:

```shell
go run ./cmd/book-catalog backup -out ./backups/book-catalog
```

Восстановление выполняется при остановленном сервере:

```shell
go run ./cmd/book-catalog restore -from ./backups/book-catalog
```

Исходные книги, поисковый индекс и кэши в резервную копию не входят. Перед восстановлением текущие базы сохраняются с резервным суффиксом; после restore необходим полный reindex. Docker-команды, off-host копии, обновление и откат описаны в [руководстве по эксплуатации](docs/deployment.md#7-резервное-копирование).

## CI и релизные сборки

GitHub Actions запускает для push в `master` и pull request Go/Angular-проверки и чистую Docker-сборку. Push тега `v*` дополнительно создаёт GitHub Release и публикует multi-arch образ в GHCR:

```shell
git tag v0.1.0
git push origin v0.1.0
```

В release попадают архивы и файлы SHA-256 для Windows AMD64/ARM64/x86, Linux AMD64/ARM64/ARMv7 и macOS AMD64/ARM64. Docker-образ `ghcr.io/<owner>/book-catalog:<version>` содержит варианты `linux/amd64` и `linux/arm64`; для стабильных тегов также обновляется `latest`.

32-битные сборки (Windows x86, Linux ARMv7 — старые NAS и одноплатники) ограничены адресным пространством процесса: книжный архив, открываемый через ZIP/PPMD, не может превышать ~2 ГБ. Для больших INPX-коллекций используйте 64-битную сборку.

Для использования опубликованного образа укажите его в `.env` через `BOOKCATALOG_IMAGE` и запустите `docker compose up -d` без `--build`. Для локальной чистой сборки сохраните значение по умолчанию `book-catalog:local` и используйте `docker compose up -d --build`.

## Разработка и проверки

```shell
go test ./...
go vet ./...

cd web
npm test -- --watch=false
npm run build
```

После изменения API обновите спецификацию:

```shell
go generate ./cmd/book-catalog
```

## Документация

- [Установка, обновление, откат, HTTPS и backup](docs/deployment.md)
- [Технический справочник: API, конфигурация и эксплуатация](docs/reference.md)
- [Производительность фильтрованного browse в Bleve: анализ и варианты](docs/bleve-browse-performance.md)
- [Roadmap и приоритеты развития](ROADMAP.md)
- [Целевая архитектура](ARCHITECTURE.md)

## Лицензия

[GNU Affero General Public License v3.0](LICENSE)
