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
  density.service.ts         — глобальная плотность таблиц (comfortable/compact, localStorage,
                               data-density на <html>; отступы — токены в styles.scss)
  format.ts                  — formatBytes, coverUrl, downloadUrl

ui/                          — переиспользуемые компоненты без бизнес-логики модулей
  data-table/                — ЕДИНСТВЕННЫЙ способ рендерить таблицы: заголовок с действиями
                               и переключателем плотности, состояния error/empty, слоты
                               [dataTableActions]/[dataTableFilters], шаблоны #head/#row,
                               пагинация трёх режимов (total → nz-pagination, только
                               hasMore → «Назад/Вперёд», ничего → без пагинации).
                               nzFrontPagination=false зашит внутри
  filter-drawer/             — узел фильтрации таблиц: кнопка «Фильтры» со счётчиком,
                               чипы активных (снятие мгновенное), drawer с ng-content
                               контролами и футером «Сбросить/Применить» (черновик)
  cover/                     — обложка публикации: загрузка blob'ом через HttpClient
                               (отмена запроса при уничтожении компонента, object URL
                               с revoke), lazy-старт по IntersectionObserver,
                               спиннер на время загрузки, плейсхолдер — проецируемый
                               ng-content; output (gone) — API ответил 410 Gone
                               (файл пропал с диска): карточка показывает бейдж
                               «нет файла», страница публикации — статус missing
                               и прячет скачивание; cover-loader.ts — очередь с
                               лимитом одновременных загрузок (4), чтобы обложки
                               не забивали пул из 6 соединений браузера и не
                               блокировали API-запросы; cancelPending() гасит все
                               активные и ожидающие загрузки — страница каталога
                               вызывает его при старте загрузки новой порции,
                               т.к. старые карточки живут до прихода данных
  publication-card/          — карточка книги (обложка, авторы, серия, бейджи)
  search-input/              — строка поиска с debounce, синхрон с внешним value
  suggest-input/             — мультизначное поле фильтра: nz-select в режиме tags
                               с серверными подсказками (/search/filters), debounce +
                               switchMap отменяет устаревшие запросы; Enter со свободным
                               текстом добавляет тег; valuesChange — нормализованный
                               список (трим, без пустых и дубликатов); без field —
                               просто tags-ввод (например, ISBN)
  filter-chips/              — чипы активных фильтров (nz-tag closeable)

modules/                     — смысловые блоки = lazy chunks
  auth/    auth.routes.ts + pages/login/
  home/    home.routes.ts + pages/home/          — главная, список библиотек
  admin/   admin.routes.ts + admin-layout/ (локальная навигация, провайдер JobLauncher)
           + pages/libraries/ + pages/library/ + pages/jobs/
           job-launcher.ts — общий запуск фоновых задач (защита от повторного клика,
           success/409/error-сообщения); провайдер в AdminLayout, состояние общее
           для всех страниц админки
           /admin/libraries — CRUD источников (library-form.ts — чистые хелперы формы,
           правила полей повторяют валидацию backend), запуск импорта/reindex (409 → warning);
           /admin/libraries/:id — детали библиотеки: статистика (nz-statistic + skeleton
           на время загрузки), действия (импорт/reindex/доступность/очистка), удаление
           с подтверждением точным именем; generations/ и issues/ — секции на bc-data-table
           с серверной пагинацией (backend отдаёт total); эффект читает фильтры через
           untracked, чтобы page() не сбрасывал сам себя; очистка через nz-popconfirm;
           issues фильтруется по поколению (кнопка «Ошибки» в строке поколения →
           input generationId, чип в слоте [dataTableFilters]);
           /admin/jobs — список задач с polling (setTimeout-цепочка только пока есть
           активные задачи, JOBS_POLL_INTERVAL_MS) и живыми счётчиками импорта
           (/libraries/import/status). Realtime в backend нет — только polling.
           Роут /admin защищён adminGuard, пункт меню виден по authStore.isAdmin()
  catalog/ catalog.routes.ts + pages/catalog/ + pages/publication/ + pages/facets/
           /catalog, /catalog/authors, /catalog/series, /catalog/:id
           catalog-query.ts — модель состояния каталога из query-параметров URL
           (текстовый поиск без явного sort ранжируется по релевантности:
           sort=relevance, order всегда desc)
           facets — общая страница авторов/серий (route data facet), алфавитная
           навигация: буква = match=prefix, строка поиска = match=contains
           расширенные фильтры каталога: API принимает OR-списки повторением
           query-параметра, URL каталога повторяет эту схему (genre=sf&genre=fantasy).
           Библиотека (список из /api/v1/libraries, кэш в CatalogFacetValues),
           формат и язык — мультиселекты (nzMode="multiple", nzMaxTagCount=1,
           пустой выбор = без фильтра); автор/серия/ключевые слова —
           bc-suggest-input (tags + серверные подсказки), ISBN — тот же
           suggest-input без field (свободные теги),
           год — диапазон yearMin/yearMax (пара nz-input-number «от/до»,
           сдвиг границы подтягивает вторую, чтобы не словить 400),
           рейтинг — nz-select «от N и выше» (ratingMin); все — в URL + чипсы
           (у списочных фильтров чипс на каждое значение, id «ключ:значение»).
           Жанр — nz-tree-select с чекбоксами (nzCheckable + nzMultiple +
           nzCheckStrategy="child": в модель попадают только коды жанров,
           чекбокс группы выбирает всех её детей) по справочному дереву
           genreTree из i18n (24 группы/275 жанров FB2-Флибусты, ru/en в одной
           структуре); группы раскрываются и ищутся, значениями не являются.
           GenreDictionary (providedIn root) — единая точка доступа
           к дереву: nodesPresent() для фильтра, name() для отображения
           (страница публикации, чипсы). Дерево обрезается до жанров
           каталога: CatalogFacetValues фоном кэширует /search/filters
           (languages limit=100, genres limit=2000 — бэкенд
           MaxFilterValueLimit=2000). Скоуп подсказок/фасеток — facetLibraryId:
           один выбранный libraryId или глобально. Язык — мультиселект
           с поиском: список кодов с фасетки в порядке популярности
           (backend сортирует по числу книг — алфавитно НЕ пересортировывать),
           человеческие названия через language-names (Intl.DisplayNames +
           компактный фолбэк-карт для редких кодов, локальный словарь языков
           не тащим). Чипсы жанра/языка показывают локализованные названия,
           а не коды
```

Новые блоки (читалка, админка) — новая папка в `modules/` со своим `<name>.routes.ts`,
подключается в `app.routes.ts` через `loadChildren`. Сервисы, нужные только модулю, живут
внутри модуля; в `services/` — только общие.

## Конвенции

- **Префикс селекторов — `bc`** (Book Catalog): `bc-data-table`, `bc-root` и т.д.; задан в angular.json.
- **Компонент = папка**: `name.ts` + `name.html` + `name.scss` + `name.spec.ts` (+ ассеты при необходимости). Без inline template/styles. Суффиксы `.component` не используем.
- **Таблицы — только через `bc-data-table`**, голый nz-table в страницах не используем.
- **Цвета/шрифты/радиусы — только дизайн-токены из styles.scss** (`var(--color-*)`, `var(--font-display)`, `var(--radius-card)`), ни одного hex в стилях компонентов. Темы (white/gray/sepia/dark) появятся как блоки `[data-theme='...']` с переопределением токенов; zorro подключён variable-сборкой (`ng-zorro-antd.variable.min.css`), акцентные цвета компонентов замкнуты на токены через `--ant-*` в styles.scss.
- **Импорты**: через границы (`api`, `services`, `ui`, `modules`) — alias `@app/*`; внутри своего модуля — относительные.
- Standalone-компоненты (standalone по умолчанию, без `standalone: true` в декораторе), **всегда `changeDetection: ChangeDetectionStrategy.OnPush`**, `inject()`, signals (`input()`/`output()`/`computed()`), новый control flow (`@if/@for`). Из-за OnPush мутации только через signals — plain-поля допустимы лишь под шаблонными событиями (ngModel и т.п.).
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

## Кодировка файлов

Все файлы — **UTF-8 без BOM**. Правила работы с кодировкой на Windows (запрет правок через PowerShell, признаки mojibake, способ починки) — в корневом [AGENTS.md](../AGENTS.md#кодировка-файлов-windows). Кратко: файлы правим только edit/write-инструментами агента, после массовых правок проверяем `JSON.parse` и grep по `РЎ|С‚|в†|�`.

## Команды

```bash
npm start                 # dev-server :4200, proxy /api → 127.0.0.1:8080 (нужен запущенный Go backend)
npm run build             # api:generate + production build + sync в ../internal/webui/dist (go:embed)
npm run api:generate      # перегенерация клиента из ../docs/swagger.json
npx ng test --watch=false # тесты одним прогоном
```

## Особенности

- **nz-table с серверными данными требует `[nzFrontPagination]="false"`** (иначе молча режет
  `nzData` до `nzPageSize=10`) — поэтому таблицы рендерятся только через `bc-data-table`,
  где это зашито; голый nz-table в страницах не заводим.
- nz-table перекладывает `nzData` в свой RxJS-конвейер → в тестах после изменения items
  нужен второй цикл CD (`detectChanges` + `await tick()` + `detectChanges`).
- Фильтры таблиц — через `bc-filter-drawer` (кнопка со счётчиком + чипы + drawer
  «черновик/Применить/Сбросить»); состояние фильтров страница хранит в query-параметрах URL
  (см. `pages/jobs`: `parseJobsFilters` чистой функцией, применение через router.navigate).
- Общие строки (refresh/retry/cancel/loadError/пагинация/плотность) — в неймспейсе
  `common.*` i18n-файлов, секционные ключи заводим только для специфичного текста.
- `npm run build` перезаписывает `internal/webui/dist` — после него Go-бинарник нужно пересобрать, а запущенный dev-инстанс (`go run`) отдаёт СТАРЫЙ встроенный UI до перезапуска. Осторожно: `go run` плодит процессы — перед проверкой в браузере убеждаться, что порт 8080 не держит старый инстанс.
- Бюджеты бандла в `angular.json` подняты под zorro css (~1.5MB warning / 3MB error initial).
- Пагинация: API отдаёт только `hasMore` без total — `total` для nz-pagination имитируется в `pages/catalog` (см. комментарий в коде).
- Каталог всегда ходит через `/api/v1/search/publications` (backend сам отдаёт browse-запросы в SQLite). `/api/v1/libraries/publications` — админский endpoint, из UI каталога не использовать.
- Обложки: рендерятся только через `bc-cover` — голый `<img src>` не используем, т.к. браузер не отменяет такие запросы при уходе со страницы. `bc-cover` грузит blob через HttpClient (отписка отменяет запрос), по умолчанию ждёт видимости (IntersectionObserver, замена `loading="lazy"`; `eager` — грузить сразу). `/api/v1/publications/cover` отвечает **204 без тела**, если обложки нет — пустой blob трактуется как «нет обложки», показывается проецируемый плейсхолдер. В тестах jsdom не имеет IntersectionObserver и URL.createObjectURL — стабы см. в `cover.spec.ts`.
