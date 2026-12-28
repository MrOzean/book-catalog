const ITEM_NAMESPACE = '6ba7b810-9dad-11d1-80b4-00c04fd430c8';

/** Детерминированный UUIDv5 (SHA-1) — одинаковый на всех устройствах. */
export function uuidV5(namespace: string, name: string): string {
  const nsHex = namespace.replace(/-/g, '');
  const nsBytes: number[] = [];
  for (let i = 0; i < 32; i += 2) {
    nsBytes.push(parseInt(nsHex.slice(i, i + 2), 16));
  }
  const nameBytes = Array.from(new TextEncoder().encode(name));
  const bytes = sha1([...nsBytes, ...nameBytes]);
  bytes[6] = (bytes[6] & 0x0f) | 0x50;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = bytes.map((b) => b.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20, 32)}`;
}

function sha1(message: number[]): number[] {
  const ml = message.length * 8;
  const data = message.slice();
  data.push(0x80);
  while (data.length % 64 !== 56) data.push(0);
  for (let i = 7; i >= 0; i -= 1) {
    data.push(Number((BigInt(ml) >> BigInt(i * 8)) & 0xffn));
  }
  let h0 = 0x67452301;
  let h1 = 0xefcdab89;
  let h2 = 0x98badcfe;
  let h3 = 0x10325476;
  let h4 = 0xc3d2e1f0;
  const rol = (value: number, bits: number) => ((value << bits) | (value >>> (32 - bits))) >>> 0;
  for (let offset = 0; offset < data.length; offset += 64) {
    const words = new Array<number>(80);
    for (let i = 0; i < 16; i += 1) {
      const base = offset + i * 4;
      words[i] = (((data[base] << 24) | (data[base + 1] << 16) | (data[base + 2] << 8) | data[base + 3]) >>> 0);
    }
    for (let i = 16; i < 80; i += 1) {
      words[i] = rol(words[i - 3] ^ words[i - 8] ^ words[i - 14] ^ words[i - 16], 1);
    }
    let a = h0;
    let b = h1;
    let c = h2;
    let d = h3;
    let e = h4;
    for (let i = 0; i < 80; i += 1) {
      let f = 0;
      let k = 0;
      if (i < 20) {
        f = (b & c) | (~b & d);
        k = 0x5a827999;
      } else if (i < 40) {
        f = b ^ c ^ d;
        k = 0x6ed9eba1;
      } else if (i < 60) {
        f = (b & c) | (b & d) | (c & d);
        k = 0x8f1bbcdc;
      } else {
        f = b ^ c ^ d;
        k = 0xca62c1d6;
      }
      const temp = (rol(a, 5) + (f >>> 0) + e + k + words[i]) >>> 0;
      e = d;
      d = c;
      c = rol(b, 30);
      b = a;
      a = temp;
    }
    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
  }
  const out: number[] = [];
  for (const h of [h0, h1, h2, h3, h4]) {
    out.push((h >>> 24) & 0xff, (h >>> 16) & 0xff, (h >>> 8) & 0xff, h & 0xff);
  }
  return out;
}

export function shelfItemId(shelfId: string, publicationId: string): string {
  return uuidV5(ITEM_NAMESPACE, `${shelfId}:${publicationId}`);
}

/** ID элемента-полки для серии: отдельное имя в namespace, ID выпусков не меняются. */
export function seriesShelfItemId(shelfId: string, seriesId: string): string {
  return uuidV5(ITEM_NAMESPACE, `${shelfId}:series:${seriesId}`);
}

const LEGACY_SHELF_ITEM_ID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{20}$/i;

/**
 * Канонический UUID элемента полки. Старые сборки из-за ошибки в uuidV5
 * писали в последнюю группу 20 hex-символов (44 символа всего) — лишние
 * 8 символов отбрасываем, первые 36 уже являются правильным UUIDv5.
 */
export function canonicalShelfItemId(id: string): string {
  return LEGACY_SHELF_ITEM_ID.test(id) ? id.slice(0, 36) : id;
}
