# Архитектура книжного и комиксного сервера

Статус: проектная концепция после предварительного аудита inpx-web, Polka, Kavita, Bleve и SignalDB.

Документ фиксирует целевую архитектуру, принятые решения, ограничения существующих систем, требования к реальным источникам, этапы реализации и критерии приёмки. Реализация на момент написания документа ещё не начата.

---

## 1. Видение продукта

Проектируется self-hosted сервер чтения, объединяющий:

- работу inpx-web с большим количеством INPX-каталогов и их вариантов;
- скорость импорта и поиска Polka;
- поддержку книг, комиксов и манги уровня Kavita;
- многопользовательность;
- персональные полки, оценки и рекомендации;
- удобные web-читалки;
- продолжение чтения с сохранённого места на разных устройствах;
- offline-чтение на Desktop и Android с последующей синхронизацией;
- поставку одним standalone-бинарником или одним Docker-контейнером.

В отличии от Polka и ipx-web  INPX здесь является только одним из типов источников, а не основой всей доменной модели.

Книги и комиксы имеют разные каталоги, сканеры, модели метаданных и представления, но используют общую инфраструктуру хранения, поиска, пользователей и синхронизации.

---

## 2. Исходные системы и что из них берём

| Система | Что перенимаем |
|---|---|
| **inpx-web** | Несколько независимых источников, варианты INPX, ZIP/7z, FB2/EPUB, FLibrary/Heimdall, folder mode, OPDS, конвертации как последующее расширение |
| **Polka** | Go, SQLite WAL, идею FTS-поиска, раздельные каталог и пользовательские данные, потоковый импорт, OPDS/KOSync, локальные рекомендации, desktop offline как референс |
| **Kavita** | Разделение типов библиотек, модель серий/томов/выпусков/глав, значимость файловой иерархии, ComicInfo.xml, parser profiles, специализированные comic/manga readers |
| **Bleve** | Встраиваемый Go search engine, Scorch snapshots, русский анализатор, prefix/fuzzy/BM25/facets/SearchAfter, index aliases |
| **SignalDB** | Local-first состояние клиента, Angular signals, IndexedDB/OPFS adapters, persistent outbox, pull/push sync |

### Лицензионные ограничения

- Polka — MIT.
- inpx-web — CC0.
- Bleve — Apache-2.0.
- SignalDB — MIT.
- Kavita — GPL-3.0.

Непосредственное заимствование кода Kavita требует учитывать GPL-3.0. Поведение и правила можно воспроизводить по документации и независимо подготовленным тестам; вопрос лицензии проверяется перед копированием любого кода или больших тестовых наборов.

---

## 3. Реальные библиотеки как исходный стенд

Корень источников:

```text
\\files.0zea.com\Хранилище\архивы библиотек
```

Инвентаризация выполнена read-only.

| Источник | Содержимое | Записей | Объём |
|---|---|---:|---:|
| `fb2.flibusta.lib.rus.ec.7z` | 814 INP + 814 архивов 7z | 819 709 | 88 245 010 956 байт |
| `traum.7z` | 52 INP + 52 архива, FB2/EPUB, `covers`, `images`, `etc` | 185 872 | 19 761 313 488 байт |
| `own` | 392 FB2 и один отдельный 7z; folder mode индексирует только FB2/EPUB | 392 файла | 1 112 884 279 байт |
| **Итого** | Три источника | **1 005 973** | **109 119 208 723 байта** |

Суммарно INPX содержит **1 005 581 запись**, плюс 392 файла в folder-источнике.

### Особенности реальных INPX

Оба INPX:

- являются ZIP-контейнерами;
- содержат UTF-8, что подтверждено проверкой сырых байтов;
- содержат `structure.info`;
- используют структуру с `AUTHOR`, `GENRE`, `TITLE`, `SERIES`, `SERNO`, `FILE`, `SIZE`, `LIBID`, `DEL`, `EXT`, `DATE`, `INSNO`, `LANG`, `LIBRATE`, `KEYWORDS`, `YEAR`, `SOURCELIB`;
- ссылаются на архивы, фактически представленные как `.7z`.

`INSNO` необходимо сохранять в файловом локаторе, даже если в проверенной первой записи он равен нулю.

У Traum присутствуют внешние ресурсы `covers`, `images` и `etc`; их поддержка проверяется отдельным адаптером, а не предполагается автоматически из поддержки обычного INPX.

### Целевой масштаб

Несмотря на текущий объём около 109 ГБ, архитектура рассчитывается на:

- единицы–десятки терабайтов библиотек;
- миллионы записей;
- десятки пользователей;
- среднее NAS-железо;
- разумные offline-загрузки на мобильных устройствах, а не копирование всей библиотеки на телефон.

---

## 4. Основные требования

### 4.1 Функциональные

1. Неограниченное программно количество независимых источников.
2. INPX и folder-источники для FB2/EPUB.
3. Отдельные файловые библиотеки комиксов с сохранением структуры каталогов.
4. FB2, EPUB и PDF для книг.
5. CBZ, CBR и CB7 для комиксов.
6. Быстрый импорт без распаковки всей библиотеки.
7. Мгновенный поиск по метаданным.
8. Многопользовательность и разделение персональных данных.
9. Персональные полки, оценки, история и рекомендации.
10. Чтение в браузере и продолжение с того же места.
11. Offline-чтение на Desktop и Android.
12. Синхронизация прогресса, закладок, заметок, оценок и списков.
13. OPDS и KOSync как развиваемые интеграции.
14. Standalone и Docker без обязательных внешних сервисов.

### 4.2 Нефункциональные

- исходные библиотеки доступны только для чтения и никогда не изменяются приложением;
- импорт одного источника не ломает остальные;
- неудачный импорт не уничтожает активный каталог;
- повторный импорт не меняет идентичность неизменённых публикаций;
- поиск не требует обхода всего каталога в JavaScript;
- чтение и поиск продолжают работать во время импорта;
- память импорта не растёт линейно от размера всей библиотеки;
- база и поисковые индексы размещаются на локальном SSD;
- тяжёлая обработка обложек не блокирует доступность метаданных;
- интерфейс полностью работает после повторного открытия скачанной книги без сети.

---

## 5. Ключевые архитектурные решения

| Область | Решение |
|---|---|
| Backend | Go, модульный монолит |
| Web UI | Angular, standalone components, Angular Signals |
| System of record | SQLite |
| Search | Bleve как основной кандидат; SQLite FTS5 как benchmark/fallback |
| Client local state | SignalDB + IndexedDB |
| Большие offline-файлы | Отдельный DownloadManager + OPFS |
| Readers | Оценка foliate-js; PDF.js; специализированный comic reader при необходимости |
| Sync | SignalDB SyncManager поверх собственного cursor-based REST API |
| Realtime | WebSocket/SSE только как ускоритель pull, не как гарантия доставки |
| Развёртывание | Один standalone-бинарник или один Docker-контейнер |
| Источники | Read-only INPX/folder, независимые поколения импорта |
| Каталоги | Отдельные книги и комиксы при общей инфраструктуре |

Микросервисы, Elasticsearch, OpenSearch, отдельный Meilisearch, Redis, Kafka и обязательный PostgreSQL в базовую архитектуру не входят.

---

## 6. Общая архитектура

```text
 INPX / книжные папки / комиксные деревья
                    │
          Адаптеры и сканеры источников
                    │
        Нормализация и staging-генерации
                    │
        ┌───────────┴─────────────┐
        │                         │
 catalog.sqlite              users.sqlite
 публикации, файлы,          пользователи, прогресс,
 источники, серии            оценки, полки, sync journal
        │                         │
        │                         │
 Bleve indexes               cursor-based sync API
 по источникам и поколениям       │
        │                         │
        └───────────┬─────────────┘
                    │
              Go HTTP API
                    │
        ┌───────────┼──────────────┐
        │           │              │
 Angular PWA       OPDS          KOSync
        │
 SignalDB + DownloadManager + Readers
 IndexedDB  OPFS files       FB2/EPUB/PDF/CBZ/CBR/CB7
```

---

## 7. Standalone и Docker

### 7.1 Жёсткое ограничение поставки

Приложение поставляется:

- одним standalone-бинарником; или
- одним Docker-контейнером.

На машине пользователя не требуются Node.js, Angular CLI, Python, Java, внешняя БД или отдельный поисковый сервер.

### 7.2 Standalone

В бинарник включаются:

- Go HTTP server;
- pure-Go SQLite через `modernc.org/sqlite`;
- Bleve без build tag `vectors`;
- Angular production build через `go:embed`;
- reader assets, включая PDF.js и выбранный EPUB/FB2 engine;
- импортёры и сканеры;
- offline/sync API;
- миграции и служебные команды;
- ZIP/7z/RAR readers на pure Go, насколько позволяют выбранные библиотеки.

Векторный поиск не включается в базовую сборку. Это исключает FAISS и связанный native stack. Целевой режим сборки — `CGO_ENABLED=0`, если итоговые archive/image dependencies его подтверждают.

Основные команды:

```text
book-catalog serve
book-catalog import
book-catalog scan
book-catalog reindex
book-catalog backup
book-catalog restore
book-catalog healthcheck
```

Desktop standalone запускает локальный сервер на loopback и открывает локальный UI. Этот режим автономен по определению. Native WebView wrapper остаётся необязательным; базовый вариант может использовать браузер/PWA.

### 7.3 Docker

Один multi-stage Dockerfile:

1. Собирает Angular.
2. Собирает Go binary.
3. Формирует минимальный runtime image.
4. Запускает приложение от non-root пользователя.
5. Предоставляет healthcheck самим бинарником.

Целевые образы:

- `linux/amd64`;
- `linux/arm64`.

Логические тома:

```text
/data        — SQLite, конфигурация, Bleve, постоянные данные
/cache       — обложки, подготовленные книги, временные файлы
/library/... — read-only библиотеки
```

`/data` и желательно `/cache` должны находиться на локальном SSD, а не на SMB/NFS. Сетевыми могут быть сами библиотеки.

### 7.4 Данные не обязаны быть одним файлом

Исполняемый файл один, но постоянное состояние состоит из нескольких файлов:

```text
/data/catalog.sqlite
/data/users.sqlite
/data/config.json
/data/search/<source>/<generation>/
```

Bleve и кэши являются перестраиваемыми. Критичны пользовательские данные, конфигурация и стабильная идентичность каталога.

---

## 8. Два доменных каталога

### 8.1 Принцип разделения

Книги и комиксы разделяются на уровне:

- типа библиотеки;
- сканера;
- модели метаданных;
- серий и участников;
- поисковых документов;
- API-проекций;
- пользовательского интерфейса;
- рекомендаций и OPDS-веток.

Общими остаются:

- SQLite;
- Bleve;
- пользователи;
- offline downloads;
- синхронизация;
- файловый кэш;
- deployment.

### 8.2 Описание библиотеки

```text
Library
├── id
├── name
├── kind: books | comics
├── source type: inpx | folder
├── root path
├── catalog path для INPX
├── parser profile
├── scanner settings
├── enabled
├── active generation
└── последний статус импорта
```

Примеры:

```text
Flibusta  — books / inpx
Traum     — books / inpx
Own       — books / folder
Comics    — comics / folder / parser=comic
Manga     — comics / folder / parser=manga
ComicVine — comics / folder / parser=comic_vine
```

### 8.3 UI и поиск

В Angular присутствуют отдельные разделы:

```text
Книги
Комиксы
```

Общий поиск является дополнительным режимом:

```text
Все | Книги | Комиксы
```

По умолчанию разделяются главные страницы, фильтры, серии, рекомендации и представления карточек.

---

## 9. Модель данных

### 9.1 Общие сущности

```text
libraries
sources / import generations
series
publications
publication_contributors
media_files
scan_issues
import_jobs
```

Каждая запись принадлежит библиотеке с обязательным `library_kind`.

### 9.2 Книги

```text
Book / Publication
├── UUID
├── Library ID
├── Title / SortTitle
├── Language
├── Genres / Keywords
├── Year / Added
├── ISBN
├── Series + SeriesNumber
└── MediaFile[]
```

Участники имеют роли: author, translator и другие.

### 9.3 Комиксы

```text
ComicSeries
├── UUID
├── Library ID
├── Publisher / Imprint
├── Name / LocalizedName / SortName
├── StartingVolumeYear
├── SeriesFolderPath
├── PublicationStatus
├── AgeRating
└── Volume[]
     └── Chapter / Issue / Special[]
          └── MediaFile[]
```

Правила:

- том может отсутствовать;
- глава может существовать без тома;
- диапазоны `1-6` и дробные номера `25.5` сохраняются в исходном виде;
- для сортировки создаются отдельные вычисленные поля;
- спецвыпуски не смешиваются с обычной нумерацией;
- участники имеют роли writer, penciller, inker, colorist, letterer, cover artist, editor, translator и другие.

### 9.4 MediaFile

Физический файл описывается не просто расширением, а локатором:

```text
MediaFile
├── UUID
├── Publication UUID
├── Library ID
├── SourceItemKey
├── RelativePath / ArchivePath
├── InnerPath
├── INSNO
├── ContainerKind
├── Format
├── Size
├── Mtime
├── Hash, если вычислен
└── Availability
```

Одна публикация может иметь несколько физических представлений, но в первой версии автоматическое слияние публикаций из разных источников ограничено консервативными правилами.

### 9.5 Стабильная идентичность

Первичные ключи catalog — UUIDv7. В SQLite они хранятся как `BLOB(16)`, таблицы создаются `WITHOUT ROWID`, отдельные числовые rowid и параллельный текстовый UUID не используются. В JSON API идентификаторы отдаются в стандартном строковом UUID-виде.

Для синхронизации и пользовательских данных применяются:

- стабильный `publicationUuid`;
- стабильный `fileUuid`;
- `sourceItemKey` для повторного импорта;
- `renditionUuid`, если у одной публикации несколько представлений.

Пример ключа INPX-записи строится из source ID и доступных внешних полей, включая LIBID, archive/file, INSNO и format. Для folder-источника первичным ключом служит относительный путь; по хэшу позднее можно распознавать переименование.

Прогресс не должен зависеть от очереди вставки записей в SQLite.

---

## 10. Импорт книжных источников

### 10.1 Единый конвейер

```text
INPX adapter ────┐
                 ├──> NormalizedRecord ──> staging ──> SQLite + Bleve
Folder adapter ──┘
```

`NormalizedRecord` содержит:

- source item key;
- метаданные публикации;
- участников и роли;
- серию и номер;
- тип публикации;
- язык, жанры, ключевые слова;
- ISBN и год;
- файловый локатор;
- формат, размер, дату;
- LIBID, INSNO, SOURCELIB;
- признак удаления;
- исходные данные для диагностики.

### 10.2 INPX-совместимость

Требуется семейство адаптеров, а не один жёсткий parser:

- ZIP/7z-контейнеры;
- UTF-8, CP1251 и другие реально встречающиеся кодировки;
- BOM;
- разные версии `.inp`;
- `structure.info` и fallback structure;
- варианты разделителей и порядка полей;
- MyHomeLib/Flibusta;
- FLibrary/Heimdall;
- ZIP↔7z archive name mismatch;
- внешние covers/images;
- сжатые EPUB, требующие восстановления;
- дополнительные reviews/ratings/author metadata как последующие расширения.

Для каждого источника доступны:

- автоматическое определение диалекта;
- ручной выбор схемы;
- предпросмотр распознанных записей;
- отчёт о пропущенных и повреждённых строках.

Нужен тестовый корпус реальных и синтетических INPX. Проверенные текущие источники UTF-8, но заявленная всеядность требует отдельных encoding tests.

### 10.3 Folder mode для книг

Folder mode повторяет и расширяет сценарий inpx-web:

- рекурсивный поиск `.fb2` и `.epub`;
- отсутствие следования по directory symlinks;
- инвентаризация `relative path + size + mtime`;
- повторный разбор только новых и изменённых файлов;
- извлечение title/authors/series/language/genres/ISBN;
- fallback на имя файла;
- пометка исчезнувших файлов недоступными;
- ошибка сканирования не очищает прежний индекс;
- исходные файлы не изменяются;
- отдельные архивы внутри folder mode не сканируются, если это явно не включено другим типом источника.

Позднее тот же файловый infrastructure может обрабатывать комиксные форматы, но через комиксный scanner, а не книжный folder parser.

---

## 11. Атомарные поколения импорта

Обновление одного источника не затрагивает остальные.

Алгоритм:

1. Проверить доступность источника.
2. Вычислить fingerprint INPX или файловой инвентаризации.
3. Пропустить работу, если источник и parser version не изменились.
4. Потоково прочитать записи в staging.
5. Построить связи и новый Bleve index.
6. Связать неизменённые записи с прежними publication UUID.
7. Проверить ошибки и сформировать отчёт.
8. Атомарно опубликовать новое поколение в catalog/search coordinator.
9. Переключить активный alias.
10. Удалить старое поколение после завершения активных запросов.
11. Запустить фоновые covers/thumbnails/analysis.

При ошибке активная генерация не меняется.

Для согласованности SQLite и Bleve используется единый `CatalogView`:

```text
CatalogView
├── catalog revision
├── source generations
└── активный Bleve alias
```

Запрос удерживает snapshot view. Переключение выполняется атомарно на уровне приложения, а старый view закрывается после завершения его запросов.

---

## 12. Комиксный сканер

### 12.1 Физическая иерархия является метаданными

Для каждого файла сохраняются:

```text
library_id
relative_path
parent_directory
series_directory
filename
size
mtime
parser_version
```

Пример:

```text
Library Root
└── Publisher A
    └── Series Name A
        ├── Series Name A - v01.cbz
        ├── Series Name A - v02.cbz
        └── Specials
            └── Artbook 1.cbz
```

Получаем:

```text
series_directory = "Publisher A/Series Name A"
relative_path    = "Publisher A/Series Name A/Specials/Artbook 1.cbz"
parent_directory = "Publisher A/Series Name A/Specials"
```

Приложение не переименовывает и не перемещает файлы.

### 12.2 Parser profiles

| Профиль | Основное правило |
|---|---|
| `manga` | Иерархия серии, тома и главы, русские и азиатские маркеры |
| `comic` | Гибкий разбор серии, выпусков `#`, томов и годов |
| `comic_vine` | `ComicInfo.Series + Volume` приоритетнее пути; иначе `Series (Volume Year)` из папки |

Профили нужны потому, что у них разная семантика серии, специальных выпусков и приоритета метаданных.

### 12.3 Этапы сканирования

#### Инвентаризация

Читаются только имена, относительные пути, размеры и mtime. Архивы на этом этапе не открываются.

Directory mtime используется только как подсказка. Полная инвентаризация путей остаётся периодической, поскольку rename/move не всегда меняют mtime каталогов на всех ФС и SMB.

#### Группировка

Файлы одной серии должны находиться внутри одного поддерева библиотеки.

Не угадываются молча:

- файлы в корне;
- параллельные одноимённые series directories;
- несколько серий в одной папке;
- конфликт пути и ComicInfo.

Они попадают в диагностический отчёт.

#### Разбор имён

Поддерживаются постепенно расширяемые правила:

- `v01`, `vol.01`, `volume 1`;
- `T3`, `Том 3`;
- `c003`, `ch.3`, `chapter 3`, `Глава 3`;
- `#001`;
- `25.5`;
- `1-6`;
- `SP01`;
- годы и `Series Name (2004)`;
- маркеры языков, поддерживаемые Kavita, по мере добавления тестов.

Для каждого файла можно увидеть результат:

```text
parsed series
volume
chapter
special marker
unparsed filename
```

#### ComicInfo.xml

`ComicInfo.xml` ищется в корне архива и читается только для новых/изменённых файлов.

Минимальный набор:

- `Series`, `LocalizedSeries`, `SeriesSort`;
- `Title`;
- `Number`;
- `Volume`;
- `Count`;
- `Summary`;
- `Publisher`, `Imprint`;
- `Year`, `Month`, `Day`;
- роли участников;
- `Genre`, `Tags`;
- `PageCount`;
- `LanguageISO`;
- `Format`;
- `StoryArc`, `StoryArcNumber`;
- `AgeRating`;
- `GTIN`.

Полезно сохранять исходный ComicInfo или нормализованное представление и `parser_version`, чтобы улучшение parser не требовало повторного чтения терабайтов архивов по сети.

#### Публикация и фоновые задачи

Сначала доступны навигация и поиск. Затем отдельная очередь:

- извлекает covers;
- определяет страницы;
- читает размеры изображений;
- создаёт thumbnails;
- при необходимости вычисляет hashes.

### 12.4 Специальные выпуски

- В `comic` учитываются ComicInfo `Format` и `SP##`.
- В `comic_vine` для принудительного Special используется прежде всего `SP##`.
- Название папки `Specials` само по себе не должно молча менять смысл файла вопреки профилю.
- `Annual`, `TPB`, `Omnibus`, `One Shot` и другие значения обрабатываются согласно правилам профиля, а не универсальной эвристикой.

### 12.5 Диагностика

Коды проблем:

```text
root_level_file
parallel_series_directory
multiple_series_in_directory
metadata_directory_conflict
unparsed_filename
duplicate_issue_number
missing_issue_number
archive_read_error
comicinfo_parse_error
```

Пользователь может вручную подтвердить объединение или переназначение серии.

### 12.6 Представление комиксов

```text
Издатель / серия → тома → выпуски → спецвыпуски
```

Дополнительно:

- порядок чтения;
- следующий непрочитанный выпуск;
- продолжить серию;
- missing issues по ComicInfo.Count;
- RTL/LTR;
- webtoon;
- age rating;
- исходный путь;
- диагностика сканера.

---

## 13. SQLite

### 13.1 Разделение баз

`catalog.sqlite`:

- источники;
- публикации;
- серии;
- файлы;
- поколения импорта;
- scan issues.

`users.sqlite`:

- пользователи и сессии;
- прогресс;
- закладки, highlights, notes;
- оценки;
- полки;
- reader preferences;
- sync journal.

Разделение защищает пользовательские данные от перестроения каталога, но стабильная идентичность всё равно обязательна.

### 13.2 Конкурентность

Текущий Polka-подход `SetMaxOpenConns(1)` не переносится.

Целевая схема:

- один writer;
- пул readers в WAL;
- короткие пакетные транзакции;
- длительная работа в staging;
- атомарная публикация поколения;
- фоновые тяжёлые задачи вне основного writer path.

SQLite остаётся system of record. Bleve не хранит отношения и не используется как реляционная БД.

---

## 14. Bleve и поиск

### 14.1 Почему Bleve

- встраивается в Go-процесс;
- не требует sidecar;
- постоянный Scorch index со snapshot-чтением;
- русский анализатор и custom analyzers;
- prefix, fuzzy, Boolean, BM25, facets;
- SearchAfter/SearchBefore;
- index aliases;
- Apache-2.0;
- без vectors подходит для standalone без native FAISS.

### 14.2 Что индексируется

Минимальный search document:

```text
publication UUID
library kind
source ID
title / normalized title / exact title
authors / contributors
series / localized series
publisher / imprint
volume / chapter при необходимости
language
formats
genres / tags
year / added date
rating
поля сортировки
```

Bleve возвращает страницу UUID, после чего API пакетно загружает карточки из SQLite. Полные отношения и содержимое книг в индекс не помещаются.

### 14.3 Индексы по источникам

```text
search/flibusta/<generation>/
search/traum/<generation>/
search/own/<generation>/
search/<comic-library>/<generation>/
```

Alias:

```text
booksSearchAlias
comicsSearchAlias
globalSearchAlias
```

Обновление источника строит новый индекс рядом со старым. После успешного импорта alias переключается, старое поколение удаляется позднее.

Поиск конкретного источника может выполняться только в его индексе.

Первоначально публикация принадлежит одному источнику. Сквозная дедупликация между источниками добавляется отдельно, чтобы не разрушить независимость индексов и атомарность обновлений.

### 14.4 Разделение поиска и каталога

Bleve:

- быстрый поиск;
- ранжирование;
- подсказки;
- prefix/fuzzy при ограничениях;
- facets;
- поисковые страницы.

SQLite:

- алфавитный каталог;
- отношения;
- серии и выпуски;
- файловые локаторы;
- пользовательские фильтры;
- выборки по прогрессу и полкам.

### 14.5 Нормализация

Требуются тесты для:

- Unicode;
- `ё/е`;
- русского и английского;
- смешанных Cyrillic/Latin слов;
- ISBN;
- имён и фамилий без нежелательной морфологии;
- prefix search по словам, а не только по всей строке.

Рекомендуемые поля:

- exact keyword для точного поиска и сортировки;
- normalized text для названий;
- отдельный analyzer для авторов;
- keyword fields для фильтров;
- doc values для сортировки/facets.

Fuzzy по очень коротким строкам ограничивается или отключается. Подсказки имеют минимальную длину и лимиты.

### 14.6 Пагинация и счётчики

- Для нумерованных страниц UI используется привычный `page/pageSize`; внутри он может применять `OFFSET`, но произвольный переход на очень глубокие страницы миллионного каталога не является главным сценарием.
- Для бесконечного скролла и глубокой выборки используется cursor/keyset pagination: клиент передаёт  `nextCursor`, backend сравнивает последний `(sort, id)` с индексом и не выполняет глубокий `OFFSET`.
- Дефолтная сортировка — `id ASC`; UUIDv7 в бинарном виде даёт стабильный и в основном временной порядок.
- Для Bleve-поиска применяется SearchAfter с детерминированным `_id` tie-break.
- Точный `COUNT(*)` не выполняется без необходимости на каждый ввод символа.
- Счётчики и популярные facets кэшируются или вычисляются заранее.

### 14.6.1 Производительность на продуктовых объёмах

Замеры на каталоге ~2 млн публикаций (Bleve scorch, ~2 ГБ):

- Полнотекстовый запрос Bleve — десятки миллисекунд.
- Пустой запрос без фильтров («просто каталог») Bleve выполняет как MatchAll с обходом всех документов и сортировкой (~1,5 с), поэтому browse-запросы маршрутизируются напрямую в SQLite по индексам `(sort_title, id)` и `(created_at, id)` — миллисекунды.
- Фасетные запросы значений фильтров (authors/keywords/series/genres) — секунды на полном обходе индекса. У `*_display`-полей включены DocValues: без них фасет читает термы из инвертированного индекса и на ~2 млн документов занимает в 2–5 раз больше времени. Значения фильтров кэшируются в памяти сервиса поиска (инвалидация при синхронизации библиотеки, TTL 15 мин) и прогреваются фоново после реиндекса; повторные и prefix-запросы — миллисекунды.

### 14.7 Причина медленного поиска в inpx-web

По коду `DbSearcher.js` проблемный путь может включать:

```text
обход записей → JS filters → dedupe → сортировка всего результата → slice страницы
```

Фильтр источника также может обходить всю таблицу книг. Кэш помогает только на повторном запросе.

В новой системе недопустимы:

- полный массив каталога в JavaScript;
- сортировка миллиона записей перед страницей;
- source filter обходом всех записей;
- обязательное построение полного результата ради 100 карточек.

### 14.8 Bleve против SQLite FTS5

| Критерий | Bleve | SQLite FTS5 |
|---|---|---|
| Внешний процесс | Не нужен | Не нужен |
| Standalone | Да, без vectors | Да |
| Русская морфология | Готовый анализатор | Требует расширений/подготовки |
| Prefix/fuzzy/facets | Полноценнее | Ограниченнее |
| SearchAfter | Встроен | Реализуется вручную |
| Source indexes + aliases | Естественно | Требует собственной схемы |
| Память и диск | Вероятно больше | Вероятно меньше |
| Транзакции с каталогом | Нужна координация | В одной БД |
| Восстановление | Перестроение | Можно копировать с БД |

Окончательный primary engine выбирается после A/B benchmark. Интерфейс `SearchEngine` изолирует остальную систему от выбора.

### 14.9 Benchmark на реальных данных

Для Bleve и FTS5 с одинаковыми документами измеряются:

- полный импорт;
- RSS и peak memory;
- размер индекса;
- холодный запуск;
- поиск автора, названия, серии;
- короткие русские prefixes;
- фильтр источника;
- широкий запрос с сотнями тысяч совпадений;
- p50/p95/p99;
- поиск во время индексации;
- обновление одного источника;
- принудительное завершение процесса и восстановление.

---

## 15. Файловый слой и кэши

### 15.1 Проблемы текущего Polka-подхода

В Polka обнаружены:

- повторное открытие и сканирование архивов;
- полное чтение EPUB в память;
- parsed books cache без byte-budget;
- отсутствие полноценного HTTP Range;
- общий 30-секундный desktop HTTP timeout;
- отсутствие RAR/CBR;
- offline EPUB defect в connected desktop.

Эти решения не переносятся на большие книги и комиксы.

### 15.2 ContentService

Единый интерфейс:

```text
Open(locator)
OpenRange(locator, offset, length)
ReadManifest(locator)
ReadEntry(locator, innerPath)
Prepare(locator, targetCache)
```

Поддерживаются:

- обычные файлы;
- ZIP;
- 7z;
- RAR/CBR через выбранную библиотеку;
- вложенные книжные архивы;
- FLibrary packed EPUB;
- sidecar covers/images.

### 15.3 Кэши

- archive directory LRU;
- prepared book disk cache;
- persistent covers/thumbnails;
- single-flight на один ресурс, чтобы не распаковывать его параллельно;
- LRU по байтам, а не только по количеству;
- временные `.part` файлы и атомарная публикация результата.

Для solid 7z случайный доступ может требовать большой работы. Поэтому повторное извлечение из того же архива кэшируется.

Большие EPUB/PDF/CBZ/CBR/CB7 не загружаются целиком в память Go без необходимости. Для форматов, которым нужен random access, используется локальный prepared file.

---

## 16. Читалки

### 16.1 Кандидаты

- foliate-js оценивается как общий engine для EPUB/FB2/CBZ;
- PDF.js для PDF;
- специализированный ComicReader добавляется, если foliate-js не закрывает требования;
- безопасный FB2-to-HTML остаётся возможным fallback.

### 16.2 Что проверить в reader prototype

- EPUB CSS и layout;
- CFI и восстановление позиции;
- FB2 footnotes/images;
- CBZ large pages;
- local Blob offline;
- Android memory;
- одинаковое поведение online и offline.

### 16.3 Общий Reader API

```text
ReaderManifest
openResource
locator
progress
next/previous
```

Online file и offline file должны использовать один reader engine. Это устраняет раздвоение online/offline путей Polka.

### 16.4 Локаторы

| Формат | Локатор |
|---|---|
| EPUB | CFI + href + text anchor |
| FB2 | section/XPath + offset + text anchor |
| PDF | page + position/scale |
| Comic | page + reading mode |
| Любой | overall percentage для полок и статистики |

Текстовый якорь помогает восстановить позицию после незначительного изменения файла или reader engine.

### 16.5 Возможности текстовой читалки

- scrolling и paged mode;
- шрифт, line-height, margins, columns;
- light/sepia/dark;
- оглавление;
- footnotes;
- bookmarks/highlights/notes;
- внутренний поиск;
- восстановление позиции после изменения настроек.

EPUB HTML требует sanitization/CSP/isolation, если используется авторский HTML.

### 16.6 Комиксная читалка

- single/double page;
- LTR/RTL;
- fit width/height/original;
- continuous scrolling;
- webtoon;
- prefetch соседних страниц;
- переход к следующему выпуску;
- LRU и освобождение bitmap/canvas;
- естественная сортировка страниц;
- исключение `cover`/`folder` изображений согласно правилам сканера.

Нельзя рендерить весь архив или все canvas одновременно.

---

## 17. Многопользовательность

Базовый набор:

- admin и reader;
- отдельные прогресс, оценки, история, полки и настройки;
- Argon2id;
- сессии и токены устройств;
- OPDS credentials;
- открытый режим для доверенной домашней сети как опция;
- фильтр источника в UI.

Доступ к источникам первоначально не усложняется обязательной ACL-моделью. Если появятся ограничения, они добавляются на уровне library/source и age rating.

Offline-доступ возможен только для ранее авторизованного профиля на конкретном устройстве.

При logout предусматривается очистка локальных данных. Локальные коллекции разделяются по `userId`.

---

## 18. Offline-архитектура

### 18.1 Что сохраняется

- application shell;
- readers;
- карточки скачанных публикаций;
- covers;
- книги и комиксы;
- необходимые resources;
- прогресс;
- bookmarks/highlights/notes;
- ratings/lists;
- sync outbox.

Весь миллионный каталог на клиент не копируется. Offline-поиск в первой версии ограничивается скачанными публикациями.

### 18.2 SignalDB

Локальные коллекции:

```text
readingProgress
bookmarks
highlights
notes
ratings
shelves
shelfItems
readerPreferences
downloadedPublications
syncMetadata
```

SignalDB обеспечивает:

- немедленную локальную запись;
- optimistic UI;
- Angular signals;
- persistent outbox;
- pull/push;
- сохранение несинхронизированных изменений после перезапуска.

Типы SignalDB не разносятся по компонентам. Доступ инкапсулируется в `LocalState` и `SyncGateway`, чтобы библиотеку можно было заменить.

### 18.3 Где SignalDB не используется

- нет полной локальной реплики каталога;
- нет неиндексированных запросов по большим коллекциям;
- нет книг как больших JSON-документов;
- нет автоматической серверной логики конфликтов только на основании client replay.

`DefaultDataAdapter`, загружающий всё в память, не используется для больших растущих коллекций. Выбирается подходящий async adapter и IndexedDB indices.

### 18.4 DownloadManager

SignalDB хранит манифест:

```text
DownloadedPublication {
  publicationId,
  fileId,
  format,
  state: downloading | ready | failed,
  bytesTotal,
  bytesReceived,
  localLocator,
  checksum,
  createdAt
}
```

OPFS хранит бинарные файлы:

```text
/books/<publication-uuid>/<file-uuid>.part
/books/<publication-uuid>/<file-uuid>.epub
/books/<publication-uuid>/<file-uuid>.cbz
/books/<publication-uuid>/resources/...
```

DownloadManager отвечает за:

- resume;
- checksum;
- `.part → ready`;
- quota handling;
- свободное место;
- удаление;
- `navigator.storage.persist()`;
- выбор original/optimized comic pages;
- idle timeout вместо общего короткого timeout на весь файл.

Angular Service Worker кэширует app shell, но не скачивает автоматически все API-ответы и книги.

### 18.5 Desktop и Android

Desktop standalone уже автономен. Connected desktop/PWA использует общий browser offline stack.

Android получает PWA с явными downloads. Ограничения:

- хранилище ограничено квотой ОС/браузера;
- ОС может вытеснять данные при нехватке места;
- гарантированное хранение сотен гигабайт не обещается;
- для очень больших локальных коллекций нужен desktop/native режим.

---

## 19. Синхронизация клиентов

### 19.1 Основной принцип

Go-сервер является источником истины и отвечает за версии, права и конфликты. SignalDB управляет клиентским local-first состоянием.

### 19.2 Серверный журнал

Для каждого пользователя:

```text
server_seq
user_id
entity_type
entity_id
operation
payload
timestamp
```

Cursor — это позиция в серверном журнале, а не время устройства.

### 19.3 Pull

```http
GET /api/v1/sync/pull?cursor=183746&limit=500
```

Пример ответа:

```json
{
  "changes": {
    "added": [],
    "modified": [],
    "removed": []
  },
  "nextCursor": 184021,
  "hasMore": false
}
```

Это соответствует incremental changes mode SignalDB. Полный snapshot при каждой синхронизации не передаётся.

### 19.4 Push

```http
POST /api/v1/sync/push
```

Пакет содержит:

- device ID;
- изменения;
- стабильные UUID;
- base versions;
- идемпотентные operation/batch IDs.

Сервер:

1. проверяет пользователя и права;
2. применяет пакет транзакционно;
3. отсекает повторы;
4. возвращает ack/conflicts;
5. пишет изменения в журнал для других устройств.

### 19.5 Live updates

WebSocket/SSE только сообщает клиенту, что пора выполнить pull. Потерянное realtime-сообщение не приводит к потере данных, потому что cursor-based pull остаётся механизмом восстановления.

### 19.6 Конфликты

| Данные | Правило |
|---|---|
| Позиция чтения | Последняя версия по HLC/времени с device tie-break; никогда не `max(progress)` |
| Оценка | Last-write-wins по версии |
| Закладка | Merge по UUID, удаление через tombstone |
| Заметка | Версии; при содержательном конфликте допускается сохранение двух версий |
| Полки | Add/remove с tombstones, а не только union |
| Настройки reader | Per-device отдельно от глобальных |
| Файл | Не синхронизируется между устройствами |
| Download manifest | Локальное состояние устройства |

Прогресс включает:

```text
publicationUuid
fileUuid / renditionUuid
format
locator
overall
readingSessionUuid
updatedAt
deviceId
version
```

Пользователь может намеренно вернуться назад по книге; такая позиция не должна отбрасываться.

### 19.7 KOSync

Polka предоставляет основу OPDS/KOSync, но её текущий мост ограничен:

- KOReader → web преимущественно передаёт процент;
- точный xpointer не становится web locator;
- web → KOSync не является полным двусторонним sync.

В новой системе требуется отдельный mapping между KOReader progress и общим ReaderLocator, либо честное документирование ограничений.

---

## 20. Рекомендации

Сначала полностью локальные, без обязательных AI/external services:

1. Продолжить начатую серию.
2. Следующий непрочитанный выпуск.
3. Похожие по авторам, жанрам, сериям и ключевым словам.
4. На основании оценок, полок и истории.
5. Новинки интересующих жанров.
6. Популярное среди пользователей сервера.
7. Скрытие прочитанного и «неинтересно».

Каждая рекомендация должна иметь объяснение:

```text
«Потому что вы читаете…»
«Похожие жанры и автор»
«Следующий выпуск серии»
```

Книжные и комиксные рекомендации разделяются по умолчанию, чтобы история одного типа не загрязняла другой.

Вычисления выполняются фоном и кэшируются. Тяжёлые SQL с большими динамическими списками ID не выполняются при каждом открытии главной страницы.

Внешние FantLab, Open Library, Google Books и другие источники — только opt-in.

---

## 21. OPDS и интеграции

Планируются отдельные ветки:

```text
/opds/books
/opds/comics
```

Возможности:

- источники;
- авторы и серии;
- поиск;
- новинки;
- личная полка «Читаю сейчас»;
- правильные MIME для книг и комиксов;
- acquisition links на исходные/подготовленные форматы.

Дополнительные интеграции:

- KOSync;
- email/Kindle;
- конвертации;
- внешние metadata providers;
- reading lists/CBL;
- annotations.

Тяжёлые конвертеры не входят в обязательный минимальный runtime. Если появятся, они запускаются отдельным worker-процессом из того же приложения или optional image variant, не нарушая базовую поставку.

---

## 22. Безопасность и устойчивость

Обязательные меры:

- read-only источники;
- запрет path traversal;
- безопасная работа с symlink;
- лимиты количества archive entries;
- лимиты размера распакованного файла и суммарного объёма;
- защита от decompression bombs;
- лимиты пикселей изображений;
- безопасные внутренние archive paths;
- EPUB sanitization/CSP/iframe isolation;
- авторизация API, downloads, OPDS и WebSocket;
- rate limit на login и тяжёлые операции;
- HTTPS для не-localhost PWA;
- отсутствие раскрытия физических путей сервера в обычном UI;
- транзакционные `.part` файлы;
- восстановление после crash во время импорта и downloads.

SignalDB и OPFS сами по себе не шифруют книги, прогресс и заметки. Защита локальных данных зависит от устройства; отдельное шифрование может быть добавлено позднее.

---

## 23. Angular-архитектура

### 23.1 Features

```text
Books catalog
Comics catalog
Search
Source administration
Publication page
Comic series page
Shelves
Text reader
Comic reader
PDF reader
Downloads
Sync
User administration
Scan diagnostics
```

### 23.2 Services

```text
CatalogApi          — серверный каталог и Bleve-поиск
LocalState          — SignalDB collections
SyncGateway         — pull/push и ответы сервера
DownloadManager     — OPFS, resume, checksum
ReaderRegistry      — FB2/EPUB/PDF/CBZ/CBR/CB7
ReaderPosition      — локаторы и немедленный прогресс
OfflineStorage      — quotas, persistence, cleanup
AuthSession         — online login и offline session
```

Используются standalone components и Angular Signals.

### 23.3 Сборка

```text
Angular build
      ↓
dist/browser + reader assets
      ↓
go:embed
      ↓
один Go binary / один Docker image
```

React frontend Polka не сохраняется. Polka рассматривается как backend-референс и источник отдельных модулей, а не как форк всего UI.

---

## 24. Аудит Polka

### 24.1 Что можно сохранить

- Go backend approach;
- SQLite WAL;
- раздельную users DB;
- Argon2id и sessions;
- FB2 parser;
- OPDS/KOSync как основу;
- локальные recommender ideas;
- desktop offline как референс;
- pure-Go archive dependencies после benchmark.

### 24.2 Критические ограничения

#### Один источник

Схема книги содержит `folder + file + ext` и один library root. Нужны source-aware locators.

#### Нестабильные ID после replace

Replace очищает и пересоздаёт книги. Пользовательские строки остаются, но `book_id` может больше не указывать на ту же книгу.

#### Одно SQLite connection

`SetMaxOpenConns(1)` сериализует чтение и запись, несмотря на WAL.

#### Полная перестройка индексов

Импорт рассчитан на пустую БД и глобальное построение indexes/FTS, а не независимые источники.

#### Поиск требует доработки

Есть `COUNT(*)`, OFFSET, дополнительные сортировки и агрегаты. Это лучше JS-обхода inpx-web, но не гарантия целевой задержки.

#### Нет folder source

Есть upload книг, но нет полноценного рекурсивного folder scanner.

#### Нет web offline

Manifest существует, но service worker, IndexedDB/OPFS, app shell и offline downloads отсутствуют.

#### Snapshot sync

Desktop передаёт полный state, зависит от timestamps и локальных IDs, плохо распространяет удаления.

#### Offline EPUB defect

В connected desktop offline EPUB возвращает `fileUrl`, тогда как frontend ожидает chapters. Подтверждённый текущий дефект.

#### Файловые ограничения

- EPUB целиком в память;
- reader cache без byte-budget;
- нет полноценного Range;
- 30-секундный общий download timeout;
- upload limit 512 MiB;
- нет CBR.

### 24.3 Стратегия использования

Не переносить текущую catalog schema без изменений. Сначала стабильная идентичность, источники, поколения и reader pools. Angular UI разрабатывается отдельно.

---

## 25. Производительность и критерии приёмки

### 25.1 Первый вертикальный срез

Обязательный стенд:

- Flibusta: 819 709 записей;
- Traum: 185 872 записи;
- Own: 392 FB2;
- суммарно больше миллиона записей.

Критерии:

1. Все записи импортированы без ручной подготовки.
2. Корректно обработаны UTF-8, INSNO и 7z locators.
3. Folder source обновляется независимо.
4. Повторный импорт одного источника не меняет остальные.
5. Ошибочный INPX не уничтожает активный каталог.
6. Publication UUID неизменённых книг сохраняются.
7. Прогресс не переезжает на другие книги после reimport.
8. Source filter не обходит всю таблицу.
9. Поиск работает во время импорта.
10. Чтение продолжается во время импорта.
11. Память импорта не растёт линейно от размера всего каталога.

### 25.2 Целевые задержки

На согласованном среднем NAS с локальным SSD:

- типовой warm search — цель p95 до 100 мс;
- холодные и широкие запросы измеряются отдельно;
- UI получает только текущую страницу;
- десятки пользователей не вызывают полную сериализацию всех reads.

Цифры подтверждаются benchmark, а не считаются заранее гарантированными.

### 25.3 Offline acceptance

- Скачанные FB2/EPUB/PDF/CBZ открываются после полного потери сети.
- После перезапуска браузера сохраняется точная позиция.
- Offline progress переживает перезапуск до синхронизации.
- Два устройства после reconnect сходятся к корректному состоянию.
- Возврат назад по книге синхронизируется корректно.
- Удаления закладок и элементов списков распространяются.
- Повторный push не создаёт дубликаты.

### 25.4 Comics acceptance

- Серия не создаётся из root-level файла без диагностики.
- Параллельные series directories не сливаются молча.
- Том, глава, диапазон и Special разбираются согласно профилю.
- ComicInfo имеет правильный приоритет.
- Неизменённые архивы не открываются повторно.
- Читалка не держит все страницы в памяти.

---

## 26. Тестирование

### 26.1 Импорт

- реальные UTF-8 INPX;
- синтетические CP1251 и BOM;
- разные structure.info;
- отсутствующие поля;
- повреждённые строки;
- ZIP/7z mismatch;
- INSNO;
- packed EPUB;
- missing archives;
- crash на каждом этапе staging/publish.

### 26.2 Поиск

- русские/английские запросы;
- `ё/е`;
- короткие prefixes;
- mixed scripts;
- exact/prefix/fuzzy;
- ISBN;
- source/kind filters;
- deep SearchAfter;
- broad matches;
- concurrent import/search.

### 26.3 Комиксный parser

Независимо подготовленный corpus для:

- manga/comic/comic_vine;
- `v`, `vol`, `T`, `Том`;
- `c`, `ch`, `chapter`, `Глава`;
- `#`;
- дробных и диапазонных номеров;
- SP/Annual/TPB;
- Series + Volume;
- Series (Year);
- локализованных серий;
- конфликтов пути и метаданных.

### 26.4 Sync

- offline inserts/updates/removes;
- одинаковые timestamps;
- clock skew;
- одинаковые base versions;
- повторная доставка;
- logout/user isolation;
- reimport publication identity;
- переход назад по книге;
- tombstones.

### 26.5 Security

- traversal;
- symlinks;
- zip bombs;
- huge images;
- malformed EPUB/ComicInfo;
- XSS в EPUB;
- неавторизованные file/API/OPDS requests.

---

## 27. Backup и восстановление

Обязательно сохраняются:

- `users.sqlite`;
- `catalog.sqlite` либо гарантированно воспроизводимая идентичность всех публикаций;
- конфигурация источников;
- пользовательские настройки;
- ручные merge/override решения.

Можно не сохранять:

- Bleve indexes;
- covers/thumbnails;
- prepared book cache;
- временные staging generations.

Команды `backup` и `restore` используют согласованные SQLite snapshots. Произвольное копирование живых файлов без приложения не считается надёжным backup.

После восстановления Bleve перестраивается без изменения publication UUID.

---

## 28. Дедупликация

Консервативная и обратимая:

1. Exact content hash — сильный сигнал.
2. ISBN/GTIN и другие сильные идентификаторы.
3. Нормализованные title + contributors + series + language — только вероятное совпадение.
4. Ручное merge/unmerge.

Нельзя автоматически объединять всё с одинаковыми названием и автором.

В первой версии перекрёстное слияние источников ограничивается, чтобы сохранить независимость Bleve indexes. Сомнительные совпадения показываются отдельно.

---

## 29. Этапы реализации

### Этап 0 — технические прототипы

- A/B benchmark Bleve и FTS5 на реальном миллионе.
- Проверка памяти и размера индекса.
- Reader prototype foliate-js/PDF.js.
- OPFS downloads prototype на Android/Desktop.
- Проверка ZIP/7z/RAR dependencies и CGO_ENABLED=0.
- Образец реальной комиксной иерархии.

### Вертикальный срез 1 — книжный каталог и поиск

- новая catalog schema;
- источники и стабильные UUID;
- Flibusta, Traum, Own;
- независимые поколения;
- folder scanner;
- Bleve/FTS abstraction;
- поиск и source filters;
- скачивание из правильного архива;
- сохранение идентичности после reimport.

Это проверяет главное преимущество перед inpx-web.

### Вертикальный срез 2 — чтение и пользователи

- Angular catalog/publication UI;
- FB2/EPUB/PDF readers;
- единый ReaderLocator;
- пользователи и роли;
- online progress между клиентами;
- readers pool/writer SQLite.

### Вертикальный срез 3 — комиксы

- отдельный comics catalog;
- parser profiles;
- ComicInfo;
- diagnostics;
- CBZ;
- затем CBR/CB7;
- ComicReader и progress.

### Вертикальный срез 4 — offline и sync

- SignalDB collections;
- cursor-based server journal;
- OPFS DownloadManager;
- Android PWA;
- Desktop offline;
- delta sync;
- tombstones и конфликты.

### Этап 5 — расширение

- рекомендации;
- OPDS/KOSync;
- annotations;
- external metadata;
- conservative dedup;
- CBL/reading lists;
- конвертации и отправка книг.

---

## 30. Что сознательно не входит в первую версию

- Полный текстовый поиск по содержимому всех книг.
- Векторный/semantic search и FAISS.
- Полная локальная копия миллионного каталога на клиенте.
- Гарантированное хранение сотен гигабайт на Android.
- Автоматическое агрессивное объединение всех копий.
- Обязательные внешние AI/recommendation services.
- Микросервисная инфраструктура.
- Обязательные тяжёлые конвертеры в минимальном runtime.

Полнотекстовый поиск по содержимому книг при появлении становится отдельным opt-in индексом, поскольку его размер несопоставим с поиском по метаданным.

---

## 31. Открытые технические проверки

Перед окончательной фиксацией реализации нужно:

1. Сравнить Bleve и FTS5 на конкретном NAS.
2. Проверить foliate-js на реальных FB2/EPUB/CBZ.
3. Проверить OPFS quota/resume на целевых Android-браузерах.
4. Получить репрезентативный образец дерева комиксов пользователя.
5. Проверить внешние `covers/images/etc` Traum на нескольких книгах.
6. Выбрать RAR4/RAR5 decoder и подтвердить standalone builds.
7. Зафиксировать правила серверного конфликта для notes.
8. Определить лицензию нового проекта с учётом возможного заимствования кода.

---

## 32. Итоговый стек

- **Backend:** Go, модульный монолит.
- **System of record:** SQLite WAL, отдельные catalog/users DB.
- **Search:** Bleve primary candidate, SQLite FTS5 fallback/benchmark.
- **Web UI:** Angular + Signals.
- **Client local state:** SignalDB + IndexedDB.
- **Binary offline storage:** DownloadManager + OPFS.
- **Readers:** foliate-js/специализированные engines + PDF.js.
- **Sync:** SignalDB SyncManager + cursor-based REST API.
- **Realtime:** WebSocket/SSE как ускоритель.
- **Books:** INPX и folder sources.
- **Comics:** отдельные libraries, parser profiles и ComicInfo.
- **Distribution:** один standalone-бинарник или один Docker-контейнер.
- **Storage layout:** библиотека read-only, DB/indexes/cache на локальном SSD.

---

## 33. Использованные источники

- https://github.com/AceAsket/inpx-web
- https://github.com/Kareadita/Kavita
- https://github.com/vestigiumincaligne/polka
- https://github.com/blevesearch/bleve
- https://github.com/maxnowack/signaldb
- https://signaldb.js.org/sync/
- https://signaldb.js.org/data-persistence/
- https://signaldb.js.org/reference/indexeddb/
- https://signaldb.js.org/reference/opfs/
- https://signaldb.js.org/guides/angular/
- https://wiki.kavitareader.com/guides/scanner/#file-layout
- https://wiki.kavitareader.com/guides/scanner/manga/
- https://wiki.kavitareader.com/guides/scanner/comic/
- https://wiki.kavitareader.com/guides/scanner/comicvine/
- https://wiki.kavitareader.com/guides/metadata/comics/

---

## 34. Краткая формулировка архитектуры

> Go-монолит с SQLite и встраиваемым Bleve, Angular PWA с SignalDB и OPFS, независимые read-only источники с атомарными поколениями импорта, отдельные книжный и комиксный каталоги, стабильные UUID публикаций, cursor-based синхронизация и поставка одним бинарником или контейнером.
