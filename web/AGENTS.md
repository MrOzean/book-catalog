# AGENTS.md — Web UI (Angular)

Angular 22 (standalone, signals, zoneless) + NG-ZORRO + Transloco. Собранный UI встраивается в Go-бинарник через `go:embed` (см. `postbuild`).

## Структура `src/app/`

```
app.ts|html|scss|spec        — корневой shell (topbar, язык, пользователь, router-outlet)
app.config.ts                — провайдеры: http+interceptor, router, zorro icons/i18n, transloco
app.routes.ts                — lazy loadChildren по модулям; защищённые роуты под authGuard

api/generated/               — swagger-gen клиенты. НЕ РЕДАКТИРОВАТЬ и не писать свои:
                               перегенерация `npm run api:generate` (из ../docs/swagger.json,
                               запускается автоматически в prebuild)

services/                    — публичные сервисы приложения
  auth/                      — auth-store (signals), auth.guard, admin.guard (только роль admin),
                               auth.interceptor (401 → /login)
  i18n/                      — language.service (ru/en, localStorage, синхрон с zorro-локалью),
                               transloco-loader (fetch /i18n/<lang>.json)
  format.ts                  — formatBytes, coverUrl, downloadUrl

ui/                          — переиспользуемые компоненты без бизнес-логики модулей
  publication-card/          — карточка книги (обложка, авторы, серия, бейджи)
  search-input/              — строка поиска с debounce, синхрон с внешним value
  suggest-input/             — поле фильтра с серверными подсказками (/search/filters):
                               nz-autocomplete (клавиатурная навигация из коробки),
                               switchMap отменяет устаревшие запросы, commit — выбор
                               опции или Enter со свободным текстом
  filter-chips/              — чипы активных фильтров (nz-tag closeable)

modules/                     — смысловые блоки = lazy chunks
  auth/    auth.routes.ts + pages/login/
  home/    home.routes.ts + pages/home/          — главная, список библиотек
  admin/   admin.routes.ts + admin-layout/ (локальная навигация) + pages/libraries/ + pages/jobs/
           /admin/libraries — CRUD источников (library-form.ts — чистые хелперы формы,
           правила полей повторяют валидацию backend), запуск импорта/reindex (409 → warning);
           /admin/jobs — список задач с polling (setTimeout-цепочка только пока есть
           активные задачи, JOBS_POLL_INTERVAL_MS) и живыми счётчиками импорта
           (/libraries/import/status). Realtime в backend нет — только polling.
           Роут /admin защищён adminGuard, пункт меню виден по authStore.isAdmin()
  catalog/ catalog.routes.ts + pages/catalog/ + pages/publication/ + pages/facets/
           /catalog, /catalog/authors, /catalog/series, /catalog/:id
           catalog-query.ts — модель состояния каталога из query-параметров URL
           facets — общая страница авторов/серий (route data facet), алфавитная
           навигация: буква = match=prefix, строка поиска = match=contains
```

Новые блоки (читалка, админка) — новая папка в `modules/` со своим `<name>.routes.ts`,
подключается в `app.routes.ts` через `loadChildren`. Сервисы, нужные только модулю, живут
внутри модуля; в `services/` — только общие.

## Конвенции

- **Компонент = папка**: `name.ts` + `name.html` + `name.scss` + `name.spec.ts` (+ ассеты при необходимости). Без inline template/styles. Суффиксы `.component` не используем.
- **Импорты**: через границы (`api`, `services`, `ui`, `modules`) — alias `@app/*`; внутри своего модуля — относительные.
- Standalone-компоненты, `inject()`, signals (`input()`/`output()`/`computed()`), новый control flow (`@if/@for`).
- Все состояния страницы каталога — в query-параметрах URL (постоянные ссылки), парсинг в `catalog-query.ts` чистыми функциями.
- **API — только через сгенерированные сервисы** (`api/generated/services/*`). `OpenAPI.BASE = ''` выставлен в `app.config.ts` — запросы same-origin (dev-proxy → Go, cookie-сессии работают); в тестах без `app.config` его нужно выставлять вручную. Обложки/скачивание — прямые URL из `services/format.ts`.
- **UI-kit — NG-ZORRO**, велосипеды не изобретаем. Используемые иконки регистрируются в `APP_ICONS` в `app.config.ts` (иначе NzIconService тянет svg по HTTP). В v22 вместо `nz-input-group` — `nz-input-wrapper` + `nzInputPrefix`.
- **i18n — Transloco 9** (для Angular ≥20; стоит 9.0.0-alpha, stable 8.x несовместим по peer deps). Все строки — ключи в `public/i18n/ru.json` и `en.json` (оба файла всегда синхронно), в шаблонах `| transloco`, локаль zorro переключается в `LanguageService.setLanguage`.

## Тесты (vitest, `npx ng test --watch=false`)

- Сгенерированный клиент отправляет HTTP после резолва промисов → перед `http.expectOne()` нужен `await tick()` (`setTimeout 0`); тело запроса — JSON-строка (`JSON.parse(request.body)`).
- Компоненты с `| transloco` → `TranslocoTestingModule.forRoot({ langs, preloadLangs: true, translocoConfig })` в imports теста.
- Компоненты с nz-icon → `provideNzIcons([...нужные иконки])`, иначе уйдут HTTP-запросы за svg и `http.verify()` упадёт.
- zorro-локаль в тестах: `provideNzI18n(ru_RU)`.
- `localStorage`/`navigator` в тестовом окружении могут отсутствовать — обращаться через защищённые обёртки (см. `language.service.ts`).

## Команды

```bash
npm start                 # dev-server :4200, proxy /api → 127.0.0.1:8080 (нужен запущенный Go backend)
npm run build             # api:generate + production build + sync в ../internal/webui/dist (go:embed)
npm run api:generate      # перегенерация клиента из ../docs/swagger.json
npx ng test --watch=false # тесты одним прогоном
```

## Особенности

- `npm run build` перезаписывает `internal/webui/dist` — после него Go-бинарник нужно пересобрать, а запущенный dev-инстанс (`go run`) отдаёт СТАРЫЙ встроенный UI до перезапуска.
- Бюджеты бандла в `angular.json` подняты под zorro css (~1.5MB warning / 3MB error initial).
- Пагинация: API отдаёт только `hasMore` без total — `total` для nz-pagination имитируется в `pages/catalog` (см. комментарий в коде).
- Каталог всегда ходит через `/api/v1/search/publications` (backend сам отдаёт browse-запросы в SQLite). `/api/v1/libraries/publications` — админский endpoint, из UI каталога не использовать.
- Обложки: `/api/v1/publications/cover` отвечает **204 без тела**, если обложки нет (не 404 — чтобы `<img>` не засорял консоль). На 204 браузер может не вызвать `error` у `<img>`, поэтому компоненты проверяют `naturalWidth` в `(load)` (см. `publication-card`, `publication`).
