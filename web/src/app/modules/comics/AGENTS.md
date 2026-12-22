# AGENTS.md — Модуль comics

Каталог комиксов и манги `/comics`. Серверные контракты и сканер — [docs/agents/comics.md](../../../../../docs/agents/comics.md); читалка — [reader/AGENTS.md](../reader/AGENTS.md).

```text
comics/  comics.routes.ts + comics-query.ts (раздельные маршруты по образцу
         книжного каталога: /comics — серии, /comics/issues — выпуски,
         /comics/series → редирект на /comics, /comics/series/:seriesId —
         карточка серии; legacy-ссылки /comics?view=issues|series&… guard
         redirectLegacyComicsView переводит на нужный маршрут без view).
         Верхнее меню: два соседних пункта «Комиксы» (/comics) и «Выпуски»
         (/comics/issues). Всё состояние фильтров в URL: search, libraryId,
         medium=comic|manga, повторяемые фильтры ComicInfo publisher/imprint/
         ageRating/comicFormat/storyArc/character/team/location/writer/artist/
         inker/colorist/letterer/editor/translator/issueKind/
         readingDirection, specialOnly (только /comics/issues), yearMin/yearMax
         (поддержка legacy ?year= и swap инвертированного диапазона, как в
         книжном каталоге), hideRead, readingStatus[], sort/order/page;
         ViewStateLocator с раздельными ключами 'comics:series' и
         'comics:issues' (у каждого списка свои фильтры и позиция прокрутки;
         keyOf без page, infiniteItems и якорь data-series-id /
         data-publication-id; seriesRequestParams / issuesRequestParams —
         мапперы в API). Область сохранения состояния 'comics' в
         ViewStateService независима от книжного каталога (none/menu/always,
         настраивается в профиле; /comics и /comics/issues в MENU_STATE_KEYS).
         comics-prefs.ts — ComicsPrefs (localStorage per-device, как
         CatalogPrefs): quickFilters — любой из 23 фильтров (основные:
         library/medium/readingStatus/year/hideRead/specialOnly, дефолт
         medium+hideRead; метаданные ComicInfo: publisher/imprint/ageRating/
         comicFormat/storyArc/readingDirection/issueKind; создатели и мир:
         writer/artist/inker/colorist/letterer/editor/translator/character/
         team/location), infiniteScroll, compactPanel (дефолт — телефон через
         чистый detectFormFactor), cardLayout ('grid' | 'list' | 'compact').
         Редактируются и в дровере настроек панели (сгруппированы по секциям;
         specialOnly скрыт в режиме серий), и в профиле (группа «Комиксы»).
         comic-feed-cache.ts — ComicFeedCache: in-memory LRU-кеш страниц и
         порций ленты серий/выпусков (TTL 10 мин, ключ с userId и view;
         опциональное meta в порции хранит карточки папок для мгновенного
         возврата без сети).
         comic-issue-label.ts — подпись выпуска (глава / том+номер / номер)
         components/comic-filter-control/ — единый контрол любого фильтра
         панели и дровера: 15 suggest-полей ComicInfo (COMIC_SUGGEST_FIELD_MAP),
         enum-мультиселекты readingDirection/issueKind, библиотека, medium
         (в тулбаре — радиогруппа, в дровере — селект),
         статус чтения, год (режимы «точный год» yearMin===yearMax / «диапазон»
         со сдвигом второй границы, как PublicationFilterControl), hideRead,
         specialOnly. Дровер фильтров переиспользует его для всех секций.
         components/comic-toolbar/ — sticky-тулбар: поиск, переключатель
         группировки серий (bc-radio-group после поиска, только view=series;
         на телефоне + compactPanel — иконка-кнопка с модалкой, как сортировка),
         объединённая сортировка sort:order (на телефоне + compactPanel —
         иконка с модалкой), кнопка сохранения умного списка (flag, только
         authenticated), «Фильтры» с бейджем, шестерёнка настроек.
         components/comic-hierarchy-nav/ — хлебные крошки, чекбокс «Включая
         вложенные» и карточки библиотек (корень group=folder без libraryId),
         подпапок или издателей (корень group=publisher); только inputs/outputs
         navigate (Partial<ComicsQuery>), роутинг — на странице.
         components/comic-panel-drawer/ — дровер настроек панели: компактная
         панель, бесконечная лента, вид карточек и быстрые фильтры.
         components/comic-filters-drawer/ — дровер фильтров (основные:
         библиотека, medium, статус чтения, hideRead, specialOnly (только
         /comics/issues), год; метаданные ComicInfo и всегда раскрытая
         группа «Создатели и мир»);
         контент монтируется только при open=true, чтобы закрытый дровер
         не слал 15 запросов фасетов; подсказки — bc-suggest-input
         source="comics" (/api/v1/comics/filters).
         components/comic-results/ — сетка/список/компактные строки серий
         (series.coverFileId, бейдж «Манга», ссылка на
         /comics/series/:seriesId?returnTo=…) и bc-publication-card для
         выпусков; пейджер nz-pagination по total или сентинел бесконечной
         ленты (rootMargin 600px + ручная проверка позиции кадром).
         pages/comics/ — координатор: URL, бесконечная лента (серии —
         догрузка по page+1, выпуски — по cursor), кэш ComicFeedCache,
         восстановление фильтров и позиции прокрутки (порциями до 100).
         400/409 показываются тостом backendErrorMessage.
         pages/comic-series/ — карточка серии: обложка, метаданные, бейдж
         «Манга», прогресс-бар по страницам readPages/totalPages (бэкенд
         учитывает и частичный fraction выпуска) с подписью «Прочитано X из Y
         выпусков» (по isRead среди доступных выпусков всей серии), кнопка
         чтения в трёх состояниях: без прогресса — «Начать чтение», с прогрессом
         и nextUnreadFileId — «Продолжить чтение», всё прочитано — «Читать
         с начала» (открывает первый доступный выпуск); фильтр по тому,
         missingIssues, список выпусков в порядке чтения с бейджами прочитано/%.
         Контент обёрнут в .series__body (flex-column, gap 16px), а не в
         nz-spin-контейнер, иначе .ant-spin-container разрывает отступы.
         «Скачать с … по …»: селекты позиционного диапазона — опции это
         доступные выпуски в порядке чтения, МЕТКИ — названия глав (comicIssueLabel,
         не числа: главы манги бывают «A0», «B1.1»), значения — fileId;
         границы нормализуются; включён поиск (nzShowSearch) для длинных серий.
         Кнопка «Скачать N (размер)» ставит недокачанные выпуски в
         explicit-очередь DownloadManager, сообщение nz-message считает
         пропущенные (уже готовые). В режиме «Выбрать» чекбоксы
         синхронизируются с селектами: заданный диапазон отражается в
         выборе при включении режима и при смене любой границы. Строка выпуска — отдельный bc-comic-series-issue-row
         (components/comic-series-issue-row): стабильный DOM в обоих
         режимах — переключение «выбор» меняет только класс хоста (CSS
         показывает прозрачный оверлей поверх ссылки и чекбокс, прячет
         кнопку сохранения), а не пересоздаёт карточку с bc-cover —
         иначе сотня строк давала секундную перерисовку; «выбран» —
         примитивный input, при тапе перерисовываются только затронутые
         строки. В строке — компактная bc-save-offline-button
         (прогресс/«Сохранено» из DownloadManager). «Все недостающие» —
         вся серия минус готовые, при > 2 ГБ подтверждение через
         bc-confirm. Режим «Выбрать»: тап-тап выделяет диапазон «с/по»
         (как в Gmail: первый тап — якорь, второй — всё между), панель
         действий — «Выбрать все» (весь текущий вид с учётом фильтра по
         тому), «Скачать выбранные», «Снять выбор»; после постановки
         очереди режим закрывается. Кнопки рядом с селектами — только
         обычного размера (small даёт «лесенку» высот).
         Выпуски рендерятся порциями по 24 (visibleIssuesCount + кнопка
         «Показать ещё» и IntersectionObserver-сентинел с проверкой кадром;
         смена тома сбрасывает порцию) + content-visibility: auto на карточке,
         чтобы серия на 100+ выпусков не блокировала main thread на секунды.
```

**Умные списки комиксов (задел, полноценно НЕ работают):** кнопка «Сохранить
как список» в тулбаре вызывает `SmartListsStore.create()` с правилом из
`ruleFromComicsQuery()` (`comics-query.ts`), куда попадают только поля общего
`SmartListRule` (поиск, библиотека, год, `hideRead`, статусы чтения, сортировка).
Полноценная поддержка требует доработки бэкенда:
1. `internal/syncer/shelves.go` при синхронизации прогоняет правило через
   `catalog.SmartListRuleFromQuery()` и **отбрасывает** `medium`, фильтры ComicInfo
   и режим серий.
2. В «Моём чтении» выдача умного списка вычисляется через общий поиск публикаций
   (книги/выпуски), без режима серий.

Все API-запросы — только через сгенерированный `ComicsService`. Ссылки на читалку строятся через `readerLink` из `modules/reader/readable-formats`. На странице книжной публикации `/catalog/:id` при наличии `publication.comic.seriesId` серия ссылается на `/comics/series/:seriesId`.
