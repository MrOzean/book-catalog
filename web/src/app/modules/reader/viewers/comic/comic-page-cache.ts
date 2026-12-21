export type ComicPageLoader = (pageIndex: number, signal: AbortSignal) => Promise<Blob>;

interface CacheEntry {
  url?: string;
  pending?: Promise<string>;
}

/**
 * Ограниченный LRU-кэш object URL страниц комикса с упреждающей загрузкой.
 * В отличие от неограниченного кэша апстримного comic-book.js, держит в памяти
 * не более maxEntries страниц и отзывает object URL вытесненных страниц.
 */
export class ComicPageCache {
  private readonly entries = new Map<number, CacheEntry>();
  private readonly abort = new AbortController();
  private destroyed = false;

  constructor(
    private readonly total: number,
    private readonly loader: ComicPageLoader,
    private readonly maxEntries = 8,
    private readonly prefetchRadius = 2
  ) {}

  /** URL текущей страницы; попутно запускает prefetch соседних. */
  async get(pageIndex: number): Promise<string> {
    const url = await this.load(pageIndex);
    this.prefetch(pageIndex);
    return url;
  }

  /** Подгружает соседние страницы в фоне, не блокируя показ текущей. */
  prefetch(pageIndex: number): void {
    if (this.destroyed) {
      return;
    }
    for (let delta = 1; delta <= this.prefetchRadius; delta += 1) {
      for (const next of [pageIndex + delta, pageIndex - delta]) {
        if (next >= 0 && next < this.total && !this.entries.has(next)) {
          void this.load(next).catch(() => undefined);
        }
      }
    }
  }

  /** Синхронно возвращает уже закэшированный URL (для повторного рендера). */
  peek(pageIndex: number): string | undefined {
    return this.entries.get(pageIndex)?.url;
  }

  destroy(): void {
    this.destroyed = true;
    this.abort.abort();
    for (const entry of this.entries.values()) {
      if (entry.url) {
        URL.revokeObjectURL(entry.url);
      }
    }
    this.entries.clear();
  }

  private async load(pageIndex: number): Promise<string> {
    if (this.destroyed) {
      throw new DOMException('cache destroyed', 'AbortError');
    }
    const existing = this.entries.get(pageIndex);
    if (existing?.url) {
      // LRU touch: переносим запись в конец Map.
      this.entries.delete(pageIndex);
      this.entries.set(pageIndex, existing);
      return existing.url;
    }
    if (existing?.pending) {
      return existing.pending;
    }
    const entry: CacheEntry = {};
    const signal = this.abort.signal;
    entry.pending = Promise.race([
      this.loader(pageIndex, signal),
      new Promise<never>((_, reject) => {
        const onAbort = (): void => reject(new DOMException('page load aborted', 'AbortError'));
        if (signal.aborted) {
          onAbort();
        } else {
          signal.addEventListener('abort', onAbort, { once: true });
        }
      })
    ])
      .then((blob) => {
        if (this.destroyed) {
          throw new DOMException('cache destroyed', 'AbortError');
        }
        entry.url = URL.createObjectURL(blob);
        entry.pending = undefined;
        this.evict();
        return entry.url;
      })
      .catch((error: unknown) => {
        this.entries.delete(pageIndex);
        throw error;
      });
    this.entries.set(pageIndex, entry);
    return entry.pending;
  }

  private evict(): void {
    while (this.entries.size > this.maxEntries) {
      const oldestKey = this.entries.keys().next().value as number | undefined;
      if (oldestKey === undefined) {
        break;
      }
      const oldest = this.entries.get(oldestKey);
      // Не вытесняем запись, которую ещё догружаем: снимем её при завершении.
      if (!oldest?.url) {
        break;
      }
      URL.revokeObjectURL(oldest.url);
      this.entries.delete(oldestKey);
    }
  }
}
