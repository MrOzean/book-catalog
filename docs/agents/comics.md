# Комиксы и манга (M5)

Backend комиксных библиотек: сканер CBZ/CBR/CB7/ZIP/RAR/7z, профили парсинга, ComicInfo.xml, иерархия серий, диагностика и API страниц. Исходные файлы библиотеки всегда доступны только для чтения и никогда не переименовываются и не перепаковываются.

## Доменная модель и схема БД

- `libraries.kind = 'comics'`, `source_type = 'folder'`, обязательный `parser_profile` (`manga`, `comic`, `comic_vine`). Создание/редактирование — общие `POST/PATCH /api/v1/libraries` (поле `kind` неизменяемо).
- Миграции `internal/storage/migrations/catalog/00014_comics.sql` и `00015_comic_issue_version.sql`:
  - `comic_series` — отдельная таблица серий. Стабильная идентичность — `(library_id, source_key)`, где `source_key` — нормализованный путь папки серии. Параллельные одноимённые папки (`DC/Punisher` и `Marvel/Punisher`) **не сливаются** в одну серию.
  - `comic_publication_metadata` (1:1 к `publications`): `publisher`, `imprint`, `volume` (+`volume_sort`), `number` (+`number_sort`), `chapter` (+`chapter_sort`), `version` (ревизия из `(v1)`/`001 v2`), `issue_kind`, `is_special`, `format`, `story_arc`, `age_rating`, `page_count`, `reading_direction` (`ltr`/`rtl`), `medium`, `sort_key` (порядок чтения), `parser_version`, `comic_info_json` (снимок ComicInfo без байтов архива; в JSON API скрыт).
  - **Разделение «Комиксы / Манга» (`medium`, миграция `00016_comic_medium.sql`)**: колонка `medium` (`comic`|`manga`) есть у серии и выпуска. `catalog.ResolveComicMedium` определяет его по приоритету: `ComicInfo.Manga` (`Yes`/`YesAndRightToLeft` → `manga`, `No` → `comic`) → профиль библиотеки `manga` → направление чтения `rtl` → иначе `comic`. Серия считается мангой, если мангой определён хотя бы один её выпуск (ComicInfo часто заполнен не во всех архивах серии). Миграция бэкфиллит существующие записи через `json_extract(comic_info_json, '$.manga')` + `libraries.parser_profile` + `reading_direction`.
- Модели — `internal/catalog/comic.go` (`ComicParserVersion = 2`). Импортная сессия `publicationImportSession` пишет `comic_series` и `comic_publication_metadata` в тех же чанковых транзакциях, что и `publications`; `Commit`/`repointGeneration`/`CleanupLibrary` поддерживают эти таблицы.

## Сканер (`internal/catalog/comics`)

- Точка входа — `comics.Scanner` (передаётся в `importing.NewService` параметром `comicScanner`). Обход дерева (`fs.WalkDir`, пропуск symlink и dot-каталогов) разделён на фазы:
  1. Инвентаризация путей/размеров/mtime без открытия архивов.
  2. Разбор имён по профилю и диагностика структуры (root-level файлы, параллельные серии — **одна запись на имя серии**, а не на каждый файл).
  3. **Параллельная индексация новых/изменённых архивов пулом воркеров** (`Scanner.Workers`, по умолчанию `DefaultScanWorkers()` = 2..8 по числу ядер; переопределяется `BOOKCATALOG_COMIC_SCAN_WORKERS`). Воркеры читают архивы, а координатор через ограниченный reorder-буфер (`workers*4`) эмитирует публикации и проблемы **строго в порядке `NaturalLess`** — чанки коммитов и детекция дубликатов детерминированы, а `session.Add*` вызывается из одной горутины. Неизменённые файлы (`(relative_path, size, mtime, parser_version)` совпадают с активным поколением через `PublicationStore.PreviousComicStates`) не открываются повторно.
- Форматы определяются по magic bytes через `internal/archives` (`DetectFormat`): `.cbz`/`.zip` → ZIP (включая PPMd), `.cbr`/`.rar` → RAR4/RAR5 (`WalkEntries` за один проход), `.cb7`/`.7z` → 7z (включая solid).
- `IndexArchive` (`pages.go`): распознаёт страницы по сигнатуре и заголовку (JPEG, PNG, GIF, WebP, AVIF, BMP), читает размеры без декодирования растра. Двухэтапное чтение заголовка: сначала **16 КБ** (достаточно для PNG/WebP/BMP/AVIF и обычного JPEG), и только если SOF JPEG не поместился за крупным EXIF/ICC — дочитывает до 256 КБ. Заведомо неграфические записи (`.txt`, `.nfo`, посторонние `.xml`/`.json` и т.п.) пропускаются без чтения потока — критично для SMB/NFS-библиотек, где каждое чтение — сетевой round-trip. Исключает `ComicInfo.xml`, `Thumbs.db`, `desktop.ini`, `__MACOSX/`, dot-файлы. Лимиты (`DefaultLimits`): до 10 000 записей, 5 000 страниц, 128 МБ на страницу, 4 ГБ суммарно, 100 Мп на изображение.
- Естественный порядок (`natural.go`): числовые фрагменты пути сравниваются как числа (`1.jpg`, `2.jpg`, `10.jpg`; `image000x1.jpg`; развороты `image084-085.jpg`), без переполнения int64, с детерминированным tie-break по пути.
- `ComicInfo.xml` (`comicinfo.go`): схема Anansi/ComicRack v2, до 2 МБ, поддержка declared encodings через `charset.NewReaderLabel` (UTF-8, UTF-16, windows-1251).
- Профили (`parser.go`):
  - `manga`: серия из папки (включая `Author - Series`), папки `Vol.01`/`Series_Vol01`/`Series_VolXX` (XX — невыходные главы той же серии без номера тома), главы `Ch24.1`, `Chapter A0`/`(O0)`, `Глава 3`, `[Extra]`; направление по умолчанию RTL (если ComicInfo `Manga` не указал иное).
  - `comic`: `Series v2`, `(1987-1995) Series v2`, `Series 011a (MK Double Shot 01)`, `Annual`, `Special`, `SP01`, `Year 1`; верхний каталог при глубине ≥2 считается издателем. Контейнеры `!LS & OS`/`Specials` пропускаются на уровень выше (включая вложенные папки томов).
  - Ревизии выпуска: `(v1)`/`(V2)` в скобках и суффикс после номера (`Series 001 v2`) записываются в `ComicMetadata.Version` и входят в `sort_key` после номера (исходная версия `0` → `(v1)` → `(v2)`).
  - Файлы без номера внутри папки серии (`Afar.cbr`, `'68 (2007).cbz`, `'68 - Hardship.cbr`) — не ошибка разбора, а самостоятельные one-shot/графические романы (`IssueKind = one_shot`, `IsSpecial = true`).
  - `comic_vine`: приоритет `ComicInfo.Series + Volume` над путём; иначе `Series (Volume Year)`.
- Коды `scan_issues`: `root_level_file`, `parallel_series_directory`, `multiple_series_in_directory`, `metadata_directory_conflict`, `unparsed_filename`, `duplicate_issue_number`, `archive_read_error`, `comicinfo_parse_error`, `no_pages`. В идентичность дубликата входят `SeriesKey + Volume + Number + Version + подсерия из имени файла`, поэтому ни ревизии `(v1)`, ни спин-оффы в одной папке (`'68 #1` и `'68 - Scars #1`, `American Jesus - Chosen #1` и `Revelation #1`) не дают ложных дубликатов.

## Чтение страниц и обложки

- `content.Service` держит `ComicArchiveCache` — потокобезопасный LRU (16 архивов, закрывается через `content.Service.Close()`) с индексами страниц; байты страниц в кэше не хранятся.
- Обложки: `covers.Service` для комиксных форматов берёт первую страницу в естественном порядке (`ReadComicCover`), с тем же дисковым кэшем и singleflight.
- **Подготовка RAR/7z → CBZ** (`content.ComicPreparer`, `comics.WriteCBZ`): браузерный ZIP-движок (`zip.js`/`fflate`) не умеет RAR/7z, а `rarArchive.OpenEntry` на каждый вызов проходит архив с начала. Поэтому при онлайн-чтении RAR/7z один раз перепаковываются в `cache/comics/<fileId>.<size>.<mtime>.cbz` (singleflight + общий `iolimit` + LRU-квота `BOOKCATALOG_COMIC_CACHE_MAX_MB`, по умолчанию 2048 МБ, атомарный `.part` → rename). Сжатые страницы (JPEG/PNG/WebP/AVIF) пишутся методом `Store`, BMP — `Deflate`. Скачивание для офлайн-чтения — `GET /api/v1/publications/file?fileId=…&convert=cbz`.
- Фоновый `library.enrich` считает xxh64-хэши комикс-архивов как обычных plain-файлов; аннотации из них не извлекает (`AnnotationChecked = true`).

## HTTP API

Все маршруты — под `requireAuth`:
- `GET /api/v1/comics/series?libraryId=&search=&medium=&publisher=&writer=&character=&readingStatus=&hideRead=&sort=&order=&page=&pageSize=` — страница серий (`catalog.ComicSeriesPage`); `ComicSeries.coverFileId` — первый доступный файл выпуска в порядке чтения (обложка серии в UI). Принимает все фильтры `ComicIssueFilter` (применяются к агрегатам выпусков серии), диапазон `yearMin`/`yearMax` по году начала, сортировки `name`/`startingYear`/`updatedAt`/`relevance` и личные `hideRead`/`readingStatus`.
- `GET /api/v1/comics/issues?libraryId=&query=&medium=&writer=&character=&specialOnly=&yearMin=&yearMax=&readingStatus=&hideRead=&sort=&order=&page=&pageSize=` — поиск выпусков (`catalog.PublicationPage`, принудительно `kind=comics`) через общий `search.Service`.
- `GET /api/v1/comics/filters?field=&query=&match=&libraryId=&limit=` — фасеты серий (`comicMediums`, `comicPublishers`, `comicImprints`, `comicAgeRatings`, `comicFormats`, `comicStoryArcs`, `comicCharacters`, `comicTeams`, `comicLocations`, `comicWriters`, `comicArtists`, `comicInkers`, `comicColorists`, `comicLetterers`, `comicEditors`, `comicTranslators`, `comicIssueKinds`, `comicReadingDirections`).
- `GET /api/v1/comics/publishers?libraryId=` — фасет издателей (`ComicPublisherFacet` с `coverFileId`, сериями и выпусками; серии без издателя — запись с пустым `name` в конце).
- `GET /api/v1/comics/folders?libraryId=&parent=&includeSubfolders=&search=&medium=&hideRead=&readingStatus=&sort=&order=&page=&pageSize=` — навигация по дереву папок (`catalog.ComicFolderPage`):
  - без `libraryId` возвращает сводку комикс-библиотек (`libraries`: `libraryId`, `name`, `parserProfile`, `seriesCount`, `folderCount`);
  - с `libraryId` возвращает `folders` (непосредственные подпапки `parent` с рекурсивными `seriesCount`/`issuesCount` и обложкой первой серии поддерева) и `series` (`ComicSeriesPage` текущей папки или всего поддерева при `includeSubfolders=true`);
  - `parent` нормализуется через `catalog.NormalizeComicFolderPath` (относительный путь `/`, запрет `..` и абсолютных путей).
- В `GET /api/v1/comics/series` и `/api/v1/comics/folders` доступны точные фильтры навигации `publisherExact` (совпадение с `comic_series.publisher`, в отличие от подстрокового `publisher`) и `emptyPublisher` (только серии без издателя).
- `GET /api/v1/comics/series/detail?seriesId=` — серия с выпусками в порядке чтения, томами, `missingIssues` (по `ComicInfo.Count`, иначе только внутренние разрывы), суммарным прогрессом и `nextUnreadFileId`.
- `GET /api/v1/comics/manifest?fileId=` — манифест читалки: упорядоченные страницы без байтов, `readingDirection`, соседние выпуски (`previousFileId`/`nextFileId`/`nextUnreadFileId` и форматы `previousFileFormat`/`nextFileFormat` для корректного перехода в смешанных сериях).
- `GET /api/v1/comics/page?fileId=&page=0` — одна страница изображения (JXL/HEIC транскодируются в JPEG); исключён из общего API-таймаута.
- Скачивание оригинала архива — общий `GET /api/v1/publications/file?fileId=` (для plain-файлов folder-источника поддерживается Range).
- Поиск выпусков: `GET /api/v1/search/publications?kind=comics` (и `kind=books`) — фильтр по типу библиотеки; в Bleve-запросах сворачивается в `libraryId` без миграции схемы индекса. Поддерживает те же фильтры ComicInfo (`medium`, `publisher`, `imprint`, `ageRating`, `comicFormat`, `storyArc`, `character`, `team`, `location`, `writer`, `artist` = Penciller+CoverArtist, `inker`, `colorist`, `letterer`, `editor`, `translator`, `issueKind`, `readingDirection`, `specialOnly` = `isSpecial=true` ИЛИ `issueKind IN (special, one_shot)`), которые нормализуются в `PublicationQuery.Comic` (`catalog.ComicIssueFilter`).

## Поисковые индексы (`search/comics.bleve` и `publications.bleve`)

- **Выпуски (`publications.bleve`, `search.Engine` + `search.Service`)**: документ выпуска дополняется всеми полями ComicInfo из `pub.Comic.ComicInfoJSON` (он уже загружен в SQLite вместе с публикацией — дополнительных запросов при индексации нет). Многозначные списки разбираются через `catalog.SplitComicList` (запятая/точка с запятой) в пару `*_raw` (lowercase для фильтров-подстрок) + `*_display` (канонический регистр с DocValues для фасетов). Полнотекстовый поиск охватывает сюжетные арки, персонажей, команды, локации, сценаристов, аннотации и заметки. Любой непустой `query.Comic` исключает SQLite-browse (`isBrowseQuery`/`isDefaultBrowseQuery`) и учитывается в `searchCursor`. Устаревшая схема возвращает `ErrIndexSchemaMismatchComic` → HTTP 409 и автоматически уходит на фоновый полный reindex при старте.
- **Серии (`search/comics.bleve`, `search.ComicSeriesIndex` + `search.ComicSearchService`)**: отдельный сервис со своим жизненным циклом (`NeedsReindex`/`Recreate`, `StartInitialSync` в фоне, кэш фасетов и `WarmFilterCache`). Документ серии содержит название (основное + локализованное + языковые анализаторы), `medium`, `startingYear`, `totalIssues`, поля иерархии `folderPath` (корень кодируется `"/"`), `publisherExact` и `hasPublisher` (`schemaHasFolders` в `NeedsReindex` → авто-реиндекс старого индекса), а также агрегированные многозначные поля ComicInfo/жанров/тегов/томов всех выпусков (`ListComicSeriesIssueSummaries` батчами по 500 серий). Персональные поля `doneUsers`/`readingUsers`/`wantUsers` вычисляются `AggregateComicSeriesStatusUsers` по доступным выпускам (правила — в [reading.md](reading.md)). Карточки и `coverFileId` гидратируются из SQLite (`ListComicSeriesByIDs`); при ошибке Bleve предусмотрен откат на SQLite-листинг только для запросов без фильтров.
- **Синхронизация**: после импорта `librarySearchSyncer` обновляет оба индекса; изменение прогресса/статуса выпуска вызывает `MultiReadChangeNotifier{searchService, comicSearchService}` — точечно обновляется и документ выпуска, и агрегат его серии (`IndexSeries`). Админский `POST /api/v1/search/reindex` (`unifiedSearchService`) перестраивает оба индекса одной задачей.

## Нагрузочное тестирование

```bash
go run ./cmd/probe-comics -root "\\server\share\comics" -profile comic -workers 1,8 [-limit 200]
```
`cmd/probe-comics` прогоняет реальный сканер по папке (включая SMB) и выводит скорость индексации, сводку `scan_issues` и примеры дубликатов. Замер на 200 CBR (~9,8 ГиБ) по SMB: 1 воркер — 5–8 минут, 8 воркеров — ~2 минуты (~3–4× ускорение). Полный импорт 800 ГиБ (25 415 CBR) на первичном сканировании всё равно упирается в чтение заголовков страниц с сетевого диска; повторные импорты идут по инвентаризации без открытия архивов.

## OPDS

Отдельные ветки комиксов в OPDS 1.2 и 2.0 (`req.Kind = comics`): `/opds/comics` и `/opds/v2/comics`, подразделы `/comics/new`, `/comics/titles`, `/comics/series`, `/comics/series/{uuid}` (выпуски в порядке чтения). Корень ветки содержит ссылки на `?medium=comic` («Комиксы») и `?medium=manga` («Манга»); параметр `medium` сохраняется в self/next/previous-ссылках всех комиксных лент, а `/comics/series` использует `ComicSearchService`. Фасеты форматов комиксов — CBZ/CBR/CB7/ZIP. MIME-типы `cb7`/`zip`/`rar`/`7z` добавлены в `internal/opds/mime.go`.

## Web UI и читалка

- Модуль `/comics` (`web/src/app/modules/comics/`): раздельные маршруты по образцу книжного каталога — `/comics` (серии) и `/comics/issues` (выпуски) с соседними пунктами «Комиксы» и «Выпуски» в верхнем меню; legacy-ссылки `?view=issues|series` редиректятся guard'ом на нужный маршрут. Sticky-тулбар `ComicToolbar` с переключателем группировки серий (`group=none|folder|publisher`), настраиваемыми быстрыми фильтрами (`medium`, библиотека, статус, год, `hideRead`, `specialOnly`), объединённой сортировкой `sort:order`, чипсами активных фильтров, дровером `ComicFiltersDrawer` (основные, метаданные ComicInfo и всегда раскрытая группа «Создатели и мир»; автодополнение через `bc-suggest-input source="comics"`) и дровером настроек `ComicPanelDrawer`.
  - Режимы иерархии (`?group=folder&folder=<путь>` и `?group=publisher&publisher=<имя>`): компонент `ComicHierarchyNav` рисует хлебные крошки, тумблер «Включая вложенные» и карточки библиотек (когда `libraryId` не выбран), подпапок или издателей (включая «Без издателя»). Карточки папок закреплены сверху и не входят в пагинацию серий; в режиме издателей клик по карточке открывает её серии с точным фильтром `publisherExact`/`emptyPublisher`.
  - Настройки `ComicsPrefs` (компактная панель, бесконечная лента, вид карточек `grid`/`list`/`compact`, быстрые фильтры) хранятся в localStorage и дублируются в профиле. Поддержаны пейджер и бесконечная лента (серии по `page`, выпуски по `cursor`) с кэшем `ComicFeedCache` (включая `meta` карточек папок) и независимым восстановлением фильтров/позиции прокрутки через `ViewStateLocator('comics:series' | 'comics:issues')`. Кнопка «Сохранить как список» — фронтенд-задел на умные списки (полноценно не работают: бэкенд отбрасывает ComicInfo-поля правила при синхронизации и исполняет списки только как выдачу выпусков/книг). Карточка серии `/comics/series/:seriesId` — порядок чтения, прогресс, продолжение серии (`nextUnreadFileId`), фильтр по тому, `missingIssues` и бейдж «Манга».
- Читалка `ComicViewer` (`web/src/app/modules/reader/viewers/comic/`) зарегистрирована в `ReaderViewerRegistry` для `cbz`/`cbr`/`cb7`/`zip`/`rar`/`7z`: онлайн читает страницы по одной с `/api/v1/comics/page` (без скачивания архива целиком), офлайн — из явно скачанного CBZ в OPFS. Режимы (независимые от книжных настройки `prefs.comic`, включая шапку и прогресс): 1/2 страницы, LTR/RTL порядок разворота и отдельное направление листания (`turnDirection`: `ltr` по умолчанию, `rtl` или `auto`), fit экран (без обрезки, `object-fit: contain`)/ширина/высота/оригинал/своя ширина, постранично/вебтун, зум 0.5–4× с панорамированием тачем/мышью (`comic-gestures.ts`, отключается кнопкой в шапке или в настройках), скролл-вьюпорт со скроллбарами для высоких страниц, клик-зоны по краям без конфликта с перетаскиванием, спиннеры загрузки и повтор ошибочных страниц, prefetch соседних страниц с ограниченным LRU-кэшем, переходы к предыдущему/следующему выпуску в шапке, на первой и на последней странице.

## Прогресс чтения

Локатор комиксной читалки — непрозрачный JSON `{"type":"page","page":N,"total":M}`; серверная модель `reading` и sync M3 поддерживают его без миграций. `fraction = (page+1)/total` достигает `>= 0.98` на последней странице для автостатуса «прочитано».

## Тесты

```bash
go test ./internal/catalog/comics ./internal/comics ./internal/catalog/sqlite ./internal/content ./internal/httpserver
```

Фикстуры: синтетические ZIP в тестах + бинарный `internal/catalog/comics/testdata/sample.cb7` (7z с `1.jpg`, `2.jpg`, `10.jpg` и `ComicInfo.xml`).
