# Кодировка файлов на Windows

Канонические правила для всего репозитория. Краткая версия — в корневом [AGENTS.md](../../AGENTS.md); при массовых правках читать этот файл целиком.

Все текстовые файлы репозитория — **UTF-8 без BOM**:

- **НЕ редактировать файлы через PowerShell** (`Get-Content` / `Set-Content` / `Out-File` / `-replace | Set-Content`). Windows PowerShell 5.1 читает UTF-8 без BOM как ANSI (системная кодовая страница — CP1251/CP1252/… в зависимости от локали), а `-Encoding UTF8` пишет BOM — в итоге либо mojibake (например «в†ђ РСЃС‚РѕС‡РЅРёРєРё» при CP1251), либо BOM, ломающий `JSON.parse` и инструменты. Точечные правки — только через edit/write-инструменты агента или Node.js/Go/Python с **UTF-8 без BOM**.

- **Массовые механические замены — через Node.js** (всегда доступен, работает в UTF-8 по умолчанию):

  ```bash

  node -e "const fs=require('fs');const f='path/file.ts';fs.writeFileSync(f,fs.readFileSync(f,'utf8').replaceAll('old','new'))"

  ```

  Аналогично можно Go или Python (`python -c "..."` с явным `encoding='utf-8'`). PowerShell — только в крайнем случае и строго через `[System.IO.File]::ReadAllText($p, [Text.Encoding]::UTF8)` + `[System.IO.File]::WriteAllText($p, $text, [Text.UTF8Encoding]::new($false))`.

- После массовых правок — проверка: `node -e "JSON.parse(...)"` для json и grep по маркерам mojibake (`РЎ|С‚|Рѕ|в†|�`).

- Двойное кодирование обратимо (`UTF8.GetString(<ANSI-кодировка>.GetBytes($text))`), но только если после порчи файл читался с BOM (тогда порча одна) — иначе повторный «ремонт» уничтожает не-ASCII необратимо (U+FFFD). Сначала определить число порч и кодировку локали, потом чинить.

- Побочный эффект mojibake: `-replace` с кириллическими паттернами молча не матчится — «успешная» замена может ничего не сделать. Проверять результат, а не exit code.
