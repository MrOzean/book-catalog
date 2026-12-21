import { ComicPageCache } from './comic-page-cache';

describe('ComicPageCache', () => {
  let created: string[];
  let revoked: string[];

  beforeEach(() => {
    created = [];
    revoked = [];
    vi.stubGlobal('URL', {
      ...URL,
      createObjectURL: vi.fn(() => {
        const url = `blob:mock-${created.length}`;
        created.push(url);
        return url;
      }),
      revokeObjectURL: vi.fn((url: string) => revoked.push(url))
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('deduplicates in-flight loads, prefetches neighbors and evicts beyond the limit', async () => {
    const loaded: number[] = [];
    const cache = new ComicPageCache(
      10,
      async (page) => {
        loaded.push(page);
        return new Blob([`page-${page}`]);
      },
      4,
      1
    );

    const [first, again] = await Promise.all([cache.get(0), cache.get(0)]);
    expect(first).toBe(again);
    expect(loaded.filter((page) => page === 0)).toHaveLength(1);
    await vi.waitFor(() => expect(cache.peek(1)).toBeDefined());

    for (let page = 2; page < 8; page += 1) {
      await cache.get(page);
    }
    // Суммарно созданных URL больше, но живых в кэше — не более maxEntries.
    expect(revoked.length).toBeGreaterThanOrEqual(created.length - 4);

    cache.destroy();
    expect(created.every((url) => revoked.includes(url))).toBe(true);
  });

  it('aborts in-flight requests on destroy', async () => {
    let aborted = false;
    const cache = new ComicPageCache(3, (_page, signal) => {
      signal.addEventListener('abort', () => {
        aborted = true;
      });
      return new Promise<Blob>(() => undefined);
    });
    const pending = cache.get(0);
    cache.destroy();
    await expect(pending).rejects.toMatchObject({ name: 'AbortError' });
    expect(aborted).toBe(true);
  });
});
