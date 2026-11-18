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
