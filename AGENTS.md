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
- **OIDC-идентичности — таблица `user_identities` (users.sqlite), а не колонки users**: у пользователя может быть несколько привязок `(issuer, subject)`. 
- **В REST API нет path-параметров с идентификаторами** (`/users/{id}` — нельзя): чтение — GET с query (`?fileId=`), мутации — POST/PATCH с идентификатором в теле (`POST /api/v1/users/delete` с `{"userId": ...}`, как `POST /api/v1/libraries/delete`).
- Фильтры выдачи публикаций (`/api/v1/search/publications`, `/api/v1/libraries/publications`) — списки: параметр повторяется (`format=fb2&format=epub`), значения группы объединяются OR по умолчанию; для author/series/genre/keyword есть `<name>Operation=and|or`. Годы: точный `year` несовместим с диапазоном `yearMin`/`yearMax` (400). Лимит — 20 значений на фильтр (`MaxPublicationFilterValues`).
- Логи и комментарии в коде — на русском, это норма проекта.
