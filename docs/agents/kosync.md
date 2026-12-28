# KOSync v1 (KOReader) и мост прогресса с вебом

Встроенный сервер протокола **KOSync v1** (протокол плагина `kosync` в KOReader и эталонного `koreader-sync-server`): синхронизация позиции чтения между KOReader-устройствами и мост с общим прогрессом чтения Book Catalog — **без внешнего KOSync-сервера и Redis** (закрывает критерий приёмки M3 и этап M5 KOReader).

Каталог, поиск и скачивание книг в KOReader работают отдельно — через существующий OPDS 1.2 (`/opds`, см. [opds.md](opds.md)). KOSync отвечает только за синхронизацию позиций.

Проверено независимым verifier'ом [kosync-conformance](https://github.com/pid1/kosync-conformance) (`node verify.mjs --base-url http://127.0.0.1:<port>/kosync --user ... --password ... --second-user ... --second-password ... --registration-off` против собранного бинарника): **47 passed, 0 failed (0 MUST, 0 SHOULD), conformant**. Дайджест `partialMD5` дополнительно сверен с golden-векторами `vectors/vectors.json` (LuaJIT) в unit-тестах.

## Карта кода

| Слой | Где живёт |
|---|---|
| Дайджесты partialMD5 / MD5 имени (`PartialMD5Sampler`, `PartialMD5`, `FilenameMD5`, `MD5Hex`) | `internal/kosync/digest.go` |
| Мост KOSync ↔ общий прогресс (`Bridge`) | `internal/kosync/bridge.go` |
| HTTP-протокол `/kosync*` (без Swagger-аннотаций — свой vendor-протокол с кодами 402/200x) | `internal/httpserver/kosync.go` |
| CRUD паролей устройств в профиле (`/api/v1/profile/kosync-credentials*`, Swagger есть) | `internal/httpserver/kosync_credentials.go` |
| Домен паролей устройств (`users.KOSyncCredential`, `AuthenticateKOSync`) | `internal/users/kosync.go` (+ `SetKOSyncPasswordPolicy` в `service.go`) |
| SQL паролей устройств | `internal/users/sqlite/kosync_store.go`, таблица `kosync_credentials` (`users/00010_kosync.sql`) |
| Домен нативных позиций KOSync (`reading.KOSyncProgress`, `SaveKOSyncProgress`, `GetKOSyncProgress`) и `SetProgressListener` | `internal/reading/kosync.go` (+ поля `Service` и вызов listener в `reading.go`) |
| SQL нативных позиций (`UpsertKOSyncProgress`, `GetKOSyncProgress` на `readingsqlite.Store`) | `internal/reading/sqlite/kosync.go`, таблица `kosync_progress` (`users/00010_kosync.sql`) |
| Таблица дайджестов отдаваемых вариантов `media_file_digests` и запросы резолва | миграция `catalog/00018_media_file_digests.sql` (заменяет промежуточные колонки 00017), `internal/catalog/sqlite/digest_store.go` |
| Горячий перехват дайджеста с потока отдачи файла | `internal/httpserver/file_digest_capture.go` (+ вызовы в `handleDownloadPublicationFile` и `handleOPDSFile`) и `Bridge.RecordServedFileAsync` в `internal/kosync/bridge.go` |
| Расчёт дайджестов в потоке `library.enrich` | `internal/enrich/service.go` (`enrichOne`, `digestUpdates`, `Result.Digested`), выборки в `enrich_store.go` |
| UI-профиль: карточка «KOSync (KOReader)» | `web/src/app/modules/profile/pages/profile/` |
| UI-читалка: восстановление локатора `type: "fraction"` | `reader-locator.ts`, `foliate-viewer.ts`, `comic-viewer.ts` |

## Базовый URL и маршруты

Клиент в KOReader вводит **адрес сервера с префиксом, без слэша на конце**: `https://<host>/kosync` (например, `http://192.168.1.10:8080/kosync`). Протокол KOSync дописывает пути к base URL напрямую, без версионного сегмента в пути.

- Маршруты монтируются на основном `s.mux` с **явными методами** (`GET`, `POST`, `PUT`, `DELETE` на `/kosync` и `/kosync/{rest...}`): бесметодный паттерн поддерева конфликтует с SPA fallback `GET /` по правилам специфичности `http.ServeMux`.
- Внутри свой `ServeMux` с ручным срезанием префикса `/kosync`.
- `normalizeKOSyncPath` в `Server.Handler()` схлопывает `//` под `/kosync` **до** внешнего `ServeMux` (иначе внешний mux сам вернёт `307 Temporary Redirect` на `/kosync//syncs/progress`, и PUT с телом уйдёт на редирект, если пользователь ввёл base URL со слэшем на конце).
- На чужие методы известных путей внутренний `ServeMux` отдаёт **404**, а не автоматическую 405 (через бесметодные fallback-паттерны — `K-URL-3`: не маршрутизировать пути/методы вне таблицы).
- Все ответы — JSON (`Content-Type: application/json; charset=utf-8`), все ответы `/kosync*` — `Cache-Control: no-store`.

| Метод и путь (относительно `/kosync`) | Auth | Ответ / ошибки |
|---|---|---|
| `GET /healthcheck` (HEAD тоже) | нет | `200 {"state":"OK"}` |
| `POST /users/create` | нет | **саморегистрация выключена**: `402 {"code":2005,"message":"User registration is disabled."}` (402 — намеренно, клиент объявляет `expected_status: [201, 402]`). Создавать пароли можно только в профиле веб-интерфейса. |
| `GET /users/auth` | да | `200 {"authorized":"OK"}`, неверный ключ — `401 code 2001` |
| `PUT /syncs/progress` | да | `200 {"document":"...","timestamp":<unix seconds>}` — ровно 2 поля, серверное время в **секундах** |
| `GET /syncs/progress/{document}` | да | найдено → `200` с `document`, `percentage`, `progress` (строкой), `device`, `timestamp` и `device_id` (только если при PUT передавали); **не найдено → `200 {}`** (не 404 и без ключа `percentage`) |

Опциональные server-only методы `DELETE /users/me` и `PUT /users/password` клиент KOReader никогда не вызывает; они не реализованы → `404` (verifier их допускает как неподдерживаемые optional features).

### Отклонения от эталонного OpenResty-сервера, разрешённые спекой

- `Accept` не валидируется строго (`K-ACC-3` прямо разрешает обслуживать без строгого `Accept`): KOReader всегда шлёт `application/vnd.koreader.v1+json`, а curl/пробы могут слать `*/*` — мы отвечаем и на них.
- `Content-Type` запроса не проверяется (`K-CT-2`) — лишь бы тело было валидным JSON-объектом.
- `progress` на PUT принимается строкой (или числом → приводится к строке), но **на хранение и GET отдаётся всегда строкой** (`K-FLD-3`): `progress: "56"` остаётся JSON-строкой `"56"`, xpointer round-trip'ится побайтово.
- `document` принимается только по `^[A-Za-z0-9_]+$` и длине ≤ 128 **одинаково на PUT и GET** (`K-DOC-ID-1`):
  - отсутствует / не строка / пустой / содержит `:` → `403` `code 2004` (`Field 'document' not provided.`);
  - содержит другие символы (дефис, точка и т.п.) или длиннее 128 → `403` `code 2007`.
  - На GET невалидный сегмент → `403` `code 2004`.
- Прочие поля `PUT`:
  - `percentage` обязателен и должен быть числом (или числовой строкой, как `tonumber` в Lua), `percentage: 0` легален (`K-PUT-2`); клампится в `[0, 1]`; отсутствие/невалидность → `403 code 2003`;
  - `progress` ключ обязан присутствовать (строка или число), иначе `403 code 2003`;
  - `device` — непустая строка (пустая → `403 code 2003`);
  - `device_id` необязателен (если передан `null` — считается непереданным; не-строка → `403 code 2003`);
  - `metadata` принимается и **полностью игнорируется** (не хранится и не отдаётся, `K-FLD-10` — но имя файла из `metadata` сервер тоже не использует для привязки);
  - клиентский `timestamp` в теле игнорируется (`K-PUT-4`).
  - JSON-мусор/пустое тело/несколько документов → `400 code 103`; JSON-массив или скаляр → `400 code 104`.
- Запись в `kosync_progress` — **безусловный LWW-upsert** (`K-PUT-5`): поздний PUT перезаписывает позицию, даже если `percentage` стал меньше. На сервере всегда стоит серверный `timestamp` в unix-секундах (клиент сравнивает его со своим `os.time()`, поэтому секунды, а не миллисекунды — критично для дефолтной стратегии `sync_forward`).

## Аутентификация и хранение паролей

Клиент KOReader отправляет заголовки:
- `x-auth-user`: логин пользователя Book Catalog;
- `x-auth-key`: lowercase hex MD5 от **пароля устройства KOSync** (`md5(password)` считается на клиенте — открытый пароль по сети не передаётся).

Из-за того, что клиент присылает уже готовый MD5-ключ, а не открытый пароль:
- В `kosync_credentials.password_hash` хранится **Argon2id-хэш от строки MD5-ключа** (`hashPassword(md5Hex(password))` из `internal/users/password.go`), а не Argon2id от открытого пароля и не сырой MD5. При проверке `verifyPassword(xAuthKey, hash)` сравнивается ключ. Сравнение по сути побайтовое: UPPERCASE hex ключ не подходит (соответствует `K-AUTH-3`).
- Основной пароль аккаунта, веб-сессия и OPDS-пароли для KOSync **не принимаются**.
- Дополнительно принимается **HTTP Basic Auth** (`логин` + открытый пароль устройства — сервер сам считает `md5Hex(пароля)` и проверяет тем же путём): удобно для проверки `curl` и сторонних скриптов. Заголовки `x-auth-*` приоритетнее, если передан хотя бы один из них.
- `user_id` паролей — FK на `users(id) ON DELETE CASCADE` (при удалении пользователя его пароли исчезают). А вот `kosync_progress.user_id` — **без FK на `users`** (как `reading_progress`): в open mode синхронизация пишется под синтетическим `uuid.Nil`.
- Политика паролей — та же функция `validateClientPassword`, что и для OPDS, но с префиксом `KOSync password…` в тексте ошибок и своей настройкой `BOOKCATALOG_KOSYNC_PASSWORD_POLICY` (`standard` по умолчанию: 8–128, не равен логину; `strict`: ≥12 и ≥3 класса; `off`: любой непустой ≤128). Лимит — `MaxKOSyncCredentials = 100` на пользователя, имя уникально без учёта регистра (`COLLATE NOCASE`), длина имени ≤ 64 рун.
- Rate limit перебора — общий `loginLimiter` (ключ `IP|login` в нижнем регистре, 5 неудач в минуту → `429` с `Retry-After: 60`; успешные запросы счётчик не трогают). `429` выбран сознательно: KOReader ставит в очередь на retry всё, кроме `401`, а временный лимит как раз стоит повторить позже. При неверных/отсутствующих учётных данных отдаётся `401 {"code":2001,"message":"Unauthorized"}` (не 404 — иначе клиент будет ретраить вечно; для несуществующего логина выполняется фиктивный Argon2id через `equalizeMissingLoginTime`).
- В open mode (`s.authOpen()` или `s.deps.Users == nil`) авторизация пропускается, `userID = uuid.Nil` (как `opdsAuth`). **Нюанс клиента KOReader:** форма входа самого плагина KOReader (`validate()` в `plugins/kosync.koplugin/main.lua`) отклоняет пустые/пробельные логин или пароль локально с текстом `invalid username and password` — запрос на сервер даже не уходит. Поэтому в open mode в KOReader нужно ввести любые **непустые** логин и пароль (например `open`/`open`) — сервер их проигнорирует и сделает `authorize` под `uuid.Nil`. Если пользователь не логинится вообще, KOReader отказывается синхронизировать (`promptLogin()`).

## Дайджест документа: partialMD5 и filename

Для KOReader `document` — opaque строка. По умолчанию (`checksum_method = BINARY`, 0) это **partialMD5** файла на диске устройства:

- 12 окон по **1024 байта** со смещениями:

  `0, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864, 268435456, 1073741824` (1 GiB).

- Первое смещение — **именно 0, а не 256**: в KOReader цикл `for i = -1, 10` берёт `bit.lshift(1024, 2*i)` в LuaJIT. Для `i = -1` счётчик сдвига `-2` маскируется 5 битами в `30`, и `(1024 << 30)` по модулю `2^32` переполняется в **0** (проверено golden-векторами `leaves.epub`/`tall.pdf` из тестов самого KOReader).
- Эталонный цикл делает `seek(offset)` и `read(1024)` и обрывается при `nil` (EOF). Окна не пересекаются (`[0,1024)` и `[1024,2048)` соседние, дальше с разрывами), поэтому эквивалентная формулировка для потока: **в MD5 идут все байты `[off, min(off+1024, size))` для каждого окна с `off < size`; последнее частичное окно обрезается, не дополняется нулями**. Пропуск окон за EOF эквивалентен записи `""` в MD5 (состояние хэша не меняет).
- Для `checksum_method = FILENAME` (1) `document` — обычный MD5 базового имени файла без каталога (`FilenameMD5`).

Расчёт в библиотеке:
**Важно: KOReader считает partialMD5 от того файла, который реально скачал на устройство** — а сервер может отдать не сырые байты записи архива: нормализует «двойную упаковку» в `OpenFile` (`normalizeBookFile`) или отдаёт сконвертированный FB2 по `?convert=fb2` (в OPDS-лентах TXT/MD есть ОБЕ acquisition-ссылки: оригинал `.txt`/`.md` и сконвертированный `.fb2`). Поэтому дайджесты считаются **от отдаваемых вариантов файла**, а не от сырых записей архива:

- Таблица `media_file_digests` (users/catalog.sqlite — в **catalog.sqlite**, миграция `catalog/00018`): `(file_id, kind, digest, size, mtime)`, PK `(file_id, kind, digest)`, обычный (не partial) индекс `media_file_digests_digest_idx (digest)`. Виды `kind`:
  - `'partial'` — partialMD5 исходного отдаваемого файла (байты `OpenFile`);
  - `'partial_fb2'` — partialMD5 сконвертированного сервером FB2 (`TXTToFB2`/`MDToFB2`, только для `txt`/`md`);
  - `'filename'` / `'filename_fb2'` — MD5 basename исходного или `.fb2`-имени файла (для режима `checksum_method = filename`).
- Колонки `size` и `mtime` фиксируют версию строки `media_files`: `FindMediaFileByDigest` и `MediaFileDigestValues` делают `JOIN media_files f ON f.id = d.file_id AND f.size = d.size AND f.mtime = d.mtime` — при изменении файла или повторном импорте с новым `size`/`mtime` старые дайджесты автоматически перестают матчиться (без хуков удаления). `enrich` считает файл уже обогащённым по дайджестам, только если в таблице есть строка `kind = 'partial'` с текущими `size/mtime` (`EnrichFile.NeedDigests`).

Два дополняющих способа наполнения таблицы:

1. **Горячий перехват на лету при отдаче файла (`file_digest_capture.go`)** — основной способ без ожидания фона:
   - Оба скачивания — `/api/v1/publications/file` (включая `?convert=fb2` и `?convert=cbz`) и `/opds/files/{fileId}/{name...}` (включая `?convert=fb2`) — оборачивают `http.ResponseWriter` в `fileDigestCapture` и в `defer` вызывают `recordCapturedFileDigest` → `Bridge.RecordServedFileAsync`.
   - `fileDigestCapture` прогоняет байты ответа через `PartialMD5Sampler` параллельно с записью в сокет: **диск не читается повторно, архивы не распаковываются заново**, MD5 считается только для 12 окон (≤12 КиБ суммарно).
   - Дайджест сохраняется **только для полного ответа**: `status == 200`, не `HEAD`, без заголовка `Range`, и число фактически записанных байтов равно заявленному `Content-Length` (если он выставлен). Поэтому ни 206-диапазон, ни обрыв скачивания посередине не дадут ложного дайджеста куска файла.
   - Запись в SQLite идёт **асинхронной горутиной** с собственным таймаутом 5 с (`RecordMediaFileDigests` вставляет строку с `size`/`mtime` прямо из текущей `media_files` и `ON CONFLICT DO NOTHING` — повторное скачивание той же книги даёт микросекундный no-op и не влияет на время ответа).
   - Итог: **любая книга, скачанная через сервер (в исходном или сконвертированном формате), сразу после скачивания уже в индексе дайджестов** — KOReader, только что скачавший её по OPDS, синхронизирует прогресс в веб без ожидания обогащения. Если книга не была скачана или мост KOSync выключен (`s.deps.KOSync == nil`), горячая запись не выполняется — остаётся фоновый `enrich`.
2. **Фоновое обогащение `library.enrich`** — досчитывает дайджесты всех файлов библиотеки (для книг, которые уже лежат на устройствах с прошлых скачиваний мимо сервера, либо ещё не скачивались):
   - Выборки `ListEnrichFilesInArchive`/`ListPlainEnrichFiles` включают `NeedDigests` (нет свежей строки `'partial'` с совпадающими `size/mtime`). Для уже импортированных библиотек на новой версии сервера запустите «Обогатить файлы» один раз (или дождитесь пост-импортного `enrich`).
   - Обычные (не nested) файлы и записи архивов: `OpenFile` отдаёт ровно байты потока записи — `partial` partialMD5 и `filename` MD5 считаются в `enrichOne` через `PartialMD5Sampler` в `io.MultiWriter` в общем потоке `WalkEntries` без повторного чтения архива.
   - **TXT/MD**: параллельно с потоком накапливается буфер через `cappedBuffer` (не более `convert.MaxInputBytes + 1` = 64 МиБ); если файл ≤ лимита (тот же предел, что у HTTP-выдачи — она отвечает 413 на большие), конвертируется `convert.TXTToFB2`/`MDToFB2` с общим заголовком `convert.BookTitleFromFileName(baseName)` (в `httpserver` `convertedBookTitle` делегирует в ту же функцию — заголовок FB2 не разойдётся, конвертер детерминирован побайтово). Из результата считаются `partial_fb2` и `filename_fb2`. Повторного чтения файла с диска тоже нет.
   - **Nested-обёртки** (`isNestedContainer` по магическим байтам начала — та же логика, что в `content.normalizeBookFile`): поток записи ≠ отдаваемым байтам, поэтому дайджест берётся через штатный `content.OpenFile` (`enrich.Service.SetContentOpener(contentService)` подключается в `main.go`; опциональный интерфейс `BookFileOpener`, в тестах без него nested не пишется ложным дайджестом обёртки). Файлов немного, архив не перебирается по циклу `OpenEntry` для всех подряд; когда `OpenFile` даёт `ReaderAt`, `PartialMD5ReaderAt` читает **максимум 12 КиБ** точечными чтениями окон вместо чтения файла целиком. Ошибка `OpenFile` не записывает батч — следующий прогон повторит файл.
   - Батч-запись — `SetMediaFileDigests` одной транзакцией на порцию с гардой `WHERE EXISTS (... id = ? AND size = ? AND mtime = ?)` от гонки с импортом. Счётчик применённых файлов — `Result.Digested` (`digested` в JSON результата задачи).

`FindMediaFileByDigest(digest)` ищет **одним точечным запросом по обычному индексу `media_file_digests_digest_idx`** (`WHERE d.digest = ?`, без `OR` и сортировки по выражению) с JOIN на актуальную `size`/`mtime` и доступный файл текущего поколения неудалённой публикации; при нескольких копиях побеждает меньший `file_id`. Обычный индекс по `digest` избегает и ловушки partial index (SQLite не доказывал `partial_md5 != ''` для параметра `?` и делал полный скан ~2 с на большой базе — что пробивало 2-секундный таймаут push KOReader). План запроса проверен тестом через `EXPLAIN QUERY PLAN`.

## Семантика моста с веб-прогрессом (ARCHITECTURE §19.7)

Ключевое ограничение форматов: для reflowable-книг (EPUB/FB2) KOReader хранит позицию как **CRe xpointer** (`/body/DocFragment[11]/.../text().123`), а веб-читалка — **CFI** (`/6/4[...]!/...`) и долю `fraction`. Напрямую они не конвертируются без разбора конкретной рендер-модели CRe.

Поэтому реализованный мост такой:

1. **KOReader → web (надёжно через долю книги):**
   - При каждом `PUT /syncs/progress` позиция сначала сохраняется в `kosync_progress` (нативная таблица протокола — в ней точный xpointer сохраняется нетронутым для других KOReader-устройств).
   - Затем best-effort выполняется `Bridge.PushFromKOSync`: если `FindMediaFileByDigest` нашёл файл в каталоге — вызывается обычный `reading.Service.PutProgress` с:
     - `Fraction = percentage`,
     - `Locator = {"type":"fraction","fraction":<percentage>,"source":"kosync","xpointer":<xpointer до 1024 рун>}` (`xpointer` хранится только как диагностическое поле JSON, локатором служит `fraction`),
     - `DeviceID = "kosync:" + <device_id или device>` (≤120 рун),
     - `ContentHash` из каталожного файла.
   - Поскольку вызов идёт через штатный `PutProgress`, мост получает все существующие механизмы бесплатно: HLC LWW по серверному времени прихода, автостатусы (`none`/`want` → `reading`, `fraction ≥ 0.98` → `done`, явный `done` не понижается), пересчёт `read_marks` и фильтр «прочитано», запись в `sync_journal` (сущность `progress`) и **`SetChangeNotifier(syncService.Notify)` → SSE-уведомление открытым веб-клиентам** (они делают обычный pull и сходятся). «Продолжить чтение» и ленты `/opds/me/reading` тоже отражают чтение в KOReader.
   - Если файл не найден (документ не из этой библиотеки или `enrich` ещё не посчитал дайджест) или запись в `reading_progress` не удалась — **HTTP-ответ KOSync PUT всё равно `200`**: нативная позиция уже сохранена, синхронизация между KOReader-устройствами не должна ломаться из-за моста в веб (ошибка пишется в Warn-лог).
   - Веб-мост выполняется на отдельном контексте `context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)` — если клиент KOReader разорвал соединение по своему таймауту, уже сохранённый нативный прогресс не останется без отражения в вебе.
2. **Web → KOSync (только там, где позиция точная — постраничный формат):**
   - `reading.Service` вызывает `progressListener` (регистрируется через `SetProgressListener(kosyncBridge.HandleWebProgress)` в `main.go`) после коммита только при `result.Applied == true`. Listener покрывает **все** пути записи прогресса — REST `PUT /api/v1/reading/progress`, sync push и внутренние вызовы.
   - `HandleWebProgress` срабатывает **только для `locator.type == "page"`**: страница в веб-локаторе 0-based, в KOSync `progress` — строка с 1-based номером (`strconv.Itoa(page+1)`), `percentage = fraction`, `device = "Web"`, `device_id = "web:<deviceId>"` (непустой и не совпадающий с моделью устройства KOReader — self-detection клиента не примет позицию за свою).
   - Запись идёт под **все** актуальные дайджесты этого файла из `media_file_digests` (`MediaFileDigestValues` — исходный partialMD5, сконвертированный FB2 partialMD5 и MD5 имён): у разных устройств пользователя может стоять разный `checksum_method` и скачиваться разный вариант, а веб-позиция от дайджеста не зависит.
   - Listener пишет в `kosync_progress` напрямую через `SaveKOSyncProgress` и **никогда не вызывает `PutProgress`** — рекурсии и зацикливания нет (для локаторов, созданных KOSync-мостом, тип `fraction` listener вообще игнорирует).
   - Для CFI-книг из веба `progress` (xpointer) в KOSync **не затирается**: KOReader при pull прыгает по `progress` (`GotoXPointer`), игнорируя `percentage`. Обновить только процент, оставив старый xpointer, означало бы вернуть читателя в старое место при следующем pull — поэтому CFI-записи мост в сторону KOSync не передаёт.
3. **Восстановление `fraction`-локатора в веб-читалке:**
   - `fractionLocator` / `fractionFromLocator` в `reader-locator.ts` (кламп в `[0, 1]`).
   - `FoliateViewer`: `init` при отсутствии CFI делает `engine.init(null)` и затем `engine.goToTextFraction(fraction)`; `goToLocator` для `type: "fraction"` вызывает `engine.goToTextFraction`. `goToTextFraction` восстанавливает по **текстовой доле** (шкала `fractionOfCFI` — вес раздела + доля символов текста раздела): находит символ через `rangeAtCharFraction` (`TreeWalker` по текстовым узлам) и переходит через публичный `renderer.goTo({ index, anchor })`, ставя точный диапазон к началу экрана. Стандартный `goToFraction` пагинатора для этого не подходит: его доля считается от скроллируемых пикселей `start/(H−V)`, что при чужом `percentage` из KOReader сдвигает позицию на полвьюпорта (3–4 абзаца). Точность остаточного смещения — только разница метрик между страницами CRe на устройстве и весом текста HTML (обычно ближний абзац). Правило читалки «конфликт push/pull не двигает открытую книгу» сохраняется — позиция применяется при открытии/restore.
   - `ComicViewer`: `pageOfLocator` для `type: "fraction"` не применяется — `init` вычисляет `min(totalPages-1, floor(fraction*totalPages))` и зовёт `goToPage(page, false)` (без userInitiated), а `goToLocator` вызывает `goToFraction`. Если `totalPages` известен, можно использовать и точный `type: "page"` — он приоритетнее.

### Известные границы и ограничения

- **Оба отдаваемых формата TXT/MD (оригинал `.txt`/`.md` и сконвертированный `.fb2`)** и **нормализованные (распакованные) файлы** поддерживаются в дайджестах — скачивание сконвертированного FB2 корректно сопоставляется с исходной публикацией в каталоге. Проверено сквозным e2e на живом бинарнике (скачивание `?convert=fb2` из OPDS, независимый partialMD5 Node → KOSync PUT → веб-прогресс 0.42 и запись в истории).
- Файл должен попасть в `media_file_digests` до первой синхронизации KOReader: либо скачан через сервер (горячий перехват пишет сразу после отдачи полного тела), либо обработан фоновым `library.enrich`. Для старых импортированных библиотек с уже лежащими на устройствах книгами нужен один ручной запуск «Обогатить файлы» в админке (после него дайджесты пересчитываются только при изменении файла). Если файл не найден — в лог пишется Debug-строка `KOSync document not matched to catalog file, web bridge skipped`.
- Режим `checksum_method = filename` (MD5 имени) работает по имени файла в `OpenFile`/`basename` пути и `.fb2` имени конвертированного файла; имя файла в URL ленты OPDS (`PublicationFilename` из названия публикации) может отличаться от имени в Content-Disposition — рекомендуемый и по умолчанию стандартный режим KOReader — **binary** (partialMD5 по содержимому).
- Открытая веб-читалка не прыгает на приходящие по SSE обновления прогресса (правило консистентности UI — чтобы не сбивать читающего). Переход на новую позицию из KOSync проявится при следующем открытии книги или явном restore.

## Env и API профиля

Env:
- `BOOKCATALOG_KOSYNC_ENABLED` (`true` по умолчанию) — при `false` все методы `/kosync` и `/kosync/*` отвечают `404` (никогда не отдают SPA HTML), а `GET /api/v1/auth/methods` возвращает `"kosync": false`.
- `BOOKCATALOG_KOSYNC_PASSWORD_POLICY` (`standard` по умолчанию) — `standard` / `strict` / `off`.

HTTP API для веб-профиля (под `requireAuth`, обычные сессии пользователя — Bearer или cookie; в Swagger/OpenAPI есть):
- `GET /api/v1/auth/methods` — добавлены поля `kosync` (bool) и `kosyncPasswordPolicy` (`"standard"` по умолчанию, `omitempty` для пустой строки).
- `GET /api/v1/profile/kosync-credentials` → `200 {"items": [KOSyncCredential]}` (только `id`, `name`, `createdAt`, `lastUsedAt`).
- `POST /api/v1/profile/kosync-credentials` `{name, password}` → `201 KOSyncCredential`; ошибки: `400` валидация, `409` имя занято или лимит (`MaxKOSyncCredentials`).
- `POST /api/v1/profile/kosync-credentials/delete` `{credentialId}` → `200 {"ok": true}` (`404` — чужой или уже отозванный UUID).

В UI профиля карточка «KOSync (KOReader)» видна при `methods.kosync === true` (включая open mode: там показывается только адрес сервера и подсказка, а список и форма паролей скрыты — список при этом даже не запрашивается).

## Инструкция подключения KOReader (для пользователя)

1. **Скачивание книг (OPDS):** в KOReader откройте OPDS-каталоги, добавьте `https://<host>/opds` (подробности про OPDS — `docs/agents/opds.md`). При закрытом режиме логин — ваш логин, пароль — **OPDS-пароль** из карточки «OPDS» профиля. Для комиксов есть ветка `/opds/comics`.
2. **Синхронизация прогресса (KOSync):**
   - Создайте пароль устройства в веб-профиле в карточке «KOSync (KOReader)» (сгенерируйте или задайте пароль; он показывается при вводе).
   - В KOReader: «Синхронизация чтения» (прогресс синхронизации) → настройки KOSync → «Свой сервер» (custom server URL) — введите `https://<host>/kosync` **без слэша на конце**.
   - Нажмите «Войти»: логин — ваш логин аккаунта Book Catalog, пароль — **пароль устройства KOSync** из профиля. Кнопка «Создать аккаунт»/регистрация на сервере отключена (вернёт 402 — это нормально).
   - Режим checksum: оставьте стандартный **binary** (по содержимому) на всех устройствах — либо `filename` везде, но не вперемешку (смешанные режимы KOReader сам считает разными документами — `K-DOC-4`). Для `filename` нужен `filename_md5` (считается enrich'ем вместе с partialMD5).
   - Синхронизируйте прогресс. При открытии книги в веб-читалке позиция приедет с сервера по LWW как доля книги.
3. **Безопасность транспорта:** `x-auth-key` — это несолёный MD5 пароля устройства. По публичной сети обязательно используйте HTTPS на reverse proxy (вне localhost). Пароль устройства можно в любой момент отозвать в профиле — другие устройства продолжат работать.

## Тесты

- `internal/kosync/digest_test.go` — сэмплер против независимого seek-эталона на 15 размерах файлов и разных кусках потока, границы окон, отсутствие влияния байтов вне окон, **7 синтетических golden-векторов LuaJIT** и **разреженный 1 GiB вектор всех 12 окон** (`266ff27c24919f4cec96f90f9b3231ca`) без аллокации гигабайта памяти.
- `internal/kosync/bridge_test.go` — мост в обе стороны, пропуск неизвестного документа, изоляция ошибки PutProgress, запрет перезаписи xpointer CFI-записями, запись обоих дайджестов для `page`.
- `internal/users/kosync_test.go` — политики, уникальность имён, Argon2id от MD5-ключа, запрет основного/OPDS пароля, case-sensitivity hex, отзыв, `last_used_at`.
- `internal/reading/sqlite/kosync_test.go` — таблица `kosync_progress` (Nil user open mode без FK, LWW с меньшим процентом, отсутствие `device_id`, изоляция пользователей) и методы сервиса с клампом `percentage`.
- `internal/catalog/sqlite/digest_store_test.go` — таблица `media_file_digests`, `EXPLAIN QUERY PLAN` по `media_file_digests_digest_idx`, поиск по partial / partial_fb2 / filename дайджестам, автоинвалидация при смене `size` файла и защита батча от гонки.
- `internal/enrich/digest_test.go` — расчёт дайджестов при `NeedHash=false`: оригинальный поток + сконвертированный FB2 (`partial_fb2` совпадает с выводом `convert.TXTToFB2` HTTP-выдачи), nested gzip-обёртка через `BookFileOpener` (`partialMD5` распакованного файла, а не обёртки; без opener ложный дайджест не пишется). Плюс `TestPartialMD5ReaderAtMatchesStream` в `digest_test.go` пакета kosync.
- `internal/httpserver/file_digest_capture_test.go` — защиты перехвата (полный 200 OK считается; Range/HEAD/206/усечённое тело относительно Content-Length пропускаются) и сквозной тест `GET /api/v1/publications/file`: отданные байты побайтово совпадают с клиентскими, дайджест асинхронно записывается в индекс и затем находится через `Bridge`.
- `internal/httpserver/kosync_test.go` — протокольные коды/тела на реальной SQLite, 404 при выключенном KOSync без утечки в SPA, схлопывание `//` без 307, auth (заголовки, Basic, open mode), изоляция двух пользователей, rate limit 429, сквозной мост KOReader→web (автостатус `done`, `sync_journal`, SSE notifier, возврат назад) и web→KOSync, профильные CRUD-эндпоинты и отзыв.
- UI: `reader-locator.spec.ts`, `foliate-viewer.spec.ts`, `comic-viewer.spec.ts`, `profile.spec.ts`.
