# HTTP API, запросы и выдача каталога

Общие контракты backend HTTP: пагинация, дедлайны, лимитеры, WAL/readiness, REST-конвенции, фильтры и конвертация форматов.

- API-модели с пагинацией отдают `items/page/pageSize/hasMore/total`; `total` — COUNT-запрос, для дорогих случаев (Bleve-поиск) только `hasMore`.

- **Дедлайны запросов**: JSON API ограничен `BOOKCATALOG_API_TIMEOUT` (30 с, middleware `apiTimeout` в httpserver) — истёкший дедлайн мапится `writeCatalogError` в 503 + `Retry-After`, а не в вечный спиннер. Исключения (`timeoutExemptPaths`): потоковые `/publications/file|cover|resource` и тяжёлые аналитические `/libraries/stats`, `/libraries/publications`; те же исключения у клиентского таймаута в UI (`TIMEOUT_EXEMPT_URLS` в timeout.interceptor.ts) — держать синхронно. Запросы дольше `BOOKCATALOG_SLOW_REQUEST_THRESHOLD` (5 с) логируются Warn'ом `slow HTTP request` в `logRequests` (стриминг исключён) — по журналу видно, что именно тормозит. Извлечение обложек/ресурсов ограничено общим лимитером `internal/iolimit` (`BOOKCATALOG_EXTRACT_MAX_PARALLEL`, 2) и `BOOKCATALOG_EXTRACT_TIMEOUT` (60 с); воркер singleflight оторван от контекста запроса (`context.WithoutCancel`) — ушедший клиент не прерывает прогрев кэша. `/readyz` пингует только reader-пулы (2 с): writer, занятый импортом, readiness не роняет. WAL-чекпоинт maintenance идёт через reader-пул в режиме `PASSIVE` (writer не простаивает под копией большого WAL, а новые SQLite-записи не блокируются); блокирующий `TRUNCATE` разрешён только синхронно на старте до запуска воркеров, optimize — через writer.

- **В REST API нет path-параметров с идентификаторами** (`/users/{id}` — нельзя): чтение — GET с query (`?fileId=`), мутации — POST/PATCH с идентификатором в теле (`POST /api/v1/users/delete` с `{"userId": ...}`, как `POST /api/v1/libraries/delete`).

- Фильтры выдачи публикаций (`/api/v1/search/publications`, `/api/v1/libraries/publications`) — списки: параметр повторяется (`format=fb2&format=epub`), значения группы объединяются OR по умолчанию; для author/series/genre/keyword есть `<name>Operation=and|or`. Годы: точный `year` несовместим с диапазоном `yearMin`/`yearMax` (400). Лимит — 20 значений на фильтр (`MaxPublicationFilterValues`).

- **TXT и Markdown — книжные форматы с серверной конвертацией в FB2**: индексируются folder-сканером (без парсера, заголовок из имени файла) и INPX (EXT=txt/md); в браузере читаются через `GET /api/v1/publications/file?fileId=…&format=txt|md&convert=fb2`
