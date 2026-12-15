/**
 * Потоковый xxHash64 (seed = 0) на BigInt — совместим с серверным
 * `xxh64:<hex>` (internal/enrich) для проверки целостности загрузок M3.
 * Без внешних зависимостей; обрабатывает полосы по 32 байта.
 */
const P1 = 0x9e3779b185ebca87n;
const P2 = 0xc2b2ae3d27d4eb4fn;
const P3 = 0x165667b19e3779f9n;
const P4 = 0x85ebca77c2b2ae63n;
const P5 = 0x27d4eb2f165667c5n;
const MASK = 0xffffffffffffffffn;

function rotl(value: bigint, bits: number): bigint {
  return ((value << BigInt(bits)) | (value >> BigInt(64 - bits))) & MASK;
}

function round(acc: bigint, input: bigint): bigint {
  return (rotl((acc + input * P2) & MASK, 31) * P1) & MASK;
}

function mergeRound(acc: bigint, value: bigint): bigint {
  return ((acc ^ round(0n, value)) * P1 + P4) & MASK;
}

export class Xxh64 {
  private acc = [P1 + P2, P2, 0n, -P1 & MASK];
  private totalLength = 0;
  private mem = new Uint8Array(0);


  update(chunk: Uint8Array): void {
    if (chunk.length === 0) {
      return;
    }
    this.totalLength += chunk.length;
    const needed = 32 - this.mem.length;
    if (chunk.length < needed) {
      const next = new Uint8Array(this.mem.length + chunk.length);
      next.set(this.mem);
      next.set(chunk, this.mem.length);
      this.mem = next;
      return;
    }

    let offset = 0;
    if (this.mem.length > 0) {
      const first = new Uint8Array(32);
      first.set(this.mem);
      first.set(chunk.subarray(0, needed), this.mem.length);
      this.consumeStripe(first, 0);
      offset = needed;
      this.mem = new Uint8Array(0);
    }
    const end = chunk.length - 32;
    for (; offset <= end; offset += 32) {
      this.consumeStripe(chunk, offset);
    }
    if (offset < chunk.length) {
      this.mem = chunk.slice(offset);
    }
  }

  digestHex(): string {
    let h: bigint;
    if (this.totalLength >= 32) {
      h = (rotl(this.acc[0], 1) + rotl(this.acc[1], 7) + rotl(this.acc[2], 12) + rotl(this.acc[3], 18)) & MASK;
      h = mergeRound(h, this.acc[0]);
      h = mergeRound(h, this.acc[1]);
      h = mergeRound(h, this.acc[2]);
      h = mergeRound(h, this.acc[3]);
    } else {
      h = P5;
    }
    h = (h + BigInt(this.totalLength)) & MASK;

    let offset = 0;
    const tail = this.mem;
    for (; offset + 8 <= tail.length; offset += 8) {
      const k1 = this.read64(tail, offset);
      h ^= rotl((k1 * P2) & MASK, 31) * P1 & MASK;
      h = (rotl(h, 27) * P1 + P4) & MASK;
    }
    if (offset + 4 <= tail.length) {
      const k1 = this.read32(tail, offset);
      h ^= (k1 * P1) & MASK;
      h = (rotl(h, 23) * P2 + P3) & MASK;
      offset += 4;
    }
    for (; offset < tail.length; offset += 1) {
      h ^= (BigInt(tail[offset]) * P5) & MASK;
      h = (rotl(h, 11) * P1) & MASK;
    }

    h ^= h >> 33n;
    h = (h * P2) & MASK;
    h ^= h >> 29n;
    h = (h * P3) & MASK;
    h ^= h >> 32n;
    return h.toString(16).padStart(16, '0');
  }

  private consumeStripe(source: Uint8Array, offset: number): void {
    for (let lane = 0; lane < 4; lane += 1) {
      this.acc[lane] = round(this.acc[lane], this.read64(source, offset + lane * 8));
    }
  }

  private read64(source: Uint8Array, offset: number): bigint {
    return new DataView(source.buffer, source.byteOffset + offset, 8).getBigUint64(0, true);
  }

  private read32(source: Uint8Array, offset: number): bigint {
    return BigInt(source[offset]) |
      (BigInt(source[offset + 1]) << 8n) |
      (BigInt(source[offset + 2]) << 16n) |
      (BigInt(source[offset + 3]) << 24n);
  }
}
