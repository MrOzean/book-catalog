# AGENTS.md — UI-конвенции, темы и грабли

Общие правила для всех файлов UI: Angular-конвенции, дизайн-токены и темы, адаптивность, особенности zorro и накопленные грабли. Стек, команды и карта модулей — в [web/AGENTS.md](../AGENTS.md).

## Структура shell и `src/app/`

```text
app.ts|html|scss|spec        — корневой shell (topbar, язык, пользователь, router-outlet);
                               навигация только для authenticated (гостю — логотип и язык),
                               селект языка в topbar — ТОЛЬКО для гостей (авторизованные
                               меняют язык в профиле); в open mode вместо имени/logout —
                               иконка-ссылка на /profile (там настройки интерфейса);
                               кнопка «Войти» скрыта на /login; после загрузки сессии
                               применяет язык из профиля (user-settings); запускает
                               VersionCheckService и показывает баннер «доступна новая
                               версия UI» между topbar и контентом; на /read shell
                               переключается в full-bleed (класс shell--reader:
                               flex-колонка на паре 100vh → 100dvh без полей —
                               без vh-фолбэка браузеры без dvh схлопывали
                               flex-цепочку (stage абсолютный, своей высоты нет),
                               а одиночный 100vh у body/:host давал пустую
                               полосу под читалкой при показанной адресной
                               строке; контент тянется
                               flex'ом), а topbar не рендерится вовсе — у читалки
                               свой хром
app.config.ts                — провайдеры: http+interceptor, router, zorro icons/i18n, transloco
app.routes.ts                — lazy loadChildren по модулям; защищённые роуты под authGuard
api/generated/               — swagger-gen клиенты. НЕ РЕДАКТИРОВАТЬ и не писать свои:
                               перегенерация `npm run api:generate` (из ../docs/swagger.json,
                               запускается автоматически в prebuild)
```

## Конвенции

- **Префикс селекторов — `bc`** (Book Catalog): `bc-data-table`, `bc-root` и т.д.; задан в angular.json.
- **Компонент = папка**: `name.ts` + `name.html` + `name.scss` + `name.spec.ts` (+ ассеты при необходимости). Без inline template/styles. Суффиксы `.component` не используем.
- **Таблицы — только через `bc-data-table`**.
- **Цвета/шрифты/радиусы — только дизайн-токены из styles.scss** (`var(--color-*)`, `var(--font-display)`, `var(--radius-card)`), ни одного hex в стилях компонентов. **Темы приложения** (white/sepia/dark/black-OLED/custom): блоки `[data-theme='...']` с переопределением токенов в `src/themes.scss` (подключён в angular.json после styles.scss), custom — инлайн-переменные на `<html>` из ThemeService (muted/border/code выводятся color-mix'ом из трёх базовых цветов). Нейтральные цвета zorro (фоны/рамки/текст — variable-сборка выносит в переменные ТОЛЬКО палитру `--ant-primary-*` и статусы, остальное статика под светлую тему) переопределены в themes.scss ГЛОБАЛЬНО значениями `var(--color-*)` — без скоупа по теме: в светлой токены ≈ дефолтам, в тёмных темнота приходит через токены. Скоуп `[data-theme-scheme='dark']` НЕ использовать для этого: Blink запускает `transition: all` свежевставленных при SPA-навигации элементов от «до-сменного» значения по статике zorro — скоупленные правила давали вспышку «светлый → тёмный» на каждом переходе (data-theme-scheme сервис всё равно ставит — задел). Три связанные грабли там же: класс типа кнопки (ant-btn-default/…) nz-button ставит ПОСЛЕ первой отрисовки — голая кнопка красится правилом `.ant-btn:not([class*='ant-btn-'])` + у .ant-btn убран background из transition-property; маска nz-spin (`::after` контейнера) у zorro белая — перекрашена в --color-background; :disabled кнопок — в токены, НО только не-text/link (бокс с рамкой на бесфоновых text-кнопках читалки выглядел «странной обводкой» — им отдельное правило: transparent + muted); у .ant-btn из transition-property убраны и background, и border-color (анимированная рамка голая→text-кнопка — та же вспышка). Ещё одна: правила СОСТОЯНИЙ zorro часто специфичнее базовых (`tr.ant-table-row:hover>td`, `.ant-select-item-option-*:not(.ant-select-item-option-disabled)`, `.ant-switch-checked`) — наши переопределения обязаны ЗЕРКАЛИТЬ их селекторы, иначе проигрывают специфичностью (белый hover строки) или побеждают там, где не должны (общий `.ant-switch` перекрашивал и включённый — только `:not(.ant-switch-checked)`). Анти-FOUC: инлайн-скрипт в index.html применяет тему до загрузки Angular, дублирует `ThemeService.apply` — держать синхронно; фон `<html>` всегда инлайн (THEME_BACKGROUNDS у встроенных, background у custom) — закрашивает страницу до прихода CSS и в overscroll, жёсткий «всем чёрный» не годится: вспышка станет чёрной у светлой темы. zorro подключён variable-сборкой (`ng-zorro-antd.variable.min.css`), акцентные цвета компонентов замкнуты на токены через `--ant-*` в styles.scss.
- **Адаптивная вёрстка — только CSS-медиазапросы** (formFactor из device.service для вёрстки не используем). Шкала брейкпоинтов: **768px** — мобильный/планшетный расклад (topbar: навигация второй строкой с горизонтальным скроллом; сетки; тулбар каталога), **576px** — узкий телефон (тонкая подгонка, мелкие карточки). Новые медиазапросы — на этих двух значениях. Глобальные правила в styles.scss: кламп `.ant-drawer-content-wrapper`/`.ant-modal` к вьюпорту (nzWidth задаётся инлайном и без клампа вылезает за экран), горизонтальный скролл `.ant-table-content` + `min-width: 640px` у таблицы на ≤768px (одного скролла мало: table с width:100% предпочитает сжать колонки, и строки вырастают в «колодец» на несколько экранов; у пустой таблицы min-width сброшен через `:has(.ant-table-placeholder)` — класс `.ant-table-empty` zorro 22 НЕ ставит — иначе пустая таблица даёт скролл за шапкой), на ≤576px у nz-pagination скрыты номера страниц (остаются стрелки). Пустое состояние таблиц рисует САМ bc-data-table блоком под таблицей (`.data-table__empty` с нижней рамкой), а штатный плейсхолдер zorro скрыт стилем: его colspan вычисляется по content-query NzTheadComponent, но thead рендерится через ngTemplateOutlet (tr во вложенном embedded-view, query его не видит) → colspan не выставляется и «пусто» жмётся в первую колонку; CSS-растяжение не лечит — block-tbody внутри display:table оборачивается анонимной ячейкой шириной в первую колонку. Медиаправило `.shell` пишется с `:not(.shell--reader)`: оно позже `.shell--reader` в файле при той же специфичности и перебивало бы full-bleed читалки. Радиогруппы-«прессы» (nz-radio-button) — только через `bc-radio-group`: при переносе на несколько строк компонент сам разъединяет кнопки в чипы по факту переноса, без `::ng-deep` и медиазапросов в страницах.
- **Импорты**: через границы (`api`, `services`, `ui`, `modules`) — alias `@app/*`; внутри своего модуля — относительные.
- Standalone-компоненты (standalone по умолчанию, без `standalone: true` в декораторе), **всегда `changeDetection: ChangeDetectionStrategy.OnPush`**, `inject()`, signals (`input()`/`output()`/`computed()`), новый control flow (`@if/@for`). Из-за OnPush мутации только через signals — plain-поля допустимы лишь под шаблонными событиями (ngModel и т.п.).
- Все состояния страницы каталога — в query-параметрах URL (постоянные ссылки), парсинг в `catalog-query.ts` чистыми функциями.
- **Возврат на место (view state)**: страницы не пишут restore-логику руками — используют `ViewStateLocator` (`services/navigation/view-state-locator.ts`) с `parse`/`toParams`/`keyOf`; для страниц только со скроллом — `ScrollViewStateLocator`. Локатор сам восстанавливает снимок из `ViewStateService` при пустом URL через `replaceUrl`, отбрасывает эхо своей навигации, отдаёт `restoredQuery`/`extra` (`infinitePages`) и `finishScrollRestore()`, сохраняет query+queryKey+scrollY. Явные query-параметры URL всегда важнее снимка; режимы `none/menu/always` — в `ViewStateService` (`menu` очищает снимок при клике по меню, `always` возвращает его и в том же разделе через `onMenuNavigate`/`consumeMenuRestore`). Ссылки на карточку публикации передают `returnTo` (текущий внутренний URL с query) через `services/navigation/return-url.ts`; кнопка «Назад» на публикации возвращается туда, где реально находится источник (полка/список/страница/каталог), используя `NavigationHistoryService.matchesPrevious()` для выбора между `Location.back()` и переходом по цели, и только без `returnTo` падает в каталог со снимком `viewState.savedQuery('catalog')`.
- **API — только через сгенерированные сервисы** (`api/generated/services/*`). `OpenAPI.BASE = ''` выставлен в `app.config.ts` — запросы same-origin (dev-proxy → Go, cookie-сессии работают); в тестах без `app.config` его нужно выставлять вручную. Обложки/скачивание — прямые URL из `services/format.ts`.
- **UI-kit — NG-ZORRO**, велосипеды не изобретаем. Используемые иконки регистрируются в `APP_ICONS` в `app.config.ts` (иначе NzIconService тянет svg по HTTP). В v22 вместо `nz-input-group` — `nz-input-wrapper` + `nzInputPrefix`.
- **Подтверждения деструктивных действий — только через `bc-confirm`** (`ui/confirm/`): по умолчанию «Авто» — popconfirm на устройствах с мышкой и модальный диалог на сенсорных; пользователь может принудительно выбрать «Попап» или «Модальное окно» в профиле (режим применяется сразу). Новые `nz-popconfirm`/подтверждающие `nz-modal` не заводим; для подтверждения, где экран должен всегда оставаться модальным (например, ввод точного имени библиотеки), допустима отдельная модалка. Аннотации чтения и очистка библиотеки подтверждения не запрашивают намеренно.
- **`nzSize="small"` у кнопок не использовать, если рядом стоят инпуты/селекты обычного размера** — кнопка 24px рядом с контролом 32px даёт «лесенку» высоты в одном ряду. Либо все контролы группы small (как панель действий выбора), либо все default.
- **i18n — Transloco 9** (для Angular ≥20; стоит 9.0.0-alpha, stable 8.x несовместим по peer deps). Все строки — ключи в `public/i18n/ru.json` и `en.json` (оба файла всегда синхронно), в шаблонах `| transloco`, локаль zorro переключается в `LanguageService.setLanguage`. **Даты в шаблонах — только через `| bcDate`** (`services/i18n/date.pipe.ts`): штатный `| date` запоминает `LOCALE_ID` при создании и не пересчитывается при смене языка.

## Особенности

- **nz-table с серверными данными требует `[nzFrontPagination]="false"`** (иначе молча режет
  `nzData` до `nzPageSize=10`) — поэтому таблицы рендерятся только через `bc-data-table`,
  где это зашито; голый nz-table в страницах не заводим.
- nz-table перекладывает `nzData` в свой RxJS-конвейер → в тестах после изменения items
  нужен второй цикл CD (`detectChanges` + `await tick()` + `detectChanges`).
- Фильтры таблиц — через `bc-filter-drawer` (кнопка со счётчиком + drawer
  «черновик/Применить/Сбросить»), чипы активных — отдельным `bc-filter-chips` в слоте
  `[dataTableFilters]` под шапкой таблицы (обёрнутым в `@if (chips().length)`, чтобы
  пустой слот не давал лишний gap); состояние фильтров страница хранит в query-параметрах URL
  (см. `pages/jobs`: `parseJobsFilters` чистой функцией, применение через router.navigate).
- Общие строки (refresh/retry/cancel/loadError/пагинация/плотность) — в неймспейсе
  `common.*` i18n-файлов, секционные ключи заводим только для специфичного текста.
- `npm run build` перезаписывает `internal/webui/dist` — после него Go-бинарник нужно пересобрать, а запущенный dev-инстанс (`go run`) отдаёт СТАРЫЙ встроенный UI до перезапуска. Осторожно: `go run` плодит процессы — перед проверкой в браузере убеждаться, что порт 8080 не держит старый инстанс.
- Бюджеты бандла в `angular.json` подняты под zorro css (~1.5MB warning / 3MB error initial).
- Пагинация: API отдаёт только `hasMore` без total — `total` для nz-pagination имитируется в `pages/catalog` (см. комментарий в коде).
- Каталог всегда ходит через `/api/v1/search/publications` (backend сам отдаёт browse-запросы в SQLite). `/api/v1/libraries/publications` — админский endpoint, из UI каталога не использовать.
- Обложки: рендерятся только через `bc-cover` — голый `<img src>` не используем, т.к. браузер не отменяет такие запросы при уходе со страницы. `bc-cover` грузит blob через HttpClient (отписка отменяет запрос), по умолчанию ждёт видимости (IntersectionObserver, замена `loading="lazy"`; `eager` — грузить сразу). `/api/v1/publications/cover` отвечает **204 без тела**, если обложки нет — пустой blob трактуется как «нет обложки», показывается проецируемый плейсхолдер. В тестах jsdom не имеет IntersectionObserver и URL.createObjectURL — стабы см. в `cover.spec.ts`.

## Грабли (накопано на практике, проверять при правках UI)

- **Инкапсуляция спроецированного контента.** Стили компонента не достают до ng-content-проекций (чужой ngcontent-атрибут на конечном селекторе): `data-table` держит слот действий в собственной обёртке `data-table__actions-slot`, `bc-select`/`bc-input` растягивают контрол через `display: flex; flex-direction: column` на СВОЕМ div (ни одного стиля на спроецированном элементе).
- **CDK-оверлеи живут в `<body>`.** Дропдауны/модалки/ng-deep: без `::ng-deep` селектор требует ngcontent-атрибут на элементе оверлея и молча не матчится (класс дерева жанров, тултипы). Специфичность `[_nghost] .class` (0-2-0) проигрывает zorro (0-3-0) — или длиннее селектор, или `!important`.
- **Стекинг плавающего лейбла.** Лейбл `bc-select`/`bc-input` должен перекрывать рамку контрола: `isolation: isolate` на обёртке + `z-index` лейбла, иначе витрина (nz-input-wrapper) перекрывает его вне зависимости от здравого смысла. Белая подложка лейбла на белом поле визуально «тонет» (читается как «под инпутом») — подложка только `--color-field`.
- **nz-input-wrapper с префиксом** (иконка): лейбл сдвигаем из потребителя через `:host ::ng-deep` с ancestor-классом (равная специфичность решается порядком в бандле — не полагаться).
- **Эмиттеры zorro чувствительны к регистру:** у дерева `nzCheckboxChange`, а не `nzCheckBoxChange` . Внутри оверлеев (модалки) не искать контролы через viewChild — брать данные из событий (`nzCheckedKeysChange` отдаёт весь список ключей с каскадом).
- **Позиция дропдауна CDK** считается до применения `nzDropdownStyle` (меряет неограниченную высоту, ставит «наверх», верх обрезается вьюпортом). Для больших списков — не дропдаун, а модалка (bc-genre-select).
- **flex на контроле внутри обёртки с плавающим лейблом** (`bc-select`/`bc-genre-select` — column-флекс): `flex-basis` голого nz-select задаёт ВЫСОТУ поля, а не ширину. Раскладочные flex-свойства вешать только на обёртку (прямого ребёнка флекс-контейнера, селектор `>`), внутреннему контролу — максимум width/min-width.
- **`cdk-global-scrollblock`** (BlockScrollStrategy дроверов/модалок) рисует нерабочий скроллбар-заглушку — прячем `overflow-y: hidden !important` в styles.scss.
- **`:host { display: contents }` + `<nz-modal>` + flex `gap` родителя.** Пустой хост `<nz-modal>` (`template: ''`, оверлей монтируется в `body` через CDK Overlay) при `display: contents` тулбара становится прямым flex-элементом страницы и создаёт лишние полосы `gap` после тулбара. Лечится `nz-modal { display: none; }` в стилях тулбара (см. `catalog-toolbar.scss`, `comic-toolbar.scss`).
- **Hover-рамки zorro** идут через палитру `--ant-primary-5/7`, трек и ручка nz-slider — через `--ant-primary-3/4`, фокус-кольца (ручка слайдера, радиокнопки) и прочие акценты — через `--ant-primary-color(-active)-deprecated-*` (t/l/f/d-варианты; дефолт голубой) — мост в styles.scss обязан переопределять всю эту семью, не только `--ant-primary-color-hover`.
- **Плавающий лейбл, детект заполнения:** nz-select — `:has(.ant-select-selection-item)`; input — `:placeholder-shown`, поэтому у инпута внутри `bc-input` обязателен `placeholder` (хотя бы `" "`). Плейсхолдер у оборачиваемого контрола не задаём — дубль с лейблом.
- **nz-badge со счётчиком:** центр бейджа ставим на угол (`[nzOffset]="[0, 0]"`), отступ резервируем на ХОСТЕ nz-badge (`margin-right`), не на кнопке внутри — иначе бейдж якорится к углу пустого места.
- **`viewChild('#ref')` на компоненте zorro** возвращает экземпляр компонента (в Ivy `#ref` на компоненте — это директива, а не DOM-узел): для `ResizeObserver`/замеров DOM нужен `viewChild('ref', { read: ElementRef })` (см. `bc-radio-group`). В зоналес-тестах zorro-контролы обновляют хост-биндинги следующим тиком планировщика (~rAF в jsdom) — `settle` с `setTimeout` + `TestBed.tick()`, а поля хоста-сигналы (мутация plain-полей хоста зоналес-планировщик не будит).
