# OPDS 1.2

Каталог OPDS 1.2 (Atom) в `internal/opds` + `internal/httpserver/opds*.go`. Доменная модель лент (`Feed`/`Entry`/`Link`) не привязана к XML, чтобы позже добавить рендерер OPDS 2.0.

## Маршруты

- `/opds` — корневая navigation-лента (ссылки на новинки, библиотеки, авторов, серии, жанры, `rel="search"`).
- `/opds/opensearch.xml` — OpenSearch description, шаблон `…/opds/search?q={searchTerms}`, тип `application/atom+xml;profile=opds-catalog;kind=acquisition`.
- `/opds/libraries`, `/opds/libraries/{uuid}` — библиотеки и acquisition-лента библиотеки.
- `/opds/new` — acquisition-лента недавно добавленных (сортировка `createdAt desc`).
- `/opds/titles` — acquisition-лента всех доступных книг по названию.
- Acquisition-ленты (`new`, `titles`, `libraries/{id}`, `authors/{id}`, `series/{key}`, `genres/{id}`, `search`) поддерживают фасеты `format=fb2|epub|txt|md` и `sort=new|title` через `rel="http://opds-spec.org/facet"` (`opds:facetGroup`, `opds:activeFacet`); выбранные значения сохраняются в `next`/`previous`/`first` и self-ссылках.
- В acquisition-лентах отдаются `opensearch:itemsPerPage` (всегда) и `opensearch:totalResults`, когда total дёшев — из результата Bleve (`PublicationPage.Total`, `json:"total,omitempty"`). SQLite keyset-ленты (`new`, `titles`, `libraries/{id}` без поисковых условий) total не отдают, чтобы не делать `COUNT(*)` по миллионному каталогу.
- `/opds/me` — персональная навигация (`reading`, `statuses/{want|reading|done}`, `shelves[/{id}]`, `smart-lists[/{id}]`); доступна в open mode синтетическому `uuid.Nil` и в закрытом режиме — владельцу Basic-пароля; все `/opds/me/*` всегда `Cache-Control: private, no-store`. «Читаю сейчас» добавляет процент прогресса в `<summary>`, умные списки вычисляются через `search.Service` с персональными фильтрами.
- `/opds/authors`, `/opds/authors/{contributorUuid}` — авторы и книги автора.
- `/opds/series`, `/opds/series/{base64url(sortName)}` — серии и книги серии (ключ URL-безопасный, т.к. имя может содержать `/`).
- `/opds/genres`, `/opds/genres/{genreId}` — жанры (названия из `genres.sqlite`, локализация ru/en) и книги жанра.
- Пагинация навигационных лент авторов/серий/жанров: feed-level `next`/`previous`/`first` есть всегда; псевдо-записи «Назад»/«Далее (стр. N)» добавляются только клиентам из UA-таблицы `opdsClientQuirks` в `internal/httpserver/opds.go` (сейчас `thorium` — его `r2-opds-js` не рисует `PageNavigation` для navigation-лент). FBReader и остальные клиенты псевдо-записей не получают, чтобы не раздувать историю переходов. Новый клиент добавляется записью в таблицу; так как тело зависит от `User-Agent`, он входит в `Vary`.
- `/opds/search` — поиск через Bleve (`search.Service`): базовый `q` (legacy-алиас `query`) плюс расширенные параметры `title`, `author`, `contributor`, `isbn`. Полевые условия (`PublicationQuery.SearchTitle`/`SearchAuthor`/`SearchContributor`) используют ту же токенизацию (AND, prefix последнего слова), но ограничены полями названия/имён участников; `isbn` идёт через точный нормализованный фильтр `ISBNs`. Все активные параметры сохраняются в self/`next`/`previous`/`first` и фасетных ссылках. В OpenSearch description шаблон включает `q={searchTerms}`, `title={atom:title}`, `author={atom:author}`, `contributor={atom:contributor}`, `isbn={isbn}` с объявленным `xmlns:atom`. Ограничение: схема индекса пока не различает роли автора и контрибьютора, поэтому `author` и `contributor` ищут по одним и тем же полям имён участников.
- `/opds/publications/{uuid}` — полная Atom-запись (`type=entry`), `/opds/publications/{uuid}/cover` — обложка. В записи отдаются стандартные `rel="http://opds-spec.org/image"`/`image/thumbnail` и дублирующие legacy-ссылки `rel="http://opds-spec.org/cover"`/`thumbnail` с `type="image/jpeg"`: только их разбирает CoolReader (`OPDSUtil.LinkInfo`), при этом фактический `Content-Type` ответа соответствует реальному содержимому обложки (jpeg/png).
- Ссылки на доступные файлы (оригинал и сконвертированный FB2) используют `rel="http://opds-spec.org/acquisition/open-access"`.
- `rel="collection"` на записях намеренно не отдаётся: Thorium через `r2-opds-js` (`convertOpds1ToOpds2`) переносит записи с этой связью из плоского `publications` в `groups`, из-за чего пропадает его `PageNavigation` (first/previous/next/last) на лентах книг. Специального OPDS-заголовка идентификации клиента нет; различать по HTTP `User-Agent` хрупко и ломает кэширование, поэтому группировку оставляем для OPDS 2.0.
- `/opds/files/{fileUuid}/{filename}` — скачивание оригинала; `?convert=fb2` для TXT/MD отдаёт сконвертированный FB2. FB2 в OPDS-ссылках и в ответе помечается MIME `application/fb2+zip` (не `application/fb2+xml`): именно этот тип понимают CoolReader (`DocumentFormat.FB2`), KOReader и большинство OPDS-клиентов; с `application/fb2+xml` CoolReader не считает ссылку книгой и показывает запись как вложенную навигацию. Байты при этом обычный FB2 XML, не ZIP — CoolReader определяет расширение по MIME и сохраняет `.fb2`.

Все acquisition-ленты отдают только публикации с доступным файлом активного поколения (`p.available_format != ''` — материализованная колонка, не `EXISTS` по `media_files`). Пагинация — `page`/`pageSize` (по умолчанию 50, максимум 100), ссылки `next`/`previous`/`first`; для фасетов — `ListAuthorFacets`/`ListSeriesFacets`/`ListGenreFacets` в `internal/catalog/sqlite/opds_facets.go` (limit+1 для `hasMore`). GET-маршруты Go `ServeMux` обслуживают и HEAD; тело у HEAD не пишется.

**Как в каталоге:** acquisition-ленты и поиск идут через `search.Service.Search`, а не напрямую в SQLite. Для «Новинок» и ленты библиотеки (`availability=available`, без прочих фильтров) search.Service сам выбирает SQLite keyset-путь по `available_format`; ленты автора/серии/жанра и полнотекстовый поиск идут через Bleve. SQLite напрямую используется только для фасетов навигации (точные счётчики доступных файлов и стабильные UUID авторов), обложек/файлов и гидрирования карточек (внутри search.Service).

**Производительность на миллионных каталогах:** фасеты не должны делать коррелированный `EXISTS`/подсчёт по `media_files` на каждую публикацию и не должны группировать весь каталог до `LIMIT`. Индексы миграции `00013_opds_facets.sql` (`contributors_sort_name_idx`, `publication_contributors_author_idx`, `publications_available_series_idx`) дают потоковый `GROUP BY` в порядке индекса. В `ListAuthorFacets` намеренно стоят `INDEXED BY contributors_sort_name_idx` и `CROSS JOIN`: без `INDEXED BY` статистика SQLite на реальной базе выбирает скан PK `contributors` с TEMP B-TREE для `ORDER BY` (30+ секунд на 230k авторов), без `CROSS JOIN` — скан всех `publication_contributors`. `ListGenreFacets` не считает COUNT по 3.6M связей (это ~1.4 с): `SELECT DISTINCT genre_id` по индексу с `EXISTS` по PK публикации отдаёт страницу за ~60 мс, `Count` остаётся 0 и в summary не выводится. `COUNT(*)` в авторах/сериях корректен благодаря PK `publication_contributors`.

## Локализация

- Все языковые операции — в `internal/i18n`: нормализация/выбор языка, разбор `Accept-Language` с q-весами, каталог сообщений и фолбэк названий жанров. В `opds` и `httpserver` нет собственных `tr(...)`/`opdsLanguage` и языковых ветвлений.
- `Accept-Language` разбирается один раз в `parseOPDSRequest`; если подходящего языка нет, `opds.Service` использует `BOOKCATALOG_DEFAULT_LANGUAGE` (валидируется в `config` как `ru`/`en`). OpenSearch-описание локализует `opds.Service.OpenSearch`, поэтому оно тоже уважает язык по умолчанию.
- Названия жанров выбираются по цепочке: запрошенный язык → язык по умолчанию → `ru` → `en` → языки из `genres.Dictionary` → первый непустой перевод. Произвольные языки в `genre_names` не переписываются.

## Доступ

- Включение: env `BOOKCATALOG_OPDS_ENABLED` (по умолчанию `true`); `false` регистрирует заглушку 404 на `/opds` и `/opds/`. Админского переключателя нет намеренно.
- Авторизация подчиняется общей модели: `authOpen()` (open mode без пользователей) — синтетический пользователь `uuid.Nil`; закрытый режим — HTTP Basic на всём `/opds*` (ленты, обложки, файлы). Cookie/Bearer-сессия OPDS не открывают.
- Basic проверяет **именованные OPDS-пароли** (`opds_credentials`, миграция users `00009_opds_credentials.sql`): логин — обычный логин пользователя, пароль — один из отзываемых паролей, которые пользователь сам создаёт в профиле (`/api/v1/profile/opds-credentials`). Основной пароль аккаунта не принимается. В базе только Argon2id-хэш; список отдаёт метаданные (`id/name/createdAt/lastUsedAt`), `last_used_at` обновляется при успешной проверке.
- Политика паролей: `BOOKCATALOG_OPDS_PASSWORD_POLICY` = `standard` (по умолчанию: 8–128 символов, не равен логину) / `strict` (≥12 и ≥3 класса символов) / `off` (любой непустой ≤128).
- Rate limit неудачных Basic-попыток — общий `loginRate` по ключу IP+логин: успешные запросы счётчик не увеличивают, после 5 неудач 429 с `Retry-After`. Ошибка не раскрывает существование пользователя (для отсутствующего логина выполняется фиктивный Argon2id).
- Кэш: при обязательной авторизации и для персональных ответов — `Cache-Control: private, no-store`, без валидаторов; в открытом режиме публичные ответы — `public, max-age=60`, всегда `Vary: Authorization, Accept-Language, User-Agent`. Для публичных XML-ответов (ленты, полная запись, OpenSearch) отдаются `ETag` (SHA-256 представления) и `Last-Modified` по стабильному `updated` ленты/записи; `If-None-Match` (включая слабое сравнение и `*`) и `If-Modified-Since` дают `304 Not Modified` с сохранением `Vary`, `Cache-Control` и `ETag`. Чтобы ETag был осмысленным, `Feed.Updated` и `updated` навигационных записей строятся из данных, а статические ленты используют фиксированную эпоху вместо `now()`.
- Абсолютные ссылки в лентах строятся из `BOOKCATALOG_PUBLIC_URL` (опционально), иначе из запроса (учитывается `X-Forwarded-Proto`). Вне localhost Basic требует HTTPS на reverse proxy.
- **Thorium Reader и `localhost`:** Thorium проверяет URL через `validator.isURL` с `require_tld` (в официальных сборках `THORIUM_ISURL_REQUIRE_TLD_FALSE` не включён) и отклоняет `http://localhost:8080/opds` ещё до запроса — UI показывает «Невозможно получить доступ к каталогу opds». Для локального сервера использовать `http://127.0.0.1:8080/opds`; профиль UI подставляет `127.0.0.1` вместо `localhost` в адресе подключения.

## Расширение

- `opds.Authenticator` пока не выделен отдельным интерфейсом: middleware в `internal/httpserver/opds.go` — единственная точка проверки, новые схемы (Bearer с отдельными токенами, доверенная proxy-аутентификация) добавляются там. Стандарт OPDS 1.2 §7.2.1 требует от клиента и сервера поддержки HTTP Basic поверх TLS; OPDS 2.0 своей схемы не вводит, опирается на HTTP.
- OPDS 2.0 (`/opds/v2`) и OPDS Progression — следующие срезы M4 на той же доменной модели.

### Отложенные улучшения OPDS 1.2

- Настоящие миниатюры обложек (ресайз + кэш) для `image/thumbnail`/`thumbnail` вместо полноразмерной картинки; затрагивает и обложки обычных API.
- Публикация пользовательских списков (публичные ленты) — после появления доменной модели публичных списков.
- Разделение ролей автора и контрибьютора в поисковом индексе (сейчас `author`/`contributor` в расширенном поиске идут по общим полям имён и требуют переиндексации при изменении схемы).
- Группировка `rel="collection"` для OPDS 1.2 — после совместимого способа, не переводящего Thorium в ветку `groups` (либо в OPDS 2.0 через `groups`).
