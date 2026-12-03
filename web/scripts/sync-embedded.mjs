import { cp, mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const webRoot = fileURLToPath(new URL('..', import.meta.url));
const source = path.join(webRoot, 'dist', 'book-catalog', 'browser');
const destination = path.join(webRoot, '..', 'internal', 'webui', 'dist');

await rm(destination, { recursive: true, force: true });
await mkdir(path.dirname(destination), { recursive: true });
await cp(source, destination, { recursive: true });

// version.json — идентификатор сборки для механизма «доступна новая версия UI».
// Список хешированных ассетов из index.html: у загруженной в браузер копии те же
// имена сидят в script/link-тегах, и расхождение означает, что на сервере уже
// другая сборка (см. VersionCheckService). Файл не хешированный, поэтому webui
// отдаёт его с Cache-Control: no-cache.
const indexHtml = await readFile(path.join(destination, 'index.html'), 'utf8');
const assets = [
  ...new Set(
    [...indexHtml.matchAll(/(?:main|styles)-[A-Za-z0-9_-]{8,}\.(?:js|css)/g)].map((match) => match[0])
  )
].sort();
await writeFile(path.join(destination, 'version.json'), JSON.stringify({ assets }, null, 2) + '\n');

console.log(
  `Embedded web UI synchronized: ${path.relative(webRoot, destination)} (version: ${assets.join(', ') || 'none'})`
);
