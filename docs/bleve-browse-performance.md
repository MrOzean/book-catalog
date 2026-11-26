# Производительность фильтрованного browse в Bleve

Статус: решено (2026-11-25): дефолтный browse — чистый `availability=available`
и комбинация `availability=available&format=...` — обслуживается SQLite по
материализованной колонке формата доступного файла и частичным индексам;
Bleve остаётся для текста, остальных комбинированных фильтров и дедупликации.
Дата замеров: 2026-11-24/25, библиотека ~900 тыс. публикаций с доступными
файлами (Flibusta t+f), SQLite 3.4 ГБ.

## Проблема (исходная)

Режим «каталог с фильтром `availability=available`» — фактически **режим по
умолчанию**: пользователь хочет читать и не хочет видеть книги без файлов.
Каждая страница этого режима стоила **~0.9 с** независимо от номера страницы.

Замеры до исправления (GET `/api/v1/search/publications?pageSize=24&sort=title&order=asc`):

| Запрос | Время | Путь |
|---|---|---|
| чистый browse (без фильтров) | 3–13 мс | SQLite, индекс сортировки |
| `availability=available` (≈99% документов) | ~0.9 с | Bleve |
| `fb2&availability=missing` (~1.5 млн файлов) | ~1.5–2 с | Bleve |
| `epub&availability=missing` (0 совпадений) | 12 мс | Bleve |

## Почему так

1. Фильтрованный browse шёл в Bleve: `match_all + term-фильтр + сортировка по
   docvalues-полю`. Bleve обязан **посетить каждый совпавший документ**, чтобы
   упорядочить выдачу: чтение sort-ключа из docvalues на каждый из ~900 тыс.
   документов. Постинги term-фильтра быстрые, но они ускоряют только
   сопоставление, не обход. Раскладка стоимости (probe на реальном индексе,
   `availability=available` + sortTitle):
   - ~0.2 с — сам обход совпадений (пересечение постингов с match_all);
   - ~0.4 с — чтение sort-ключей docvalues и сравнения в top-N коллекторе;
   - ~0.25 с — доп. стоимость строкового ключа sortTitle (длинные строки).
2. OFFSET-пагинация добавляла линейную деградацию — **исправлено** курсорной
   пагинацией (`nextCursor`/`SearchAfter`) ранее; базовые ~0.9 с оставались.

## Проверенные и отклонённые гипотезы

### Скоринг и filter context Bleve (замерено, не решает)

Гипотеза «на каждый документ читаются norms ради скоринга term-фильтров»
проверена probe-замером (`cmd/probe-browse`, реальный индекс):

| Запрос | score on | score none | filter ctx |
|---|---|---|---|
| `available` + sortTitle | 904 мс | 868 мс (−4%) | 1103 мс (**хуже**) |
| `fb2+missing` + sortTitle | 1649 мс | 1554 мс | — |
| `epub+missing` (0 совпадений) | 2.7 мс | **0.3 мс** | — |

Выводы:
- Скоринг — не главная статья расходов: доминирует обход совпадений и чтение
  docvalues сортировки. `request.Score = bleve.ScoreNone` всё же оставлен в
  `Engine.Search` и `SearchDeduplicated`: скор нигде не используется
  (сортировка всегда по полю), на пустых выдачах ускорение ~9×, на плотных
  ~4%. Если появится сортировка по релевантности — для неё скоринг вернуть.
- Не-скорящий filter context BooleanQuery (`Filter` вместо `Must`) **хуже**:
  Bleve реализует его как FilterFunc поверх match_all — полный обход всех
  документов индекса независимо от селективности фильтра. Не применять.

### Фильтры в SQLite-листинге напрямую (не повторять)

План «скан publications по индексу сортировки + lookup файла» (CROSS JOIN)
мгновенен при плотных совпадениях фильтра по файлу, но при редких вырождается
в полный обход таблицы:

| Запрос | CROSS JOIN | Планировщик (LEFT) |
|---|---|---|
| `fb2+available` (плотно) | 4 мс | 6.5 с |
| `epub+missing` (0 строк) | **2 м 11 с** | 4.4 с |

Плюс семантические расхождения колонок SQLite с индексом (сырой ISBN с
дефисами vs нормализованный запрос, сырой язык, sort_name авторов). Поэтому
произвольные фильтры остаются за Bleve, а дефолтный режим получил
материализованный флаг (ниже).

### In-memory снимок дефолтного browse (реализовывался, заменён)

Промежуточное решение: отсортированные массивы `(sortTitle, id)` /
`(createdAt, id)` / `(id)` в памяти (~50–60 МБ на 900 тыс. записей), страница =
бинарный поиск + срез. Давало те же 5–16 мс, но: память растёт линейно с
библиотекой, после рестарта/синхронизации нужен фоновый прогрев (~39 с
холодного чтения SQLite). Заменено SQL-материализацией — тем же эффектом без
памяти и прогрева. Код удалён; курсоры нового пути сохранили формат Bleve
(prefix-coded createdAt), поэтому старые курсоры продолжили работать.

## Решение: материализованный формат доступного файла + частичные индексы (SQL-аналог materialized view)

SQLite не имеет `CREATE MATERIALIZED VIEW`, поэтому материализация сделана
классически: денормализованная колонка + частичные индексы (миграции 00005 →
00006; 00006 заменила булев флаг `has_available_file` на колонку формата,
добавив поддержку `available+format`):

```sql
-- '' — доступного файла нет; иначе — формат доступного файла активного
-- поколения. Покрывает и чистый available (!= ''), и available+format (= ?).
ALTER TABLE publications ADD COLUMN available_format TEXT NOT NULL DEFAULT '';

-- Чистый дефолтный режим:
CREATE INDEX publications_available_title_idx
    ON publications (sort_title, id) WHERE deleted = 0 AND available_format != '';
CREATE INDEX publications_available_created_idx
    ON publications (created_at, id) WHERE deleted = 0 AND available_format != '';
CREATE INDEX publications_available_id_idx
    ON publications (id) WHERE deleted = 0 AND available_format != '';
-- Режим available+format (ведущая колонка сужает скан до формата):
CREATE INDEX publications_available_format_title_idx
    ON publications (available_format, sort_title, id) WHERE deleted = 0 AND available_format != '';
CREATE INDEX publications_available_format_created_idx
    ON publications (available_format, created_at, id) WHERE deleted = 0 AND available_format != '';
CREATE INDEX publications_available_format_id_idx
    ON publications (available_format, id) WHERE deleted = 0 AND available_format != '';
```

Колонка означает «формат доступного файла активного поколения» — ровно условие
join файла в `ListPublications`, поэтому множество записей совпадает с выдачей
Bleve по `availability=available[&format=...]`. Формат хранится в SQLite и
индексируется в Bleve одной строкой без нормализации (в отличие от
ISBN/языка/авторов), поэтому семантика фильтра на обоих путях идентична.

Поддержка колонки на write-путях:
- импорт (`publicationImportSession.AddPublication`): upsert публикации
  сбрасывает колонку в `''`, upsert файла выставляет
  `MAX(available_format, формат доступного файла)` — тот же агрегат, что в
  бэкфилле и пересчёте, пустая строка недоступного файла ничего не затирает;
- `UpdateAvailabilityByArchives` (refresh availability): после изменения
  файлов пересчитывает колонку библиотеки одним UPDATE со скалярным
  подзапросом MAX по активному поколению (только когда что-то изменилось);
- очистка поколений и удаление публикаций колонку не трогают: она про
  активное поколение, а выборка и так фильтрует `deleted = 0`.

Маршрутизация в `Service.Search`: `isDefaultBrowseQuery`
(`availability=available`, опционально `format` и скоуп одной библиотеки
(`libraryId`; миграция 00007 добавила частичные индексы с ведущей колонкой
`library_id` — сначала `(library_id, сортировка, id)`, для комбинации
с форматом `(library_id, available_format, сортировка, id)`; несколько
библиотек не поддерживаются — IN-список ломает порядок keyset-скана),
без других фильтров, любая сортировка и направление, без hideDuplicates) →
`searchAvailableBrowse` → `ListAvailableBrowseIDs`: keyset-скан частичного
индекса (курсор — сравнение `(колонка, id)` с позицией, номерной режим —
OFFSET по индексу) + гидратация карточек через `ListPublicationsByIDs`.
Курсоры побайтово совместимы с Bleve-путём: наружу createdAt кодируется
prefix-coded наносекундами, внутрь — конвертируется в RFC3339Nano колонки.

Для единого порядка всех путей тай-брейк `id` в Bleve `sortOrder` приведён к
направлению основной сортировки (как `ORDER BY ..., id DESC` в SQLite) —
раньше при desc Bleve сортировал записи с равными ключами по id asc и
расходился с SQLite-листингом.

Замеры на живом сервере (~900 тыс. доступных записей; миграции с бэкфиллом и
построением индексов — разово ~1.5 мин при старте):

| Запрос | Было (Bleve) | Стало (частичный индекс) |
|---|---|---|
| `available`, title asc, стр. 1 | ~0.9 с | **5–7 мс** (первый холодный ~130 мс) |
| `available`, листание по курсору | ~0.9 с/стр. | **7–11 мс/стр.** |
| `available`, title desc / createdAt asc/desc | ~0.9 с | **5–7 мс** |
| `available`, page=500/1000 | ~0.9 с | **9–12 мс** |
| `available+format=fb2/epub`, любая страница | ~0.9 с | **5–10 мс** |
| `available+format=pdf` (0 совпадений) | ~12 мс | **<1 мс** |
| `fb2+missing`, `epub+missing`, текст | без изменений (Bleve) | — |

Память: 0 сверх обычного кэша SQLite; на диске — 6 частичных индексов по
доступным записям. Прогрев после рестарта/синхронизации не нужен.

### Что осталось на Bleve

Текстовый поиск, фильтры `availability=missing` и комбинации с
language/author/series/genre/keyword/isbn/year/rating, дедупликация. Это
редкие режимы; их стоимость — тот же полный обход совпадений.

## Дальнейшие варианты (не реализованы)

### A. Материализация availability=missing

`available_format = ''` уже идентифицирует missing-записи: частичные индексы
с условием `available_format = ''` (или обычные составные) закрыли бы и
`missing`-режим (~1.4–1.7 с сейчас). Не сделано: режим редкий, а индексы по
missing-записям — дополнительная дисковая нагрузка при импорте INPX, где
missing-записей много.

### B. Серверный кэш страниц поверх Bleve

Кэш `PublicationPage` по ключу запроса для горячих не-дефолтных комбинаций.
Выигрыш невелик: кэшируемое множество мало, инвалидация по ревизии уже есть у
`filterCache`. Запасная идея.

### C. Плотностная маршрутизация Bleve ↔ SQLite

Дешёвый `count` в Bleve (size=0, ~200 мс на 900 тыс.) перед выполнением:
плотные фильтры → SQLite-скан, редкие → Bleve. Не рекомендуется: плотность по
фильтру не гарантирует равномерность по порядку сортировки (кластеризация
совпадений в конце алфавита снова даёт полный обход), плюс двойная семантика
фильтров, плюс сам count недешёв.

## Связанные места в коде

- `internal/storage/migrations/catalog/00005_has_available_file.sql`,
  `00006_available_format.sql`: материализованная колонка и частичные
  индексы, бэкфилл.
- `internal/catalog/search/available_browse.go`: маршрутизация
  (`isDefaultBrowseQuery`), листинг (`searchAvailableBrowse`), конвертация
  курсоров (prefix-coded ↔ RFC3339Nano).
- `internal/catalog/search/service.go`: `isBrowseQuery` (граница SQLite/Bleve),
  `filterCache`/`warmFilterCache` (кэш значений фильтров и прогрев).
- `internal/catalog/search/engine.go`: `buildSearchQuery` (must-фильтры),
  `Search` (OFFSET/SearchAfter, `ScoreNone`), `sortOrder` (тай-брейк id в
  направлении сортировки), `dictSnapshots` (снимки словарей термов).
- `internal/catalog/sqlite/publication_store.go`: `ListAvailableBrowseIDs`
  (keyset-листинг по частичным индексам, фильтр формата), `AddPublication`
  (сброс/установка available_format при импорте),
  `UpdateAvailabilityByArchives` (пересчёт колонки), `ListPublications`
  (join с media_files по активному поколению, комментарий о неустойчивости
  CROSS JOIN).
- `cmd/probe-browse`: probe для замеров конфигураций Bleve-запроса на реальном
  индексе (read-only).
- UI: `web/src/app/modules/catalog/pages/catalog/catalog.ts` (цепочка
  курсоров).
