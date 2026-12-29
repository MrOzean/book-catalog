# Вендоренный foliate-js

Движок читалки. Апстрим: <https://github.com/johnfactotum/foliate-js> (MIT, см. LICENSE).

- **Коммит:** `78914aef4466eb960965702401634c2cb348e9b1` (2026-05-01, master).
- В npm пакет `foliate-js` опубликован третьей стороной (не автором) — не использовать.

## Состав

Скопированы корневые модули движка и `vendor/zip.js` + `vendor/fflate.js`
(единственные runtime-зависимости, тоже вендоренные апстримом). Не копировались:
`ui/`, `reader.js`/`reader.html` (демо-UI Foliate), `tests/`, `rollup*`, `dict.js`,
`opds.js` — наше UI своё, сборка esbuild.

**Локальные изменения** (помечены `// PATCH(book-catalog):` в коде):

1. `pdf.js` заменён заглушкой (оригинал тянет `vendor/pdfjs/pdf.mjs`, ~12 МБ).
   PDF открывает **отдельный** `PdfViewer` (`viewers/pdf/`) напрямую на npm-пакете
   `pdfjs-dist` (worker и cmaps/standard_fonts/wasm — из `node_modules/pdfjs-dist`
   в `/assets/pdfjs/`), вендоренный foliate `pdf.js` не используется и не возвращается.
2. `paginator.js`, четыре места — поддержка режима прокрутки в
   веб-интеграции:
   - `scrollBy` в scrolled-режиме не клампится к `#scrollBounds` (±экран от
     последнего `scrollTo`): кламп ломал колесо мыши, границы браузер
     применяет сам;
   - в detail события `relocate` добавлены `atStart`/`atEnd` (края прокрутки
     секции) — страница читалки по ним листает главы на краях осознанными
     жестами (доп. тик колеса, вертикальный свайп): пагинатор держит одну
     секцию, нативный скролл в конце главы иначе упирается;
   - `fraction` в scrolled-режиме считается от прокручиваемого диапазона
     (контент минус вьюпорт), а не от высоты контента — иначе доля секции
     в её конце не достигает 1 и прогресс книги занижен/скачет на стыках;
   - якорь-доля в `#scrollToAnchor` (seek) — от того же диапазона, для
     согласованности с `fraction`.

Все остальные файлы — байт-в-байт из апстрима, не редактировать. При
обновлении вендора патчи перенести (искать по `PATCH(book-catalog)`).

## Обновление

```bash
curl -L -o foliate-js.tar.gz https://github.com/johnfactotum/foliate-js/archive/<commit>.tar.gz
tar -xzf foliate-js.tar.gz
# скопировать те же файлы поверх (pdf.js НЕ копировать — он наш stub),
# обновить коммит в этом файле, прогнать npx ng test --watch=false и npm run build
```

`view.d.ts`, `search.d.ts`, `text-walker.d.ts`, `overlayer.d.ts` — наши декларации
типов (апстрим типов не поставляет); при обновлении сверить сигнатуры с
`view.js`, `search.js`, `text-walker.js`, `overlayer.js`.
