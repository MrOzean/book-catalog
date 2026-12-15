import { Xxh64 } from './xxh64';

const encoder = new TextEncoder();

describe('Xxh64', () => {
  it('matches canonical xxHash64 vectors', () => {
    const vectors: Array<[string, string]> = [
      ['', 'ef46db3751d8e999'],
      ['a', 'd24ec4f1a98c6e5b'],
      ['abc', '44bc2cf5ad770999'],
      ['message digest', '066ed728fceeb3be']
    ];
    for (const [input, expected] of vectors) {
      const hasher = new Xxh64();
      hasher.update(encoder.encode(input));
      expect(hasher.digestHex()).toBe(expected);
    }
  });

  it('matches Go cespare/xxhash vectors regardless of chunk boundaries', () => {
    const cases: Array<[Uint8Array, string]> = [
      [encoder.encode('a'.repeat(100)), '375041e8b1decfb3'],
      [encoder.encode('0123456789abcdef'.repeat(7)), '2f73e81718bc25df'],
      [encoder.encode('ab'.repeat(512 * 1024)), '60e356ae88cb4b16']
    ];
    for (const [data, expected] of cases) {
      for (const chunkSize of [1, 7, 31, 32, 33, 4096, data.length]) {
        const hasher = new Xxh64();
        for (let offset = 0; offset < data.length; offset += chunkSize) {
          hasher.update(data.subarray(offset, offset + chunkSize));
        }
        expect(hasher.digestHex()).toBe(expected);
      }
    }
  });
});
