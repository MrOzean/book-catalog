# AGENTS.md — Web UI (Angular)

Angular 22 (standalone, signals, zoneless) + NG-ZORRO + Transloco. Собранный UI встраивается в Go-бинарник через `go:embed` (см. `postbuild`).

Этот файл — краткий индекс UI. **Перед правками в `web/src/` прочитать [web/src/AGENTS.md](src/AGENTS.md)** (конвенции, темы, адаптивность, грабли) и `AGENTS.md` нужного модуля/сервиса из таблицы ниже.

## Команды

```bash
npm start                 # dev-server :4200, proxy /api → 127.0.0.1:8080 (нужен запущенный Go backend)
npm run build             # api:generate + production build + sync в ../internal/webui/dist (go:embed)
                          # + генерация version.json (идентификатор сборки для VersionCheckService)
npm run api:generate      # перегенерация клиента из ../docs/swagger.json
npx ng test --watch=false # тесты одним прогоном
```

Порядок после изменения API: правка Go → `go generate ./cmd/book-catalog` (в корне) → `npm run build` в `web/` → пересборка бинарника. `npm run build` перезаписывает `internal/webui/dist`; запущенный инстанс отдаёт старый встроенный UI до перезапуска.

## Тесты (vitest, `npx ng test --watch=false`)

- Сгенерированный клиент отправляет HTTP после резолва промисов → перед `http.expectOne()` нужен `await tick()` (`setTimeout 0`); тело запроса — JSON-строка (`JSON.parse(request.body)`).
- Компоненты с `| transloco` → `TranslocoTestingModule.forRoot({ langs, preloadLangs: true, translocoConfig })` в imports теста.
- Компоненты с nz-icon → `provideNzIcons([...нужные иконки])`, иначе уйдут HTTP-запросы за svg и `http.verify()` упадёт.
- zorro-локаль в тестах: `provideNzI18n(ru_RU)`.
- `localStorage`/`navigator` в тестовом окружении могут отсутствовать — обращаться через защищённые обёртки (см. `language.service.ts`).

## Кодировка файлов

Все файлы — **UTF-8 без BOM**. Полные правила работы с кодировкой на Windows — в корневом [AGENTS.md](../AGENTS.md#кодировка-файлов-windows), подробности — в [docs/agents/encoding.md](../docs/agents/encoding.md). Кратко: правим только edit/write-инструментами агента или Node.js/Go/Python с **UTF-8 без BOM**, после массовых правок проверяем `JSON.parse` и grep по `РЎ|С‚|Рѕ|в†|�`.

## Архитектурное правило модулей

Новые блоки (читалка, админка) — новая папка в `modules/` со своим `<name>.routes.ts`, подключается в `app.routes.ts` через `loadChildren`. Сервисы, нужные только модулю, живут внутри модуля; в `services/` — только общие.

## Карта знаний UI

| О чём | Где читать |
|---|---|
| Shell (`app.*`, `app.config.ts`, `app.routes.ts`), конвенции, токены/темы, адаптивность, особенности и грабли | [web/src/AGENTS.md](src/AGENTS.md) |
| Общие сервисы: auth, local-db, device, error-handler, settings, i18n, genres, density/theme/version/format/timeout | [web/src/app/services/AGENTS.md](src/app/services/AGENTS.md) |
| Клиентская синхронизация (`SyncGateway`, outbox, конфликты, SSE) | [web/src/app/services/sync/AGENTS.md](src/app/services/sync/AGENTS.md) |
| Файлы книг, OPFS, DownloadManager, PWA/офлайн, readingCache, NetworkStatus | [web/src/app/services/books/AGENTS.md](src/app/services/books/AGENTS.md) |
| Сервисы личного чтения, полки/умные списки, сторы читалки | [web/src/app/services/reading/AGENTS.md](src/app/services/reading/AGENTS.md) |
| UI-kit (`ui/*`: data-table, filter-drawer, cover, confirm, контролы…) | [web/src/app/ui/AGENTS.md](src/app/ui/AGENTS.md) |
| Модуль каталога (`catalog`, публикация, фасетки) | [web/src/app/modules/catalog/AGENTS.md](src/app/modules/catalog/AGENTS.md) |
| Модуль комиксов и манги (`/comics`) | [web/src/app/modules/comics/AGENTS.md](src/app/modules/comics/AGENTS.md) |
| Модуль «Моё чтение» (`/reading`) | [web/src/app/modules/reading/AGENTS.md](src/app/modules/reading/AGENTS.md) |
| Модуль админки (`/admin`: библиотеки, задачи, пользователи, жанры) | [web/src/app/modules/admin/AGENTS.md](src/app/modules/admin/AGENTS.md) |
| Модуль входа / OIDC | [web/src/app/modules/auth/AGENTS.md](src/app/modules/auth/AGENTS.md) |
| Модуль профиля | [web/src/app/modules/profile/AGENTS.md](src/app/modules/profile/AGENTS.md) |
| Модуль главной | [web/src/app/modules/home/AGENTS.md](src/app/modules/home/AGENTS.md) |
| Читалка (`/read`) | [web/src/app/modules/reader/AGENTS.md](src/app/modules/reader/AGENTS.md) |
