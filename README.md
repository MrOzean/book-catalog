# Book Catalog

Self-hosted каталог домашней библиотеки книг и комиксов. Проект объединяет INPX-коллекции и обычные папки с файлами, предоставляет быстрый поиск, скачивание книг и многопользовательский доступ.

Backend написан на Go, использует SQLite и встроенный поиск Bleve. Web-интерфейс разрабатывается на Angular. Внешняя база данных, Redis и отдельный поисковый сервер не требуются.

> **Статус:** проект находится в активной разработке. Backend книжного каталога и HTTP API уже работают; Angular-приложение пока содержит только основу интерфейса. Читалки, OPDS, личные полки, offline-режим и синхронизация запланированы в [roadmap](ROADMAP.md).

## Возможности

- Несколько независимых библиотек с разными источниками.
- Импорт INPX-каталогов Flibusta, LibRusEc и MyHomeLib, включая UTF-8 и CP1251.
- Рекурсивное сканирование папок с FB2 и EPUB.
- Чтение книг из ZIP и 7z, поддержка ZIP/PPMd; базовый файловый слой также поддерживает RAR и сжатые потоки gzip, bzip2 и xz.
- Внешние обложки и иллюстрации FLibrary, восстановление ресурсов packed EPUB.
- Поиск по названиям, авторам, сериям, жанрам и ключевым словам.
- Фильтры, подсказки, сортировка, постраничная и курсорная навигация, скрытие дубликатов.
- Скачивание книг и получение обложек через HTTP API.
- Локальные пользователи, роли администратора и читателя, долгоживущие сессии и вход через OIDC.
- Фоновые задачи импорта, очистки и переиндексации с отслеживанием статуса.
- Диагностика ошибок импорта, статистика библиотек, backup и restore.
- OpenAPI-спецификация и встроенный Swagger UI.

План развития и приоритеты следующих возможностей описаны в [ROADMAP.md](ROADMAP.md).

## Требования

Для запуска из исходников:

- Go 1.27 или новее;
- Node.js 26 или новее и npm 11 или новее — только для web-интерфейса.

Готовые standalone-сборки и Docker-образ пока не опубликованы.

## Установка и запуск

### Backend

Из корня репозитория:

```shell
go run ./cmd/book-catalog
```

По умолчанию сервер слушает `127.0.0.1:8080`. Встроенный web-интерфейс доступен на <http://127.0.0.1:8080/>. Проверить API:

```shell
curl http://127.0.0.1:8080/api/v1/health
```

При первом запуске автоматически применяются миграции SQLite. Данные сохраняются в `data/`, кэши — в `cache/`.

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

`npm run build` создаёт production-сборку Angular и синхронизирует browser-файлы в `internal/webui/dist`. Go включает их в бинарник через `go:embed`: отдельная папка `static`, Node.js и Angular CLI для запуска собранного сервера не нужны. Обновлённые hashed-ресурсы кэшируются браузером, а `index.html` всегда проверяется повторно. SPA fallback работает для клиентских маршрутов, но не подменяет ответы API, Swagger и отсутствующих статических файлов.

## Первичная настройка

По умолчанию действует режим `BOOKCATALOG_AUTH_MODE=auto`: пока нет пользователей, API открыт. После создания первого пользователя требуется вход.

Администратора можно создать при первом запуске переменными окружения:

- `BOOKCATALOG_ADMIN_USERNAME`;
- `BOOKCATALOG_ADMIN_PASSWORD` — минимум 8 символов.

Для входа используется `POST /api/v1/auth/login`; API принимает Bearer-токен или установленную сервером HttpOnly-куки. Поддерживаются также OIDC-провайдеры Authelia, Keycloak, Authentik, PocketID и совместимые с ними.

Если пароль администратора утрачен:

```shell
go run ./cmd/book-catalog reset-admin -login admin -password "новый пароль"
```

## Использование

Пока основной способ работы с каталогом — HTTP API. После включения авторизации добавьте к запросам заголовок `Authorization: Bearer <token>`.

### Добавить INPX-библиотеку

```shell
curl -X POST http://127.0.0.1:8080/api/v1/libraries \
  -H "Content-Type: application/json" \
  -d '{
    "name": "Flibusta",
    "kind": "books",
    "sourceType": "inpx",
    "rootPath": "F:\\library\\flibusta",
    "catalogPath": "F:\\library\\flibusta\\flibusta.inpx"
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

Исходные книги, поисковый индекс и кэши в резервную копию не входят. Перед восстановлением текущие базы сохраняются с резервным суффиксом.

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

- [Технический справочник: API, конфигурация и эксплуатация](docs/reference.md)
- [Roadmap и приоритеты развития](ROADMAP.md)
- [Целевая архитектура](ARCHITECTURE.md)

## Лицензия

[GNU Affero General Public License v3.0](LICENSE)
