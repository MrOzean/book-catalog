# AGENTS.md — Book Catalog

Self-hosted сервер каталога книг и комиксов: Go (net/http, SQLite, Bleve) + Angular UI, встраиваемый в бинарник через `go:embed`. Архитектура — [ARCHITECTURE.md](ARCHITECTURE.md), план развития — [ROADMAP.md](ROADMAP.md), конвенции UI — [web/AGENTS.md](web/AGENTS.md).

## Кодировка файлов (Windows!)

Все текстовые файлы репозитория — **UTF-8 без BOM**. На этом уже несколько раз спотыкались:

- **НЕ редактировать файлы через PowerShell** (`Get-Content` / `Set-Content` / `Out-File` / `-replace | Set-Content`). Windows PowerShell 5.1 читает UTF-8 без BOM как ANSI (системная кодовая страница — CP1251/CP1252/… в зависимости от локали), а `-Encoding UTF8` пишет BOM — в итоге либо mojibake (например «в†ђ РСЃС‚РѕС‡РЅРёРєРё» при CP1251), либо BOM, ломающий `JSON.parse` и инструменты. Точечные правки — только через edit/write-инструменты агента.
- **Массовые механические замены — через Node.js** (всегда доступен, работает в UTF-8 по умолчанию):

  ```bash
  node -e "const fs=require('fs');const f='path/file.ts';fs.writeFileSync(f,fs.readFileSync(f,'utf8').replaceAll('old','new'))"
  ```

  Аналогично можно Go или Python (`python -c "..."` с явным `encoding='utf-8'`). PowerShell — только в крайнем случае и строго через `[System.IO.File]::ReadAllText($p, [Text.Encoding]::UTF8)` + `[System.IO.File]::WriteAllText($p, $text, [Text.UTF8Encoding]::new($false))`.
- После массовых правок — проверка: `node -e "JSON.parse(...)"` для json и grep по маркерам mojibake (`РЎ|С‚|Рѕ|в†|�`).
- Двойное кодирование обратимо (`UTF8.GetString(<ANSI-кодировка>.GetBytes($text))`, у нас это CP1251), но только если после порчи файл читался с BOM (тогда порча одна) — иначе повторный «ремонт» уничтожает не-ASCII необратимо (U+FFFD). Сначала определить число порч и кодировку локали, потом чинить.
- Побочный эффект mojibake: `-replace` с кириллическими паттернами молча не матчится — «успешная» замена может ничего не сделать. Проверять результат, а не exit code.

## Команды

```bash
go build ./...                     # сборка backend
go test ./...                      # тесты backend
go generate ./cmd/book-catalog     # регенерация docs/swagger.json (swaggo) — после изменения API-моделей/аннотаций
npm run build                      # в web/: регенерация клиента + production UI + sync в internal/webui/dist
npx ng test --watch=false          # в web/: тесты UI
```

Порядок после изменения API: правка Go → `go generate ./cmd/book-catalog` → `npm run build` в web/ → пересборка бинарника.

## Особенности

- `internal/webui/dist` перезаписывается сборкой UI — после неё Go-бинарник пересобирать, а запущенный инстанс перезапускать: встроенный UI меняется только при компиляции.
- **`go run` плодит дерево процессов** и переживает убийство родителя: перед проверкой в браузере убеждаться, что порт 8080 не держит старый инстанс, иначе проверяешь старый код.
- API-модели с пагинацией отдают `items/page/pageSize/hasMore/total`; `total` — COUNT-запрос, для дорогих случаев (Bleve-поиск) только `hasMore`.
- **Дедлайны запросов**: JSON API ограничен `BOOKCATALOG_API_TIMEOUT` (30 с, middleware `apiTimeout` в httpserver) — истёкший дедлайн мапится `writeCatalogError` в 503 + `Retry-After`, а не в вечный спиннер. Исключения (`timeoutExemptPaths`): потоковые `/publications/file|cover|resource` и тяжёлые аналитические `/libraries/stats`, `/libraries/publications`; те же исключения у клиентского таймаута в UI (`TIMEOUT_EXEMPT_URLS` в timeout.interceptor.ts) — держать синхронно. Запросы дольше `BOOKCATALOG_SLOW_REQUEST_THRESHOLD` (5 с) логируются Warn'ом `slow HTTP request` в `logRequests` (стриминг исключён) — по журналу видно, что именно тормозит. Извлечение обложек/ресурсов ограничено общим лимитером `internal/iolimit` (`BOOKCATALOG_EXTRACT_MAX_PARALLEL`, 2) и `BOOKCATALOG_EXTRACT_TIMEOUT` (60 с); воркер singleflight оторван от контекста запроса (`context.WithoutCancel`) — ушедший клиент не прерывает прогрев кэша. `/readyz` пингует только reader-пулы (2 с): writer, занятый импортом, readiness не роняет. WAL-чекпоинт maintenance идёт через reader-пул в режиме `PASSIVE` (writer не простаивает под копией большого WAL, а новые SQLite-записи не блокируются); блокирующий `TRUNCATE` разрешён только синхронно на старте до запуска воркеров, optimize — через writer.
- **Импорт — чанкованный, без длинной транзакции**: записи буферизуются в памяти и сбрасываются транзакцией каждые `BOOKCATALOG_IMPORT_CHUNK_SIZE` записей — writer свободен всё время сканирования. Чанк не мельчить без нужды: горячие страницы индексов переписываются в WAL на каждом коммите (чанк 500 давал 4,4 млн кадров ≈ 17 ГБ WAL на 664 тыс. книг и +40% ко времени записи). **`wal_autocheckpoint=0` в DSN обязателен**: иначе каждый чанк-коммит синхронно копирует WAL в основной файл (замерено двукратное замедление импорта); чекпоинт после импорта делает `maintenance.TriggerAsync` (хук `importer.SetCheckpointTrigger`). Предварительной пометки `deleted=1` НЕТ: «пропавшие» книги помечаются инвертированным UPDATE в финальном Commit; каталог виден всё время импорта. Откат = перепривязка `generation_id` закоммиченных чанков к активному поколению (`repointGeneration`), а НЕ delete — upsert переносит в поколение и старые книги. Staging-остатки упавших процессов прибирает фоновый воркер `importing.RunRecoveryLoop` (10 мин) по реестру `activeImports` в PublicationStore; `FailImport` — upsert (строка поколения создаётся при BeginImport).
- **OIDC-идентичности — таблица `user_identities` (users.sqlite), а не колонки users**: у пользователя может быть несколько привязок `(issuer, subject)`.
- **Личные данные чтения (users.sqlite, миграция 00004)**: `reading_progress`/`reading_status`/`reading_events`/`read_marks`, API `/api/v1/reading/*`. Время в этих таблицах — INTEGER unix-nanos (НЕ TEXT RFC3339Nano: LWW-сравнения и keyset-пагинация требуют корректного порядка, текстовый формат с дробной частью лексикографически не монотонен). Конфликт позиций — LWW по `updated_at` с tie-break по `device_id`, никогда не max(fraction). `reading_events` — сессии с коалесценцией по окну `BOOKCATALOG_READING_SESSION_GAP` (30 мин), id — UUIDv7. FK на users нет: open mode пишет под Nil UUID. **Автостатус**: принятая запись прогресса (applied) в той же транзакции ставит статус публикации none/want → `reading`, fraction ≥ `ReadDoneFraction` → `done` (`autoStatusFromProgress`); явный `done` не понижается возвратом назад, неизменный статус не переписывается (updated_at статуса — от перехода, не от каждой страницы), stale-запись статус не трогает.
- **Фильтр поиска `hideRead`**: «прочитано» = статус done ИЛИ fraction ≥ 0.98 (порог зашит в `reading.ReadDoneFraction`, его смена требует пересчёта read_marks и полного reindex). SQLite-browse получает read-set pushdown'ом `NOT IN` (до 10 тыс. id, больше — запрос уходит на Bleve-путь), Bleve — MustNot по полю `readUsers` (декорация из `read_marks` при sync + точечные обновления через `search.Service.ReadUsersChanged`; старый индекс без поля → 409 до полного reindex).
- **Контентные хэши файлов** (`media_files.hash`, формат `xxh64:<hex>`): считает фоновая задача `library.hash_files` (`internal/filehash`, автозапуск после импорта + `POST /api/v1/libraries/hash`), блочно — архив открывается один раз, записи хэшируются проходом в порядке архива (solid-7z/RAR иначе распаковываются с начала на каждую запись). Импорт хэши не считает; upsert сохраняет хэш при неизменном size+mtime и сбрасывает при изменении файла. Это второй слой идентичности личных данных: reconciler (следующий шаг) перепривяжет осиротевший прогресс по хэшу.
- **В REST API нет path-параметров с идентификаторами** (`/users/{id}` — нельзя): чтение — GET с query (`?fileId=`), мутации — POST/PATCH с идентификатором в теле (`POST /api/v1/users/delete` с `{"userId": ...}`, как `POST /api/v1/libraries/delete`).
- Фильтры выдачи публикаций (`/api/v1/search/publications`, `/api/v1/libraries/publications`) — списки: параметр повторяется (`format=fb2&format=epub`), значения группы объединяются OR по умолчанию; для author/series/genre/keyword есть `<name>Operation=and|or`. Годы: точный `year` несовместим с диапазоном `yearMin`/`yearMax` (400). Лимит — 20 значений на фильтр (`MaxPublicationFilterValues`).
- **TXT и Markdown — книжные форматы с серверной конвертацией в FB2**: индексируются folder-сканером (без парсера, заголовок из имени файла) и INPX (EXT=txt/md); в браузере читаются через `GET /api/v1/publications/file?fileId=…&format=txt|md&convert=fb2`
- Логи и комментарии в коде — на русском, это норма проекта.
