# AGENTS.md — Reader

Встроенная читалка `/read/:fileId?format=&publication=`. Общие правила репозитория — в [корневой](../../../../../AGENTS.md), стек и карта UI — в [web/AGENTS.md](../../../../AGENTS.md), UI-конвенции, темы и грабли — в [web/src/AGENTS.md](../../../AGENTS.md); здесь зафиксированы только границы и инварианты читалки.

Зарегистрированы `FoliateViewer` (FB2/EPUB) и `ComicViewer` (CBZ/CBR/CB7/ZIP/RAR/7z, первая версия). TXT/Markdown через общий `BookSourceResolver` конвертируются сервером в FB2, поэтому OPFS-ключ (`<fileId>.fb2`) и CFI относятся к результату конвертации. Вендоренный `foliate-js` и его патчи — только по `vendor/foliate-js/VENDORED.md`. PDF/DJVU в allowlist не добавлены.

## Архитектура

- `pages/reader/` — тонкая композиция shell: route, signals хрома, клавиатура и подключение компонентов. Не возвращать сюда HTTP, OPFS, CFI, таймеры прогресса или обработчики документов книги.
- `reader-session.ts` — lifecycle открытой книги: `source → viewer → restore`, навигация, TOC, прогресс, capabilities, retry/destroy.
- `reader-source.ts` — OPFS/network-загрузка, offline/error states, автосохранение по политике хранения (`StoragePolicyService`: booksAutoSave/comicsAutoSave) и отмена HTTP. Удалённый комикс при comicsAutoSave ставит полный архив в фоновую очередь auto (чтение-поток не блокируется). Общие правила исходного/локального формата находятся в `@app/services/books/book-source-resolver`.
- `reader-preload.ts` — фоновая предзагрузка после открытия: книги — `GET /publications/next-in-series` (204 = конец серии), комиксы — `nextUnreadFileId ?? nextFileId` из манифеста (размеры `nextFileSize/nextUnreadFileSize`, publicationId следующего выпуска дозапрашивается его манифестом). Условия: флаг вида, online, wifiOnlyHeavy, размер ≤ потолка предзагрузки, `CacheGc.canAccommodate`; провалы глотаются молча.
- `reader-progress.ts` — LWW-restore, debounce локальной записи, outbox и flush. Не интерпретирует локатор.
- `reader-contract.ts` — узкий `ReaderViewer`, нормализованные manifest/location/TOC и capability-интерфейсы. Не импортировать сюда типы vendor/конкретного viewer.
- `reader-viewer.registry.ts` — создаёт viewer на одно открытие через dynamic import. Не делать viewer root singleton.
- `reader-annotation-session.ts` — личные аннотации, popup state и связь с `ReaderTextAnnotationEngine`.
- `reader-search-session.ts` — состояние поиска по книге: debounce ввода, отмена устаревших запусков, результаты по главам, переходы по совпадениям, снятие подсветок. Не знает о формате и CFI.
- `reader-prefs.ts` — per-device настройки читалки. `reader-theme.ts` — общие палитры, chrome-цвета и шрифтовые стеки/`@font-face` для shell и превью. `annotation-types.ts` и `popup-layout.ts` не зависят от движка.
- `components/` — standalone OnPush-компоненты со своими HTML/SCSS/spec (`reader-search-drawer` — поиск по книге, `reader-comic-hud` — плавающие панели зума и переходов между выпусками). `viewers/` — форматные реализации и их feature-контроллеры.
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
- Локатор `{type:'fraction',fraction}` (helpers `fractionLocator`/`fractionFromLocator`; приходит из моста KOSync с KOReader, где позиция — доля книги, а xpointer не равен CFI) восстанавливается по доле текста: `FoliateViewer` после `engine.init(null)` вызывает `engine.goToTextFraction(fraction)` — она находит раздел по весам `sizes` и строит точный Range на символе с долей `within` (`rangeAtCharFraction` в `cfi-progress.ts`, зеркало `cfiSectionFraction`), переходя через публичный `renderer.goTo({ index, anchor })` без изменения истории. Не использовать здесь `engine.goToFraction` пагинатора — он считает долю от скроллируемых пикселей `start/(H-V)`, что смещает чужую долю на полвьюпорта (3–4 абзаца). `ComicViewer` — переводит долю в номер страницы (`goToPage` при init с `userInitiated=false`, `goToFraction` в `goToLocator`).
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
- Источник: если `<fileId>.cbz` есть в OPFS — читается локально (`comic-archive.ts`: центральный каталог ZIP + нативный `DecompressionStream('deflate-raw')`, архив в память не грузится). Иначе онлайн `ReaderSourceService` загружает только манифест `/api/v1/comics/manifest` (`source.remote=true`, без скачивания архива; полный архив качается фоном только по comicsAutoSave), а страницы подгружаются по одной через `HttpClient` с `responseType: 'blob'` (`/api/v1/comics/page`; сгенерированный `getApiV1ComicsPage` для бинарных данных не использовать — он типизирован как `string`). Открытый файл защищён от вытеснения через `DownloadManager.setCurrentFile` (снятие при уходе из читалки).
- Кэш `ComicPageCache`: ограниченный LRU на 8 object URL + prefetch соседних ±2 страниц, отмена in-flight запросов при перелистывании/уничтожении через `AbortController`. Пока разворот грузится — спиннер поверх spread; в вебтуне у обёрток страниц `aspect-ratio` из манифеста, а для локальных страниц без манифеста пропорция пиннится с первого `onload` (до этого обёртка — `min-height: 48px`); скролл ленты якорится (`scrollAnchor`: первая страница вьюпорта + смещение) и возвращается к якорю после догрузки/зум-изменений высот — без якоря лента «прыгает» на произвольные страницы; ошибка загрузки страницы показывает заглушку с повтором (без молчаливого пустого экрана).
- Режимы и настройки комиксов изолированы от книжных в `prefs.comic` (`ReaderComicPrefs`, `ReaderPrefsService.updateComic`): `flow` (`paginated`/`scrolled`), `columns` (1/2), `direction` (порядок страниц в развороте `auto/ltr/rtl`), `turnDirection` (клик-зоны/колесо/свайп/стрелки: по умолчанию `ltr`, `auto` повторяет `direction`), `zoomPanEnabled` (жесты зума/pan; переключается лупой в шапке и чекбоксом в настройках, при выключении зум сбрасывается, а вертикальный скролл высоких страниц остаётся нативным через `touch-action: pan-y`), `keepZoomOnTurn` (не сбрасывать зум при перелистывании — для мелкого текста на телефоне), `fit` (`screen/width/height/original/custom` + `fitWidth` 20–250%), `header` и `footer`. При первом чтении старого документа без `comic` значения один раз мигрируют из общих `flow`/`columns`/`header`/`footer`/`comicDirection`/`comicFit`. Настройки — в секции `comicLayout` общего дровера настроек (чекбоксы ввода — в `.reader__checkboxes` с нулевым `margin-left` у соседних `.ant-checkbox-wrapper`).
- Постраничный режим использует нативный прокручиваемый `.comic-viewer__viewport` (`display: flex; overflow: auto`) + `.comic-viewer__spread-frame` с `margin: auto` и реальными размерами `base × zoom`; внутри него `.comic-viewer__spread` базового размера масштабируется `transform`. Это не зависит от intrinsic-track grid, сохраняет центр при zoom < 1 и не оставляет ложный скролл после уменьшения. База считается по `clientWidth/clientHeight` вьюпорта; ResizeObserver вьюпорта пересчитывает её при ресайзе, onload — после получения пропорций локальной картинки, а создание разворота и смена `header/footer` — на следующем `requestAnimationFrame`, когда Angular уже применил новую высоту stage. Полосы постраничного скролла скрыты (`scrollbar-width: none` + WebKit), но сам скролл сохраняется: иначе появление классической горизонтали уменьшает высоту, новый fit снова её убирает и ResizeObserver входит в бесконечный цикл. Вписывание `screen` задаёт `<img>` размер фрейма (`100%×100%`) с `object-fit: contain` — без обрезки; `height` имеет определённую высоту вьюпорта; в `width`/`custom`/`original` нативный скролл остаётся доступен при реальном переполнении. При `data-columns='2'` ширина страницы — `calc(50% - 2px)`.
- Зум и жесты (`viewers/comic/comic-gestures.ts`, `ComicGestureController`, capability `zoom` + `ReaderZoomEngine`, `onZoomChange`): 0.5×–4× относительно выбранного fit (`transform: scale` на spread / ширина strip в вебтуне); pinch двумя пальцами, `Ctrl/Cmd+wheel`, двойной тап, двойной клик мышью по центру, кнопки `bc-reader-comic-hud` и клавиши `+`/`-`/`0`. При зуме позиция прокрутки корректируется вокруг фокусной точки через `getBoundingClientRect` (в постраничном режиме — с повторным замером после смены auto-margin). Перелистывание кликом (`clickTurn`) — невидимые зоны по краям: 10% ширины на `pointer: fine` (ПК) и 30% на тач-экранах (мышь — мгновенно, тач — с окном 220 мс под двойной тап; при наведении мыши на зону курсор меняется на `w-resize`/`e-resize` через `.comic-viewer--zone-left/right`); перетаскивание зажатой мышью/тачем скроллит нативный вьюпорт и подавляет клик, поэтому pan и клик-зоны не конфликтуют. Горизонтальный сдвиг ограничен реальной прокручиваемой шириной (если страница не шире экрана, вбок не двигается). Горизонтальный свайп (`swipeTurn`) листает только на 1× и когда по горизонтали нечего скроллить. `touch-action` решает не корень `.comic-viewer`, а **ближайший scroll-контейнер цепочки от точки касания**, поэтому: `body.bc-reader-open` — `pan-x pan-y` (иначе пинч, начавшийся над HUD/шапкой/CDK-оверлеем, становится системным зумом: Chrome игнорирует `user-scalable=no`), постраничному viewport — `pan-y`, пока нет реальной горизонтальной прокрутки (иначе браузер отменяет pointer-свайп через `pointercancel`), и `pan-x pan-y` при горизонтальном pan; скроллеру ленты — `pan-x pan-y` (нативные паны обеих осей при зуме, композитор, momentum; пинч в список не отдаётся и идёт в pointer-жест), корню — `none`/`pan-y` по `zoomPanEnabled`. Системный зум глушится также `preventDefault` на Ctrl/Cmd+wheel (document, capture) и `gesturestart/gesturechange` (iOS). Нестандартные WebView-браузеры (Samsung Internet и т.п.) могут не отдавать жест по touch-action — поддержка ориентирована на Chrome. При выключенном `zoomPanEnabled` пан/щипок не пишут скролл сами — нативный вертикальный скролл высоких страниц работает через `pan-y`. При перелистывании/смене layout-режима зум и скролл сбрасываются к началу (исключение — `keepZoomOnTurn`: разворот пересоздаётся, зум применяется заново через `applyZoom(stripZoom)`); переключение `zoomPanEnabled` сбрасывает зум, но лента остаётся на текущей странице (`goToPage(currentPage)` после `gestures.reset()` — иначе обнуление скролла выглядит как сброс на 1-ю страницу). Вебтун — fit width без капа по ширине: зум масштабирует ленту `transform: scale` на strip, а диапазон скролла задаёт spacer (`base × zoom`) — на кадр зума нет reflow; ручной драг скроллит только мышь (тач отдан браузеру). Постраничный вьюпорт дополнительно наблюдается ResizeObserver: появление вертикального скроллбара сужает `clientWidth`, и базовая ширина разворота пересчитывается без ложной горизонтали. Пагинированный fit `height`: у spread `height: 100%` (не `max-content` — иначе `height: 100%` страницы не разрешается и виден «угол» натурального размера). Якорь скролла (`scrollAnchor`) во время жеста зума подавлен — скролл балансирует сам `setZoom` вокруг фокусной точки, иначе якорь «дожимает» scrollTop обратно и зум идёт ступенями.
- Локатор `{type:'page',page,total}`, `fraction=(page+1)/total` (на последней странице 1.0 ≥ 0.98 → автостатус «прочитано»). Закладки страниц работают через `textAnnotations`-адаптер (подсветки текста нет). На последней странице — а на первой кнопка «Предыдущий выпуск» — оболочка показывает крупные кнопки переходов в палитре читалки + компактные стрелки в шапке. При переходе используются `previousFileFormat`/`nextFileFormat` из манифеста (в серии могут смешиваться cbz и cbr), затем переоткрытие сессии по смене `fileId` в маршруте.
- Scrolled paginator использует локальные патчи `scrollBy`, `atStart/atEnd`, fraction/seek. Переход главы на краю — осознанный дополнительный жест, не auto-advance.
- События не всплывают через iframe: обработчики вешаются на документ каждой секции. Click в paginated переводится во viewport родителя через `frameElement`; внешние margin clicks обрабатываются на stage.
- Сохранять подавление click после swipe, выделение текста, быстрый flick и RTL `goLeft/goRight`.
- Popup-view сноски вставляется в постоянный DOM host ДО `goTo`; перенос/пересоздание iframe перезагружает его. Сноска и нижний лист используют палитру книги и chrome-переменные.
- Overlayer пересоздаётся при смене секции: реестр аннотаций перерисовывается на `create-overlay`. Закладки в тексте не рисуются.
- Фоновая картинка находится на внешнем контейнере; документ книги при ней прозрачен. Custom fonts sanitизируются, в iframe инжектируется только выбранный шрифт, в parent preview — все загруженные.

## Оболочка, настройки и аннотации

- Шапка: `full` (с подписью «Назад»), `compact`, `hidden` (hot-зона сверху + overlay-шапка). При не-full футере процент прогресса живёт в шапке.
- Документ не должен скроллиться под читалкой: на `/read` App ставит `body.bc-reader-open` (`overflow: hidden; overscroll-behavior: none` в styles.scss) — иначе тач-жест на телефоне «утаскивает» читалку, оголяя фон.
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
