# AGENTS.md — Book Catalog

Self-hosted сервер каталога книг и комиксов: Go (net/http, SQLite, Bleve) + Angular UI, встраиваемый в бинарник через `go:embed`. Архитектура — [ARCHITECTURE.md](ARCHITECTURE.md), план развития — [ROADMAP.md](ROADMAP.md), конвенции UI — [web/AGENTS.md](web/AGENTS.md).

Этот файл — краткий индекс. Подробности по доменам лежат в тематических `AGENTS.md`; **перед изменением модуля прочитать его файл** и обновлять его вместе с кодом.

## Кодировка файлов (Windows!)

Все текстовые файлы — **UTF-8 без BOM**.

- **НЕ редактировать через PowerShell** (`Get-Content`/`Set-Content`/`Out-File`): PowerShell 5.1 читает UTF-8 без BOM как ANSI и/или пишет BOM → mojibake. Точечные правки — только edit/write-инструментами или Node.js/Go/Python с **UTF-8 без BOM**.
- Массовые замены — через Node.js (`fs.readFileSync(f,'utf8').replaceAll(...)`), можно Go/Python с явным UTF-8. После массовых правок проверять `JSON.parse` и grep по `РЎ|С‚|Рѕ|в†|�`.
- Полные правила диагностики и ремонта mojibake — в [docs/agents/encoding.md](docs/agents/encoding.md).

## Команды

```bash
go build ./...                     # сборка backend
go test ./...                      # тесты backend
go generate ./cmd/book-catalog     # регенерация docs/swagger.json (swaggo) — после изменения API-моделей/аннотаций
npm run build                      # в web/: регенерация клиента + production UI + sync в internal/webui/dist
npx ng test --watch=false          # в web/: тесты UI
```

Порядок после изменения API: правка Go → `go generate ./cmd/book-catalog` → `npm run build` в `web/` → пересборка бинарника.

- `internal/webui/dist` перезаписывается сборкой UI: после неё Go-бинарник пересобрать, запущенный инстанс перезапустить.
- **`go run` плодит дерево процессов** и переживает убийство родителя: перед проверкой в браузере убеждаться, что порт 8080 не держит старый инстанс.
- Логи и комментарии в коде — на русском.

## Карта знаний

| О чём | Где читать |
|---|---|
| HTTP API: пагинация, дедлайны, `iolimit`, `/readyz`, WAL-чекпоинты, REST-конвенции, фильтры, TXT/MD | [docs/agents/http-api.md](docs/agents/http-api.md) |
| Импорт библиотек: чанки, `wal_autocheckpoint=0`, поколения, откат, recovery | [docs/agents/import.md](docs/agents/import.md) |
| Личные данные чтения: прогресс, статусы, сессии, HLC, `hideRead` | [docs/agents/reading.md](docs/agents/reading.md) |
| Аннотации чтения: модель, API, валидация | [docs/agents/annotations.md](docs/agents/annotations.md) |
| Синхронизация (сервер): `sync_journal`, pull/push, идемпотентность, конфликты, SSE | [docs/agents/sync.md](docs/agents/sync.md) |
| Полки и умные списки, фильтр `readingStatus` | [docs/agents/shelves.md](docs/agents/shelves.md) |
| Комиксы и манга (M6): сканер, ComicInfo, профили, страницы и API | [docs/agents/comics.md](docs/agents/comics.md) |
| Жанры: `genres.sqlite`, резолвер, денормализация, админский API | [docs/agents/genres.md](docs/agents/genres.md) |
| Обогащение файлов и аннотации публикаций | [docs/agents/enrich.md](docs/agents/enrich.md) |
| Аутентификация, OIDC, `user_identities` | [docs/agents/auth.md](docs/agents/auth.md) |
| OPDS 1.2 и 2.0: маршруты, OPDS-пароли, доступ, фасеты, JSON Schema | [docs/agents/opds.md](docs/agents/opds.md) |
| KOSync (KOReader) v1: пароли устройств, partialMD5, мост прогресса | [docs/agents/kosync.md](docs/agents/kosync.md) |
| Локализация бэкенда: языки, `Accept-Language`, каталог сообщений | [docs/agents/i18n.md](docs/agents/i18n.md) |
| Кодировка Windows и ремонт mojibake | [docs/agents/encoding.md](docs/agents/encoding.md) |
| Web UI: стек, команды, тесты, конвенции | [web/AGENTS.md](web/AGENTS.md) |
| UI-конвенции, темы, адаптив, грабли | [web/src/AGENTS.md](web/src/AGENTS.md) |
| UI-сервисы (кроме sync/books/reading) | [web/src/app/services/AGENTS.md](web/src/app/services/AGENTS.md) |
| Клиентская синхронизация (`SyncGateway`) | [web/src/app/services/sync/AGENTS.md](web/src/app/services/sync/AGENTS.md) |
| Файлы книг, OPFS, загрузки, PWA/офлайн | [web/src/app/services/books/AGENTS.md](web/src/app/services/books/AGENTS.md) |
| Личное чтение в UI, полки, умные списки, сторы | [web/src/app/services/reading/AGENTS.md](web/src/app/services/reading/AGENTS.md) |
| UI-kit (`ui/*`) | [web/src/app/ui/AGENTS.md](web/src/app/ui/AGENTS.md) |
| Модуль каталога | [web/src/app/modules/catalog/AGENTS.md](web/src/app/modules/catalog/AGENTS.md) |
| Модуль «Моё чтение» | [web/src/app/modules/reading/AGENTS.md](web/src/app/modules/reading/AGENTS.md) |
| Модуль админки | [web/src/app/modules/admin/AGENTS.md](web/src/app/modules/admin/AGENTS.md) |
| Модули auth / profile / home | [web/src/app/modules/auth/AGENTS.md](web/src/app/modules/auth/AGENTS.md), [profile](web/src/app/modules/profile/AGENTS.md), [home](web/src/app/modules/home/AGENTS.md) |
| Читалка | [web/src/app/modules/reader/AGENTS.md](web/src/app/modules/reader/AGENTS.md) |
