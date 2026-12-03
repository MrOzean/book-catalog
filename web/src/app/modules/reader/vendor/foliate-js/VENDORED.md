# Вендоренный foliate-js

Движок читалки. Апстрим: <https://github.com/johnfactotum/foliate-js> (MIT, см. LICENSE).

- **Коммит:** `78914aef4466eb960965702401634c2cb348e9b1` (2026-05-01, master).
- В npm пакет `foliate-js` опубликован третьей стороной (не автором) — не использовать.

## Состав

Скопированы корневые модули движка и `vendor/zip.js` + `vendor/fflate.js`
(единственные runtime-зависимости, тоже вендоренные апстримом). Не копировались:
`ui/`, `reader.js`/`reader.html` (демо-UI Foliate), `tests/`, `rollup*`, `dict.js`,
`opds.js` — наше UI своё, сборка esbuild.

**Локальные изменения:** `pdf.js` заменён заглушкой (оригинал тянет
`vendor/pdfjs/pdf.mjs`, ~12 МБ; PDF-читалка — отдельный пункт M2 roadmap).
Все остальные файлы — байт-в-байт из апстрима, не редактировать.

## Обновление

```bash
curl -L -o foliate-js.tar.gz https://github.com/johnfactotum/foliate-js/archive/<commit>.tar.gz
tar -xzf foliate-js.tar.gz
# скопировать те же файлы поверх (pdf.js НЕ копировать — он наш stub),
# обновить коммит в этом файле, прогнать npx ng test --watch=false и npm run build
```

`view.d.ts` — наша декларация типов (апстрим типов не поставляет); при обновлении
сверить сигнатуры с `view.js`.
