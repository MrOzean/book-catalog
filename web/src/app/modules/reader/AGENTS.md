# AGENTS.md — Reader

Встроенная читалка `/read/:fileId?format=&publication=`. Общие правила репозитория — в [корневой](../../../../../AGENTS.md), стек и карта UI — в [web/AGENTS.md](../../../../AGENTS.md), UI-конвенции, темы и грабли — в [web/src/AGENTS.md](../../../AGENTS.md); здесь зафиксированы только границы и инварианты читалки.

Зарегистрированы `FoliateViewer` (FB2/EPUB) и `ComicViewer` (CBZ/CBR/CB7/ZIP/RAR/7z, первая версия). TXT/Markdown через общий `BookSourceResolver` конвертируются сервером в FB2, поэтому OPFS-ключ (`<fileId>.fb2`) и CFI относятся к результату конвертации. Вендоренный `foliate-js` и его патчи — только по `vendor/foliate-js/VENDORED.md`. PDF/DJVU в allowlist не добавлены.

## Архитектура

- `pages/reader/` — тонкая композиция shell: route, signals хрома, клавиатура и подключение компонентов. Не возвращать сюда HTTP, OPFS, CFI, таймеры прогресса или обработчики документов книги.
- `reader-session.ts` — lifecycle открытой книги: `source → viewer → restore`, навигация, TOC, прогресс, capabilities, retry/destroy.
- `reader-source.ts` — OPFS/network-загрузка, offline/error states, auto-download и отмена HTTP. Общие правила исходного/локального формата находятся в `@app/services/books/book-source-resolver`.
- `reader-progress.ts` — LWW-restore, debounce локальной записи, outbox и flush. Не интерпретирует локатор.
- `reader-contract.ts` — узкий `ReaderViewer`, нормализованные manifest/location/TOC и capability-интерфейсы. Не импортировать сюда типы vendor/конкретного viewer.
- `reader-viewer.registry.ts` — создаёт viewer на одно открытие через dynamic import. Не делать viewer root singleton.
- `reader-annotation-session.ts` — личные аннотации, popup state и связь с `ReaderTextAnnotationEngine`.
- `reader-search-session.ts` — состояние поиска по книге: debounce ввода, отмена устаревших запусков, результаты по главам, переходы по совпадениям, снятие подсветок. Не знает о формате и CFI.
- `reader-prefs.ts` — per-device настройки читалки. `reader-theme.ts` — общие палитры, chrome-цвета и шрифтовые стеки/`@font-face` для shell и превью. `annotation-types.ts` и `popup-layout.ts` не зависят от движка.
- `components/` — standalone OnPush-компоненты со своими HTML/SCSS/spec (`reader-search-drawer` — поиск по книге). `viewers/` — форматные реализации и их feature-контроллеры.
- `services/reading/reader-position.ts`, `reader-annotations.ts`, `reader-locator.ts` — общие local-first stores и типы, используемые также SyncGateway. `services/books/` владеет файловым источником, а не viewer'ами.

Направление зависимостей:

```text
pages → session/registry → viewer contract → конкретный viewer
shell/services ↛ vendor/foliate-js и конкретные viewer'ы
viewer → собственные адаптеры; viewer ↛ другой viewer
```

`readable-formats.ts` остаётся лёгким: его используют каталог, главная и полки. Не импортировать в него registry или код движка. Ссылку `/read` строить через `readerLink`, без второй реализации allowlist.

## Локаторы и синхронизация

- `ReaderLocator` — JSON-object с непустым `type`; остальные поля непрозрачны для shell, кэша, SyncGateway и backend.
- CFI создаёт и разбирает только Foliate-адаптер. Для PDF/page-based и comic нельзя подменять локатор строкой CFI.
- Неизвестный валидный locator сохраняется в кэше, даже если открытый viewer показать его не может.
- Старые документы с `cfi` читаются как `{type:'cfi',cfi}`. Новые CFI-записи временно содержат `locator` и legacy `cfi`; при смене типа устаревшее `cfi` удаляется.
- LWW — по `updatedAt` с device tie-break. Победившая серверная позиция записывается локально с ИСХОДНЫМ `updatedAt`.
- Конфликт push/pull не двигает открытую книгу. Назад по книге — валидная новая позиция, не max(fraction).
- Локальная запись debounce 500 мс, outbox — 5 с; при уходе обязателен flush + `syncNow`.
- Аннотации сохраняют клиентский UUID, tombstones и offline retry. Highlight→note и входящие pull-изменения не должны теряться.
- `LOCAL_DB_VERSION` увеличивается только при добавлении object store или индекса, не при добавлении полей документа.

## Lifecycle и ресурсы

- Каждое открытие имеет `AbortController` и generation token. Retry/destroy отменяет предыдущее открытие; устаревший результат не меняет state.
- Таймаут `Promise.race` сам по себе отменой не является: после ошибки частично созданный viewer уничтожается.
- Viewer/контроллеры обязаны освобождать timers, subscriptions, workers, canvas/bitmap, object URLs и page caches.
- Online и OPFS/offline используют один viewer. Для больших форматов нужна осмысленная source strategy, а не автоматическая материализация всего документа и всех страниц в память.
- Для comic/PDF/DJVU page cache и prefetch обязаны быть ограничены. Не копировать неограниченный cache из апстримного `comic-book.js`.

## Foliate

- `viewers/foliate/foliate-engine.ts` владеет `<foliate-view>`; `foliate-viewer.ts` преобразует его в общий контракт. `foliate-input.ts` — click/wheel/swipe/edges, `book-styles.ts` — CSS документа книги, `cfi-progress.ts` — CFI-only прогресс.
- Вендоренный код в `vendor/foliate-js` не редактировать. Коммит, локальные патчи и обновление — только по [VENDORED.md](vendor/foliate-js/VENDORED.md).
- Наличие `fixed-layout.js`/`comic-book.js` НЕ означает поддержку comic: текущие text styles, overlayer и CFI рассчитаны на paginator. Комиксы открывает только `ComicViewer` (вендоренный `comic-book.js` не используется — его кэш не ограничен).

## ComicViewer (`viewers/comic/`)

- Форматы `cbz`/`cbr`/`cb7`/`zip`/`rar`/`7z` из `BOOK_SOURCE_FORMATS` открываются как `localFormat='cbz'` (для CBR/CB7/RAR/7z `convert=cbz` при явном скачивании в OPFS).
- Источник: если `<fileId>.cbz` есть в OPFS — читается локально (`comic-archive.ts`: центральный каталог ZIP + нативный `DecompressionStream('deflate-raw')`, архив в память не грузится). Иначе онлайн `ReaderSourceService` загружает только манифест `/api/v1/comics/manifest` (`source.remote=true`, без скачивания архива и без регистрации в `autoDownloadOnRead`), а страницы подгружаются по одной через `HttpClient` с `responseType: 'blob'` (`/api/v1/comics/page`; сгенерированный `getApiV1ComicsPage` для бинарных данных не использовать — он типизирован как `string`).
- Кэш `ComicPageCache`: ограниченный LRU на 8 object URL + prefetch соседних ±2 страниц, отмена in-flight запросов при перелистывании/уничтожении через `AbortController`.
- Режимы: single/double (`prefs.columns`), направление `auto/ltr/rtl` (`prefs.comicDirection`, RTL меняет порядок страниц в развороте и зоны `goLeft/goRight`), вписывание `screen/width/height/original` (`prefs.comicFit`), постранично или непрерывная лента webtoon (`prefs.flow`). Настройки — в секции `comicLayout` общего дровера настроек.
- Локатор `{type:'page',page,total}`, `fraction=(page+1)/total` (на последней странице 1.0 ≥ 0.98 → автостатус «прочитано»). Закладки страниц работают через `textAnnotations`-адаптер (подсветки текста нет). На последней странице при наличии `nextIssueFileId` оболочка показывает кнопку перехода к следующему выпуску (переоткрытие сессии по смене `fileId` в маршруте).
- Scrolled paginator использует локальные патчи `scrollBy`, `atStart/atEnd`, fraction/seek. Переход главы на краю — осознанный дополнительный жест, не auto-advance.
- События не всплывают через iframe: обработчики вешаются на документ каждой секции. Click в paginated переводится во viewport родителя через `frameElement`; внешние margin clicks обрабатываются на stage.
- Сохранять подавление click после swipe, выделение текста, быстрый flick и RTL `goLeft/goRight`.
- Popup-view сноски вставляется в постоянный DOM host ДО `goTo`; перенос/пересоздание iframe перезагружает его. Сноска и нижний лист используют палитру книги и chrome-переменные.
- Overlayer пересоздаётся при смене секции: реестр аннотаций перерисовывается на `create-overlay`. Закладки в тексте не рисуются.
- Фоновая картинка находится на внешнем контейнере; документ книги при ней прозрачен. Custom fonts sanitизируются, в iframe инжектируется только выбранный шрифт, в parent preview — все загруженные.

## Оболочка, настройки и аннотации

- Шапка: `full` (с подписью «Назад»), `compact`, `hidden` (hot-зона сверху + overlay-шапка). При не-full футере процент прогресса живёт в шапке.
- Футер: `full` (seek-слайдер и кнопки), `bar` (тонкая полоса), `off`. Слайдер в футере перекрашивается от `--reader-chrome-accent`: иначе акцент приложения нечитаем на палитре книги.
- Темы книги: light/sepia/dark/custom; у custom свои цвета и необязательная фон-картинка (`tile`/`cover`). Картинка рисуется на контейнере читалки и листах, не в документе книги. Цвета панелей: chrome `app`/`book`/`transparent` + необязательные `chromeColor`/`chromeAccent`; пустое значение = авто из палитры книги. Дроверы остаются в теме приложения.
- Типографика: встроенные системные стеки, системный шрифт по имени, загруженные локально шрифты (`custom:<id>` до 5 МБ, dataURL per-device). В iframe книги инжектируется только выбранный `@font-face`, все загруженные — в родительский документ для превью. Имена/URL санитизируются в `reader-prefs`. Удаление загруженного шрифта подтверждается через `bc-confirm` (popconfirm на мышке, modal на сенсоре; см. `web/src/AGENTS.md`).
- Настройки per-device; на телефоне дефолт — `scrolled + compact header + bar footer`. Ввод: click/wheel/swipe переключаются независимо, при открытом дровере/модалке клавиатура книгу не листает.
- Аннотации: гостю UI недоступен; bookmarks/highlights/notes пишутся мгновенно в общий `ReaderAnnotationsStore`, синхронизация фоновая. Удаление синхронизированной записи — tombstone, неотправленной — удаление из кэша/outbox. Входящий pull обновляет открытую книгу через `onDidApply`.
- Выделение: `selectionchange` debounce, Range→локатор через capability, excerpt ≤500 символов. Popup — floating с клампингом по измеренным размерам или нижний лист. `mousedown` на popup гасится, чтобы не схлопнуть выделение. Клик по highlight открывает peek; guard `peekOpenedAt` не даёт открывшему клику сразу закрыть его.
- Закладка ставится на текущий локатор с excerpt из главы/названия; повторное нажатие снимает по точному совпадению. Дописывание текста к highlight переводит его в note. Drawer группирует по разделам в порядке книги либо по дате; переход закрывает drawer.

## Поиск по книге

- Клиентский (capability `search` у `ReaderViewer`, `ReaderSearchEngine` в `reader-contract.ts`): работает офлайн и для гостей, серверного API/индекса сейчас нет. Запрос/результаты сериализуемы (`ReaderLocator`, номер раздела, `fraction` — доля книги до совпадения, сниппет) — задел под будущий серверный провайдер. В результатах дровера — сниппет (до 3 строк, совпадение в сниппете обрезается до 200 символов) и процент позиции.
- Заголовок главы в списке результатов (`h3.search__group-title`) — обязательно одна строка с `text-overflow: ellipsis` и полным названием в `title`: названия из оглавления бывают огромными и без ограничения занимают полдровера.
- Чекбоксы опций в дровере — вертикальная колонка с выровненным левым краем: у соседних `.ant-checkbox-wrapper` гасится zorro-шный `margin-left` (иначе «лесенка»).
- `viewers/foliate/foliate-search.ts` использует вендоренные `text-walker.js`/`search.js` (не редактируя их); regex-режим — собственный матчер по тем же текстовым узлам. Ветка `matchDiacritics` в апстримном `simpleSearch` падает на совпадении в конце текста — закрывается сентинелом в конце склеенной строки.
- CFI и conversion в `ReaderLocator` — только в адаптере foliate. Область «Текущая глава» получает `sectionIndex` из `ReaderSession.currentSectionIndex()` на момент запуска поиска. Доля совпадения считается по весам разделов и смещению текстового узла (индекс строится один раз на главу), как у `fractionOfCFI`.
- Подсветка поиска живёт в `FoliateEngine` отдельно от пользовательских аннотаций: ключ в overlayer'е начинается с апстримного `foliate-search:`, поэтому view.js не эмитит по нему `show-annotation` (клик не открывает попап). Все совпадения — мягкая заливка, текущее — контрастнее с обводкой. Перерисовка на `create-overlay`; `clearSearchHighlights` снимает всё.
- `ReaderSearchSession`: debounce 250 мс, отмена предыдущего запуска через `AbortController` + generation (`runId`), постепенное накопление групп, `next`/`prev` по кругу, `selectMatch` закрывает дровер, но оставляет поиск активным (подсветка сохраняется); `clear()` (крестик, подложка, Esc) сбрасывает запрос, результаты и подсветки. Состояние не персистится и не синхронизируется.
- Клавиатура: `Ctrl/Cmd+F` открывает поиск (закрывая конкурирующие дроверы), `Enter`/`Shift+Enter` в поле и при активном поиске вне интерактивных элементов — следующее/предыдущее, `Esc` — очистка. При открытом дровере стрелки/пробел не листают книгу.

## UI и бюджеты

- Компонент владеет своими стилями. Цель — менее 4 КБ на компонентный SCSS; error budget 8 КБ не поднимать и не обходить глобальным CSS.
- Сохранять full-bleed `100vh → 100dvh` flex-цепочку и абсолютный stage.
- Общий shell не содержит веток `format === 'pdf'`/`'cbz'`. Кнопки, настройки и аннотации управляются через `capabilities`.
- Типографика — Foliate capability; общие header/footer/chrome/input настройки не смешивать с будущими zoom/fit/webtoon.
- Popup аннотаций сам измеряет размеры и клампится через `computePopupLayout`; высота overlay-шапки учитывается в `topInset`.

## Добавление нового viewer

1. Реализовать узкий `ReaderViewer` и объявить capabilities; специальные возможности оформить отдельным capability-интерфейсом.
2. Добавить lazy-запись в registry и форматные настройки, не меняя общий shell.
3. Определить online/offline source strategy и форматный locator.
4. Реализовать cancellation, generation safety и полный cleanup.
5. Ограничить page cache/prefetch; проверить worker/WASM/decoder assets в `ngsw-config.json`.
6. Пройти общий contract test suite, offline и memory acceptance.
7. Только после готовности добавить формат в `BOOK_SOURCE_FORMATS`/`READABLE_FORMATS`.

TXT и Markdown отдельных viewer'ов не требуют: resolver конвертирует их в FB2 (`localFormat=fb2`, OPFS `<fileId>.fb2`).

## Проверка

```bash
npx ng test --watch=false
npx ng build --configuration production
```

Production build обязателен для style budgets и lazy-chunks. После `npm run build` перезаписывается встроенный `internal/webui/dist`: Go-бинарник нужно пересобрать и перезапустить.

Обязательная ручная регрессия при изменении Foliate: FB2/EPUB/TXT/MD, online/offline, mobile/desktop, настройки и шрифты, TOC, история, сноски, закладки/выделения/заметки, LWW и продолжение чтения.

Файлы — UTF-8 без BOM; правки через agent edit/write или Node с явным UTF-8, не через PowerShell text cmdlets. Комментарии и документация — на русском.
