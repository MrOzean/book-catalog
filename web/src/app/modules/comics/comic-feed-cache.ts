import { Injectable, inject } from '@angular/core';

import { AuthStore } from '@app/services/auth/auth-store';
import type { ComicsView } from './comics-query';

/** Срок жизни закешированной выдачи каталога комиксов. */
export const COMIC_FEED_TTL_MS = 10 * 60 * 1000;
/** Максимум записей (лент/страниц) в памяти. */
export const COMIC_FEED_MAX_ENTRIES = 20;
/** Ориентировочный лимит памяти под кеш (UTF-16 символы ≈ 2 байта). */
export const COMIC_FEED_MAX_BYTES = 25 * 1024 * 1024;

export interface ComicFeedChunk<T> {
  items: T[];
  hasMore: boolean;
  nextCursor: string;
  page: number;
  /** Дополнительные данные уровня иерархии (карточки папок/библиотек). */
  meta?: unknown;
}

export interface ComicFeedSnapshot<T> {
  items: T[];
  hasMore: boolean;
  nextCursor: string;
  lastPage: number;
  chunkCount: number;
  meta?: unknown;
}

interface StoredFeedChunk<T> extends ComicFeedChunk<T> {
  bytes: number;
}

interface FeedEntry {
  kind: 'feed';
  chunks: StoredFeedChunk<unknown>[];
  bytes: number;
  updatedAt: number;
}

interface PageEntry<T> {
  kind: 'page';
  response: T;
  bytes: number;
  updatedAt: number;
}

type CacheEntry = FeedEntry | PageEntry<unknown>;

function estimateBytes(value: unknown): number {
  try {
    return JSON.stringify(value).length * 2;
  } catch {
    return 1024;
  }
}

/**
 * In-memory LRU-кеш уже загруженных порций каталога комиксов. Живёт в root-сервисе
 * дольше страницы, поэтому возврат из карточки серии/выпуска восстанавливает
 * выдачу без повторных сетевых запросов.
 */
@Injectable({ providedIn: 'root' })
export class ComicFeedCache {
  private readonly authStore = inject(AuthStore);
  private readonly entries = new Map<string, CacheEntry>();
  private totalBytes = 0;

  /** Собрать закешированную бесконечную ленту (LRU-касание + проверка TTL). */
  getFeed<T>(view: ComicsView, queryKey: string): ComicFeedSnapshot<T> | null {
    const key = this.feedKey(view, queryKey);
    const entry = this.touch(key, 'feed');
    if (!entry || entry.kind !== 'feed' || entry.chunks.length === 0) {
      return null;
    }
    const chunks = entry.chunks as StoredFeedChunk<T>[];
    const last = chunks[chunks.length - 1];
    return {
      items: chunks.flatMap((chunk) => chunk.items),
      hasMore: last.hasMore,
      nextCursor: last.nextCursor,
      lastPage: last.page,
      chunkCount: chunks.length,
      meta: last.meta
    };
  }

  /** Дописать успешно загруженную порцию бесконечной ленты. */
  appendFeedChunk<T>(view: ComicsView, queryKey: string, chunk: ComicFeedChunk<T>): void {
    const key = this.feedKey(view, queryKey);
    const bytes = estimateBytes(chunk);
    let entry = this.entries.get(key);
    if (entry && entry.kind !== 'feed') {
      this.remove(key);
      entry = undefined;
    }
    if (!entry) {
      entry = { kind: 'feed', chunks: [], bytes: 0, updatedAt: Date.now() };
      this.entries.set(key, entry);
    } else {
      // Переносим в конец Map — свежая запись для LRU.
      this.entries.delete(key);
      this.entries.set(key, entry);
    }
    entry.chunks.push({ ...chunk, bytes });
    entry.bytes += bytes;
    entry.updatedAt = Date.now();
    this.totalBytes += bytes;
    this.prune();
  }

  /** Закешированная страница обычной (не бесконечной) пагинации. */
  getPage<T>(view: ComicsView, queryKey: string, pageNumber: number): T | null {
    const entry = this.touch(this.pageKey(view, queryKey, pageNumber), 'page');
    return entry && entry.kind === 'page' ? (entry.response as T) : null;
  }

  /** Сохранить успешный ответ страницы пагинации. */
  putPage<T>(view: ComicsView, queryKey: string, pageNumber: number, response: T): void {
    const key = this.pageKey(view, queryKey, pageNumber);
    if (this.entries.has(key)) {
      this.remove(key);
    }
    const bytes = estimateBytes(response);
    this.entries.set(key, { kind: 'page', response, bytes, updatedAt: Date.now() });
    this.totalBytes += bytes;
    this.prune();
  }

  clear(): void {
    this.entries.clear();
    this.totalBytes = 0;
  }

  private feedKey(view: ComicsView, queryKey: string): string {
    return `feed\u0000${this.userId()}\u0000${view}\u0000${queryKey}`;
  }

  private pageKey(view: ComicsView, queryKey: string, pageNumber: number): string {
    return `page\u0000${this.userId()}\u0000${view}\u0000${queryKey}\u0000${pageNumber}`;
  }

  private userId(): string {
    return this.authStore.user()?.id || 'guest';
  }

  private touch(key: string, kind: CacheEntry['kind']): CacheEntry | null {
    const entry = this.entries.get(key);
    if (!entry || entry.kind !== kind) {
      return null;
    }
    if (Date.now() - entry.updatedAt > COMIC_FEED_TTL_MS) {
      this.remove(key);
      return null;
    }
    this.entries.delete(key);
    this.entries.set(key, entry);
    return entry;
  }

  private remove(key: string): void {
    const entry = this.entries.get(key);
    if (!entry) {
      return;
    }
    this.entries.delete(key);
    this.totalBytes = Math.max(0, this.totalBytes - entry.bytes);
  }

  private prune(): void {
    while (
      this.entries.size > COMIC_FEED_MAX_ENTRIES ||
      (this.totalBytes > COMIC_FEED_MAX_BYTES && this.entries.size > 0)
    ) {
      const oldest = this.entries.keys().next().value as string | undefined;
      if (oldest === undefined) {
        break;
      }
      this.remove(oldest);
    }
  }
}
