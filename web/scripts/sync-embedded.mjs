import { cp, mkdir, rm } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const webRoot = fileURLToPath(new URL('..', import.meta.url));
const source = path.join(webRoot, 'dist', 'book-catalog', 'browser');
const destination = path.join(webRoot, '..', 'internal', 'webui', 'dist');

await rm(destination, { recursive: true, force: true });
await mkdir(path.dirname(destination), { recursive: true });
await cp(source, destination, { recursive: true });

console.log(`Embedded web UI synchronized: ${path.relative(webRoot, destination)}`);
