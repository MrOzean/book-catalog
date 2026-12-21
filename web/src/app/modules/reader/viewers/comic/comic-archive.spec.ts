import { isPageImage, naturalCompare, readCbzEntries, readCbzEntry } from './comic-archive';

/** Собирает минимальный ZIP с заданными записями (stored или deflate-raw). */
async function makeZip(files: { name: string; data: string; deflate?: boolean }[]): Promise<Blob> {
  const encoder = new TextEncoder();
  const chunks: Uint8Array<ArrayBuffer>[] = [];
  const central: Uint8Array<ArrayBuffer>[] = [];
  let offset = 0;

  const u16 = (value: number): Uint8Array<ArrayBuffer> => {
    const bytes = new Uint8Array(2);
    new DataView(bytes.buffer).setUint16(0, value, true);
    return bytes;
  };
  const u32 = (value: number): Uint8Array<ArrayBuffer> => {
    const bytes = new Uint8Array(4);
    new DataView(bytes.buffer).setUint32(0, value, true);
    return bytes;
  };
  const join = (...parts: Uint8Array<ArrayBuffer>[]): Uint8Array<ArrayBuffer> => {
    const out = new Uint8Array(parts.reduce((sum, part) => sum + part.length, 0));
    let pos = 0;
    for (const part of parts) {
      out.set(part, pos);
      pos += part.length;
    }
    return out;
  };

  for (const file of files) {
    const nameBytes = encoder.encode(file.name);
    const raw = encoder.encode(file.data);
    let method = 0;
    let payload = raw;
    if (file.deflate) {
      method = 8;
      const compressed = await new Response(
        new Response(raw).body!.pipeThrough(new CompressionStream('deflate-raw'))
      ).arrayBuffer();
      payload = new Uint8Array(compressed);
    }
    const localHeader = join(
      u32(0x04034b50),
      u16(20),
      u16(0x0800),
      u16(method),
      u16(0),
      u16(0),
      u32(0),
      u32(payload.length),
      u32(raw.length),
      u16(nameBytes.length),
      u16(0),
      nameBytes
    );
    chunks.push(localHeader, payload);

    central.push(
      join(
        u32(0x02014b50),
        u16(20),
        u16(20),
        u16(0x0800),
        u16(method),
        u16(0),
        u16(0),
        u32(0),
        u32(payload.length),
        u32(raw.length),
        u16(nameBytes.length),
        u16(0),
        u16(0),
        u16(0),
        u16(0),
        u32(0),
        u32(offset),
        nameBytes
      )
    );
    offset += localHeader.length + payload.length;
  }

  const centralBytes = join(...central);
  const eocd = join(
    u32(0x06054b50),
    u16(0),
    u16(0),
    u16(files.length),
    u16(files.length),
    u32(centralBytes.length),
    u32(offset),
    u16(0)
  );
  return new Blob([join(...chunks, centralBytes, eocd)]);
}

describe('naturalCompare', () => {
  it('sorts numbered pages numerically instead of lexicographically', () => {
    const names = ['10.jpg', '2.jpg', '001.jpg', '1.jpg', 'page-12.png', 'page-3.png'];
    expect([...names].sort(naturalCompare)).toEqual([
      '1.jpg',
      '001.jpg',
      '2.jpg',
      '10.jpg',
      'page-3.png',
      'page-12.png'
    ]);
  });
});

describe('isPageImage', () => {
  it('filters out metadata and macOS service entries', () => {
    expect(isPageImage('1.jpg')).toBe(true);
    expect(isPageImage('pages/02.webp')).toBe(true);
    expect(isPageImage('ComicInfo.xml')).toBe(false);
    expect(isPageImage('__MACOSX/1.jpg')).toBe(false);
    expect(isPageImage('.DS_Store')).toBe(false);
  });
});

describe('local CBZ reader', () => {
  it('reads stored and deflated pages in natural order', async () => {
    const zip = await makeZip([
      { name: '10.jpg', data: 'ten', deflate: true },
      { name: '2.jpg', data: 'two' },
      { name: 'ComicInfo.xml', data: '<ComicInfo/>' },
      { name: '1.jpg', data: 'one', deflate: true }
    ]);
    const entries = await readCbzEntries(zip);
    expect(entries.map((entry) => entry.name)).toEqual(['1.jpg', '2.jpg', '10.jpg']);

    await expect((await readCbzEntry(zip, entries[0])).text()).resolves.toBe('one');
    await expect((await readCbzEntry(zip, entries[1])).text()).resolves.toBe('two');
    await expect((await readCbzEntry(zip, entries[2])).text()).resolves.toBe('ten');
  });

  it('rejects a non-ZIP payload', async () => {
    await expect(readCbzEntries(new Blob(['not a zip at all, definitely not']))).rejects.toThrow(/ZIP/);
  });
});
