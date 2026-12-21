/**
 * Минимальный читатель локального CBZ (ZIP) для офлайн-режима читалки.
 * Читает только центральный каталог архива и распаковывает по одной записи
 * через нативный DecompressionStream — архив целиком в память не грузится.
 */

export interface CbzEntry {
  name: string;
  method: number;
  compressedSize: number;
  uncompressedSize: number;
  localHeaderOffset: number;
}

const EOCD_SIGNATURE = 0x06054b50;
const CENTRAL_SIGNATURE = 0x02014b50;
const LOCAL_SIGNATURE = 0x04034b50;
const EOCD_MIN_SIZE = 22;
const MAX_COMMENT_SIZE = 65_535;
const MAX_ENTRY_BYTES = 128 * 1024 * 1024;

const IMAGE_EXTENSIONS = new Set(['jpg', 'jpeg', 'png', 'gif', 'webp', 'avif', 'bmp']);

/** Естественное сравнение имён страниц: 1.jpg < 2.jpg < 10.jpg, без переполнения. */
export function naturalCompare(a: string, b: string): number {
  const left = a.split(/(\d+)/);
  const right = b.split(/(\d+)/);
  const length = Math.min(left.length, right.length);
  for (let i = 0; i < length; i += 1) {
    const x = left[i];
    const y = right[i];
    if (x === y) {
      continue;
    }
    const xNum = /^\d+$/.test(x);
    const yNum = /^\d+$/.test(y);
    if (xNum && yNum) {
      const trimmedX = x.replace(/^0+/, '') || '0';
      const trimmedY = y.replace(/^0+/, '') || '0';
      if (trimmedX.length !== trimmedY.length) {
        return trimmedX.length - trimmedY.length;
      }
      if (trimmedX !== trimmedY) {
        return trimmedX < trimmedY ? -1 : 1;
      }
      // Одинаковое число с разным числом ведущих нулей: короткое имя раньше.
      return x.length - y.length;
    }
    return x.toLowerCase() < y.toLowerCase() ? -1 : 1;
  }
  return left.length - right.length || (a < b ? -1 : a > b ? 1 : 0);
}

/** Читаем EOCD и центральный каталог ZIP, оставляя только изображения страниц. */
export async function readCbzEntries(file: Blob): Promise<CbzEntry[]> {
  if (file.size < EOCD_MIN_SIZE) {
    throw new Error('cbz: файл слишком мал для ZIP');
  }
  const tailSize = Math.min(file.size, EOCD_MIN_SIZE + MAX_COMMENT_SIZE);
  const tail = new DataView(await file.slice(file.size - tailSize).arrayBuffer());
  let eocdOffset = -1;
  for (let i = tail.byteLength - EOCD_MIN_SIZE; i >= 0; i -= 1) {
    if (tail.getUint32(i, true) === EOCD_SIGNATURE) {
      eocdOffset = i;
      break;
    }
  }
  if (eocdOffset < 0) {
    throw new Error('cbz: не найден конец центрального каталога ZIP');
  }
  const entryCount = tail.getUint16(eocdOffset + 10, true);
  const directoryOffset = tail.getUint32(eocdOffset + 16, true);
  if (entryCount === 0xffff || directoryOffset === 0xffffffff) {
    throw new Error('cbz: ZIP64 пока не поддерживается в локальном режиме');
  }

  const directory = new DataView(await file.slice(directoryOffset, file.size).arrayBuffer());
  const decoder = new TextDecoder('utf-8');
  const entries: CbzEntry[] = [];
  let offset = 0;
  for (let i = 0; i < entryCount; i += 1) {
    if (offset + 46 > directory.byteLength || directory.getUint32(offset, true) !== CENTRAL_SIGNATURE) {
      throw new Error('cbz: повреждён центральный каталог ZIP');
    }
    const method = directory.getUint16(offset + 10, true);
    const compressedSize = directory.getUint32(offset + 20, true);
    const uncompressedSize = directory.getUint32(offset + 24, true);
    const nameLength = directory.getUint16(offset + 28, true);
    const extraLength = directory.getUint16(offset + 30, true);
    const commentLength = directory.getUint16(offset + 32, true);
    const localHeaderOffset = directory.getUint32(offset + 42, true);
    const nameBytes = new Uint8Array(
      directory.buffer,
      directory.byteOffset + offset + 46,
      nameLength
    );
    const name = decoder.decode(nameBytes).replace(/\\/g, '/');
    offset += 46 + nameLength + extraLength + commentLength;

    if (!isPageImage(name) || uncompressedSize > MAX_ENTRY_BYTES || compressedSize === 0xffffffff) {
      continue;
    }
    entries.push({ name, method, compressedSize, uncompressedSize, localHeaderOffset });
  }
  entries.sort((a, b) => naturalCompare(a.name, b.name));
  return entries;
}

export function isPageImage(name: string): boolean {
  if (name.endsWith('/') || name.startsWith('__MACOSX/')) {
    return false;
  }
  const base = name.split('/').pop() ?? '';
  if (base.startsWith('.') || base.toLowerCase() === 'thumbs.db' || base.toLowerCase() === 'desktop.ini') {
    return false;
  }
  const dot = base.lastIndexOf('.');
  return dot >= 0 && IMAGE_EXTENSIONS.has(base.slice(dot + 1).toLowerCase());
}

/** Извлекает одну страницу из локального CBZ (stored или deflate). */
export async function readCbzEntry(file: Blob, entry: CbzEntry, signal?: AbortSignal): Promise<Blob> {
  signal?.throwIfAborted();
  const header = new DataView(await file.slice(entry.localHeaderOffset, entry.localHeaderOffset + 30).arrayBuffer());
  if (header.byteLength < 30 || header.getUint32(0, true) !== LOCAL_SIGNATURE) {
    throw new Error('cbz: повреждён локальный заголовок записи');
  }
  const dataStart =
    entry.localHeaderOffset + 30 + header.getUint16(26, true) + header.getUint16(28, true);
  const data = file.slice(dataStart, dataStart + entry.compressedSize);
  if (entry.method === 0) {
    return data;
  }
  if (entry.method === 8) {
    if (typeof DecompressionStream === 'undefined') {
      throw new Error('cbz: браузер не поддерживает DecompressionStream');
    }
    // Через arrayBuffer + Response работает и в jsdom, где у Blob нет .stream().
    const bytes = await data.arrayBuffer();
    signal?.throwIfAborted();
    const stream = new Response(bytes).body!.pipeThrough(new DecompressionStream('deflate-raw'));
    const buffer = await new Response(stream).arrayBuffer();
    signal?.throwIfAborted();
    if (buffer.byteLength > MAX_ENTRY_BYTES) {
      throw new Error('cbz: страница превышает допустимый размер');
    }
    return new Blob([buffer]);
  }
  throw new Error(`cbz: неподдерживаемый метод сжатия ${entry.method}`);
}
