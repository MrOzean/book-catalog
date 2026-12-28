# AGENTS.md — Модуль «Моё чтение»

Страница /reading: полки по статусам, история, «Мои полки», «Мои списки», «На устройстве». Серверные контракты — [docs/agents/reading.md](../../../../../docs/agents/reading.md), [docs/agents/shelves.md](../../../../../docs/agents/shelves.md).

```text
  reading/ reading.routes.ts + reading-prefs.ts + reading-query.ts + smart-lists-feed-cache.ts
           — reading-prefs.ts: infiniteScroll и smartListsView (localStorage,
           per-device); правила сохранения файлов — StoragePolicyService
           (services/books), бывший autoDownloadOnRead мигрирует туда.
           — reading-query.ts: ReadingTab/ReadingFeedTab, READING_TABS, isFeedTab,
           isStatusShelfTab, ReadingQuery (включая q поиска по статусным полкам),
           parseReadingQuery/readingQueryToParams (чистые функции URL).
           smart-lists-feed-cache.ts: in-memory LRU-кеш порций/страниц выдачи
           умных списков (TTL, лимит записей/памяти, ключ с userId, clearList
           при правке/удалении списка) — возврат из карточки восстанавливает
           выдачу без сети. SmartListsStore отдаёт синхронный cachedLists()
           (последний снимок списков), чтобы панель не показывала пустой экран,
           пока перечитываются списки из IndexedDB.
  reading/pages/reading/reading.*
           — страница-агрегатор (/reading): только nz-tabs, состояние из URL
           (?tab=&page=&shelf=&list=&q=), ViewStateLocator/прокрутка и @switch по
           вкладкам. Заголовка страницы нет намеренно (вкладки самодостаточны).
           Содержимое отдают самостоятельные панели: bc-reading-feed (статусные
           полки + история), bc-shelves-panel, bc-smart-lists-panel,
           bc-downloads-panel. Панели управляются inputs из URL и сообщают об
           изменениях outputs, поэтому выбор/страница восстанавливаются кнопкой
           «Назад» и по ссылке. Лента сообщает firstPageReady/loadedPagesChange/
           contentReady (infinitePages), выдача умных списков —
           firstPageReady/loadedItemsChange/contentReady (infiniteItems + крупные
           порции restoreItems); страница сохраняет снимок и возвращает прокрутку
           по якорю data-publication-id (первая видимая карточка + offset),
           с откатом к scrollY, сама данные не грузит.
  reading/components/
    reading-feed/         — лента полок «Читаю/Хочу прочитать/Прочитано» и истории:
                            bc-search-input над лентой только на трёх статусных
                            полках (поиск q на сервере по всей полке до пагинации,
                            query/queryChange через URL страницы, сброс на page 1
                            с replaceUrl; запрос общий при переходе между этими
                            вкладками; фильтр по названию/авторам/серии — AND по
                            словам без учёта регистра и ё/е, без Bleve),
                            офлайн-кэш ReadingCacheService (при непустом q ответ
                            НЕ перезаписывает кэш, офлайн-поиск фильтрует кэшированный
                            снимок локально filterReadingRowsByQuery; пустой поиск —
                            reading.emptySearch), пейджер
                            (nz-pagination по total) или бесконечная лента
                            (keyset-курсоры, сентинел + ручная проверка позиции
                            после догрузки — паттерн каталога; режим из
                            ReadingPrefs, переключается ТОЛЬКО в профиле),
                            доступность файлов в OPFS, смена статуса (оптимистично
                            после подтверждения сервера, при сбое — откат;
                            офлайн — outbox SyncGateway + удаление из кэша полки),
                            пустые/ошибочные состояния. Элементы без карточки
                            публикации пропускаются. Живое обновление по sync:
                            подписка на SyncGateway.onDidApply (`progress`/`status`,
                            SSE→pull от KOSync или других устройств, отписка через
                            DestroyRef) с дебаунсом `LIVE_REFRESH_DEBOUNCE_MS` (2.5 с)
                            → `quietRefresh()` — тихий запрос без скелетона loading и
                            без сброса `loadedPages`/курсоров/`restoring`; в режиме
                            пейджера заменяет текущую страницу, в бесконечной ленте —
                            `mergeLiveReadingRows` обновляет известные строки по key
                            на месте, а новые добавляет сверху только у верха
                            (scrollY < 300px); первая страница без q сохраняется в
                            ReadingCacheService. Штатный `load()` отменяет таймер и
                            незавершённый тихий запрос; ошибка тихого запроса не
                            включает error-экран.
    reading-row/          — изолированная компактная карточка книги: обложка,
                            название-ссылка на публикацию (returnTo), авторы,
                            дата статуса/сессии, тонкий прогресс с процентом
                            (у полок — item.progress, у истории — endFraction),
                            primary-кнопка чтения файла ПОСЛЕДНЕЙ ПОЗИЦИИ
                            («Продолжить чтение» на «Читаю», иначе «Читать»;
                            на ≤576 подпись укорачивается до «Читать»),
                            переключатель статуса, компактная кнопка сохранения
                            на устройство и bc-add-to-shelf. Только inputs/outputs:
                            statusChange и availabilityChange, мутаций списка нет.
                            Раскладка: десктоп — обложка/описание и справа две
                            строки действий (чтение + статус; полная кнопка
                            сохранения + полка); ≤768 — общая нижняя строка на всю
                            ширину карточки (чтение + статус слева, компактные
                            иконки загрузки и полки справа), на истории нет
                            статуса и добавления на полку.
    reading-status-control/ — переключатель статуса want/reading/done: >768 —
                            сегмент bc-radio-group, ≤768 — компактный nz-select;
                            оба варианта в DOM, переключаются CSS-медиазапросом,
                            value/valueChange общие.
    reading-split/        — общая двухколоночная раскладка полок/списков (слева
                            выбор, справа содержимое; ≤768 колонки складываются).
    downloads-panel/      — вкладка «На устройстве»: сводка-стек «что занято»
                            (книги/комиксы × явные/авто, кэш читалки — сироты,
                            прочее = usage − известные сегменты), локальный поиск
                            (при поиске список плоский, без групп), секция
                            «Загружается» поверх, комиксы — collapsible-группы
                            по seriesName (N выпусков · размер · счётчик авто,
                            удаление группы через bc-confirm), книги — плоский
                            список, очистка авто-кэша/кэша читалки (bc-confirm),
                            квота, persisted, дозагрузка/удаление, чтение готовых.
    Переключатель «Книги / Серии» — параметр `scope` (`books`|`series`, по
                            умолчанию `books`) в `ReadingQuery`/URL на статусных вкладках
                            (`parseReadingQuery`/`readingQueryToParams`, сохраняется при
                            переходе между вкладками статусов, `page` сбрасывается в 1).
                            Сам тумблер `bc-radio-group` в `reading.html` передаётся
                            в `bc-reading-feed` через слот `[feedToolbarExtra]` в строку
                            поиска (`.feed__toolbar` flex с gap). При `scope=series`
                            `ReadingFeed` получает `[seriesView]="true"`: тулбар остаётся,
                            а лента публикаций не рисуется и не грузится (`load`/`loadMore`/
                            `quietRefresh`/`scheduleLiveRefresh` выходят сразу; при
                            возврате в `books` эффект снова вызывает `load()`). Ниже
                            страницы рендерится `<bc-series-reading-list>`.
    series-reading-list/  — серийная лента полки: фильтрует `SeriesStatusStore.bySeriesId`
                            по `status` вкладки и словам поиска `query` (как
                            `filterReadingRowsByQuery`, ё/е), сортирует по `updatedAt`.
                            Обложки/издатели — `ShelvesStore.hydrateSeries` (батч
                            `/comics/series/batch`), прогресс/nextUnread — параллельный
                            пул (4 запроса) `getApiV1ComicsSeriesDetail` с кэшем на 30 с
                            (TTL, чтобы не показывать устаревший прогресс после bulk-акций).
                            Эмитит `contentReady` (однократно после первого тика) для
                            `onPanelReady()`/восстановления прокрутки; `data-publication-id`
                            на строке = seriesId (якорь скролла `ReadingPage` работает).
    series-reading-row/   — карточка серии по точному визуальному паттерну `bc-reading-row`
                            (`@use '../reading-row/reading-row'` + те же CSS-классы):
                            обложка, ссылка на `/comics/series/:id` (returnTo), мета
                            (издатель/манга/«Серия»), строка `statusSince` и прогресс с %,
                            primary-кнопка «Читать/Продолжить чтение» (онлайн — `readerLink`
                            на `nextUnreadFileId` или первый доступный выпуск, офлайн — на
                            страницу серии, где скачанные выпуски читаются офлайн),
                            `bc-reading-status-control` + кнопка снятия статуса (`close`),
                            `bc-add-to-shelf [seriesId]`. Кнопки скачивания всей серии
                            НЕТ намеренно (один жест скачал бы десятки гигабайт).
    shelves-panel/        — «Мои полки»: CRUD полок, смешанный состав: строки
                            выпусков (publicationId) И строки серий комиксов
                            (seriesId). ShelfRow { item, publication, series };
                            loadItems гидратирует оба типа параллельно
                            (hydratePublications + hydrateSeries). Строка серии —
                            обложка, тег «Серия» (`filter.series`), ссылка на
                            `/comics/series/:id` (returnQueryParams), издатель /
                            метка манги; при офлайне и пустом кэше серий —
                            фолбэк-заглушка из подсказок item.seriesName /
                            item.seriesCoverFileId (строка не падает в «missing»).
                            Кнопки «Читать» и bc-save-offline-button — только
                            на publication-строках. У серийной строки
                            `data-publication-id` = seriesId (якорь прокрутки
                            страницы /reading продолжает находить строку).
                            Подпись выпуска metaLine — серия/номер выпуска, издатель,
                            когда нет авторов; карточки выпусков офлайн гидратируются
                            также из манифестов скачанного в ShelvesStore),
                            удаление полки/элемента через bc-confirm, массовое
                            удаление чекбоксами, порядок через CDK drag&drop
                            и кнопки вверх/вниз. В строке — «Читать» через
                            readerLink (офлайн без локального файла — disabled
                            с tooltip reading.notOnDeviceHint; наличие в OPFS
                            отслеживается по rows/downloads.items()/online
                            через DownloadManager.checkLocal), кнопка
                            bc-save-offline-button (на ≤576px компактная) и
                            возврат сети перезагружает состав с сервера.
    smart-lists-panel/    — «Мои списки»: CRUD умных списков и формы правила
                            (название/запрос — bc-input с плавающими лейблами,
                            фильтры — общий bc-publication-filter-fields по
                            PublicationFilters из services/publication-filters:
                            все фильтры каталога, кроме сортировки; фасетки
                            библиотек/языков — PublicationFacetValues), удаление/
                            массовое удаление через bc-confirm, выдача
                            bc-publication-card («Список» 56px или «Сетка»,
                            ReadingPrefs.smartListsView, только профиль), вид
                            ленты из ReadingPrefs.infiniteScroll (пейджер по
                            page или бесконечная лента по cursor с накоплением
                            и сентинелом), SmartListsFeedCache для мгновенного
                            возврата из карточки и крупные порции до 100 при
                            восстановлении (restoreItems), элементы с
                            data-publication-id для якоря прокрутки, офлайн-
                            баннер кэша, bc-add-to-shelf. Списки выпусков
                            комиксов (`kind: 'comics'`, см. isComicSmartListRule)
                            помечены nz-tag «Комиксы» в списке и шапке выдачи,
                            ссылка в шапке ведёт на /comics/issues
                            (ruleToComicsParams, ключ openInComics) вместо
                            /catalog, в чипсах сводки — medium/publisher/writer/
                            specialOnly. В форме редактирования такого списка
                            показывается подсказка comicRuleHint, список
                            библиотек грузится с LIBRARY_KIND_COMICS (для
                            книжных — LIBRARY_KIND_BOOKS), а kind/comic
                            сохраняются через base в ruleFromPublicationFilters.

  Пункт топбара виден всем аутентифицированным (включая open mode).
  В строке чтения и карточке каталога — bc-add-to-shelf [publicationId]; на
  карточке серии комиксов и в шапке страницы серии — bc-add-to-shelf [seriesId]
  (AddToShelfDrawerState.openForSeries, в AddToShelfDrawerState всегда активна
  ровно одна цель: publicationId или seriesId; дровер переключает membership/
  seriesMembership и setMembership/setSeriesMembership).
  на странице публикации — чекбоксы полок с созданием новой; в каталоге — фильтр
  readingStatus и «Сохранить как список» (фильтры/запрос/сортировка из URL).
```
