# Book Catalog

Self-hosted сервер книг и комиксов: Go API, Angular UI, SQLite и встраиваемый поиск. Целевая архитектура описана в [ARCHITECTURE.md](ARCHITECTURE.md).

## Структура

```text
.
├── cmd/book-catalog/    # точка входа Go-приложения
├── internal/            # внутренние пакеты backend
│   ├── config/          # конфигурация из переменных окружения
│   └── httpserver/      # HTTP API и middleware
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

Сейчас зависимости установлены и зафиксированы, но их доменные адаптеры ещё не подключены. SQLite, Bleve, кэши и читалки будут доступны через собственные интерфейсы приложения, а не напрямую из HTTP handlers и компонентов. Большие книги и комиксы будет записывать в OPFS отдельный DownloadManager, а не SignalDB-коллекции.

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
| `BOOKCATALOG_SHUTDOWN_TIMEOUT` | `10s` | Лимит graceful shutdown |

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

1. Определить первый вертикальный срез и контракты REST API.
2. Добавить доменный пакет `catalog` и SQLite-миграции.
3. Подключить production-сборку Angular через `go:embed`.
4. Добавить multi-stage Dockerfile с одним итоговым контейнером.
