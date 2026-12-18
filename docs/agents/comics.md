# Комиксы и манга (M5)

Backend комиксных библиотек: сканер CBZ/CBR/CB7/ZIP/RAR/7z, профили парсинга, ComicInfo.xml, иерархия серий, диагностика и API страниц. Исходные файлы библиотеки всегда доступны только для чтения и никогда не переименовываются и не перепаковываются.

## Доменная модель и схема БД

- `libraries.kind = 'comics'`, `source_type = 'folder'`, обязательный `parser_profile` (`manga`, `comic`, `comic_vine`). Создание/редактирование — общие `POST/PATCH /api/v1/libraries` (поле `kind` неизменяемо).
- Миграция `internal/storage/migrations/catalog/00014_comics.sql`:
  - `comic_series` — отдельная таблица серий. Стабильная идентичность — `(library_id, source_key)`, где `source_key` — нормализованный путь папки серии. Параллельные одноимённые папки (`DC/Punisher` и `Marvel/Punisher`) **не сливаются** в одну серию.
  - `comic_publication_metadata` (1:1 к `publications`): `publisher`, `imprint`, `volume` (+`volume_sort`), `number` (+`number_sort`), `chapter` (+`chapter_sort`), `issue_kind`, `is_special`, `format`, `story_arc`, `age_rating`, `page_count`, `reading_direction` (`ltr`/`rtl`), `sort_key` (порядок чтения), `parser_version`, `comic_info_json` (снимок ComicInfo без байтов архива; в JSON API скрыт).
- Модели — `internal/catalog/comic.go`. Импортная сессия `publicationImportSession` пишет `comic_series` и `comic_publication_metadata` в тех же чанковых транзакциях, что и `publications`; `Commit`/`repointGeneration`/`CleanupLibrary` поддерживают эти таблицы.

## Сканер (`internal/catalog/comics`)

- Точка входа — `comics.Scanner` (передаётся в `importing.NewService` параметром `comicScanner`). Обход дерева (`fs.WalkDir`, пропуск symlink и dot-каталогов) разделён на фазы:
  1. Инвентаризация путей/размеров/mtime без открытия архивов.
  2. Разбор имён по профилю и диагностика структуры (root-level файлы, параллельные серии).
  3. Индексация новых/изменённых архивов: если `(relative_path, size, mtime, parser_version)` совпадают с активным поколением (`PublicationStore.PreviousComicStates`), архив **не открывается повторно**.
- Форматы определяются по magic bytes через `internal/archives` (`DetectFormat`): `.cbz`/`.zip` → ZIP (включая PPMd), `.cbr`/`.rar` → RAR4/RAR5 (`WalkEntries` за один проход), `.cb7`/`.7z` → 7z (включая solid).
- `IndexArchive` (`pages.go`): распознаёт страницы по сигнатуре и заголовку (JPEG, PNG, GIF, WebP, AVIF, BMP), читает размеры без декодирования растра, исключает `ComicInfo.xml`, `Thumbs.db`, `desktop.ini`, `__MACOSX/`, dot-файлы. Лимиты (`DefaultLimits`): до 10 000 записей, 5 000 страниц, 128 МБ на страницу, 4 ГБ суммарно, 100 Мп на изображение.
- Естественный порядок (`natural.go`): числовые фрагменты пути сравниваются как числа (`1.jpg`, `2.jpg`, `10.jpg`; `image000x1.jpg`; развороты `image084-085.jpg`), без переполнения int64, с детерминированным tie-break по пути.
- `ComicInfo.xml` (`comicinfo.go`): схема Anansi/ComicRack v2, до 2 МБ, поддержка declared encodings через `charset.NewReaderLabel` (UTF-8, UTF-16, windows-1251).
- Профили (`parser.go`):
  - `manga`: серия из папки (включая `Author - Series`), папки `Vol.01`/`Series_Vol01`, главы `Ch24.1`, `Chapter A0`/`(O0)`, `Глава 3`, `[Extra]`; направление по умолчанию RTL (если ComicInfo `Manga` не указал иное).
  - `comic`: `Series v2`, `(1987-1995) Series v2`, `Series 011a (MK Double Shot 01)`, `Annual`, `Special`, `SP01`, `Year 1`; верхний каталог при глубине ≥2 считается издателем.
  - `comic_vine`: приоритет `ComicInfo.Series + Volume` над путём; иначе `Series (Volume Year)`.
- Коды `scan_issues`: `root_level_file`, `parallel_series_directory`, `multiple_series_in_directory`, `metadata_directory_conflict`, `unparsed_filename`, `duplicate_issue_number`, `archive_read_error`, `comicinfo_parse_error`, `no_pages`.

## Чтение страниц и обложки

- `content.Service` держит `ComicArchiveCache` — потокобезопасный LRU (16 архивов, закрывается через `content.Service.Close()`) с индексами страниц; байты страниц в кэше не хранятся.
- Обложки: `covers.Service` для комиксных форматов берёт первую страницу в естественном порядке (`ReadComicCover`), с тем же дисковым кэшем и singleflight.
- **Подготовка RAR/7z → CBZ** (`content.ComicPreparer`, `comics.WriteCBZ`): браузерный ZIP-движок (`zip.js`/`fflate`) не умеет RAR/7z, а `rarArchive.OpenEntry` на каждый вызов проходит архив с начала. Поэтому при онлайн-чтении RAR/7z один раз перепаковываются в `cache/comics/<fileId>.<size>.<mtime>.cbz` (singleflight + общий `iolimit` + LRU-квота `BOOKCATALOG_COMIC_CACHE_MAX_MB`, по умолчанию 2048 МБ, атомарный `.part` → rename). Сжатые страницы (JPEG/PNG/WebP/AVIF) пишутся методом `Store`, BMP — `Deflate`. Скачивание для офлайн-чтения — `GET /api/v1/publications/file?fileId=…&convert=cbz`.
- Фоновый `library.enrich` считает xxh64-хэши комикс-архивов как обычных plain-файлов; аннотации из них не извлекает (`AnnotationChecked = true`).

## HTTP API

Все маршруты — под `requireAuth`:
- `GET /api/v1/comics/series?libraryId=&search=&publisher=&page=&pageSize=` — страница серий (`catalog.ComicSeriesPage`).
- `GET /api/v1/comics/publishers?libraryId=` — фасет издателей.
- `GET /api/v1/comics/series/detail?seriesId=` — серия с выпусками в порядке чтения, томами, `missingIssues` (по `ComicInfo.Count`, иначе только внутренние разрывы), суммарным прогрессом и `nextUnreadFileId`.
- `GET /api/v1/comics/manifest?fileId=` — манифест читалки: упорядоченные страницы без байтов, `readingDirection`, соседние выпуски (`previousFileId`/`nextFileId`/`nextUnreadFileId`).
- `GET /api/v1/comics/page?fileId=&page=0` — одна страница изображения (JXL/HEIC транскодируются в JPEG); исключён из общего API-таймаута.
- Скачивание оригинала архива — общий `GET /api/v1/publications/file?fileId=` (для plain-файлов folder-источника поддерживается Range).
- Поиск: `GET /api/v1/search/publications?kind=comics` (и `kind=books`) — фильтр по типу библиотеки; в Bleve-запросах сворачивается в `libraryId` без миграции схемы индекса.

## OPDS

Отдельные ветки комиксов в OPDS 1.2 и 2.0 (`req.Kind = comics`): `/opds/comics` и `/opds/v2/comics`, подразделы `/comics/new`, `/comics/titles`, `/comics/series`, `/comics/series/{uuid}` (выпуски в порядке чтения). Фасеты форматов комиксов — CBZ/CBR/CB7/ZIP. MIME-типы `cb7`/`zip`/`rar`/`7z` добавлены в `internal/opds/mime.go`.

## Прогресс чтения

Локатор комиксной читалки — непрозрачный JSON `{"type":"page","page":N,"total":M}`; серверная модель `reading` и sync M3 поддерживают его без миграций. `fraction` должен достигать `>= 0.98` на последней странице для автостатуса «прочитано».

## Тесты

```bash
go test ./internal/catalog/comics ./internal/comics ./internal/catalog/sqlite ./internal/content ./internal/httpserver
```

Фикстуры: синтетические ZIP в тестах + бинарный `internal/catalog/comics/testdata/sample.cb7` (7z с `1.jpg`, `2.jpg`, `10.jpg` и `ComicInfo.xml`).
