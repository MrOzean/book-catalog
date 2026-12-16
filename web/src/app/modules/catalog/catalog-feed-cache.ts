import { Injectable, inject } from '@angular/core';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { catalog_PublicationPage } from '@app/api/generated/models/catalog_PublicationPage';
import { AuthStore } from '@app/services/auth/auth-store';

/** Срок жизни закешированной выдачи каталога. */
export const CATALOG_FEED_TTL_MS = 10 * 60 * 1000;
/** Максимум записей (лент/страниц) в памяти. */
export const CATALOG_FEED_MAX_ENTRIES = 20;
/** Ориентировочный лимит памяти под кеш (UTF-16 символы ≈ 2 байта). */
export const CATALOG_FEED_MAX_BYTES = 25 * 1024 * 1024;

export interface CatalogFeedChunk {
  /** Запрошенный pageSize этой порции (порции могут быть разного размера). */
  requestedSize: number;
  items: catalog_Publication[];
  hasMore: boolean;
  nextCursor: string;
}

export interface CatalogFeedSnapshot {
  items: catalog_Publication[];
  hasMore: boolean;
  nextCursor: string;
  chunkCount: number;
  lastRequestedSize: number;
}

interface StoredFeedChunk extends CatalogFeedChunk {
  bytes: number;
}

interface FeedEntry {
  kind: 'feed';
  chunks: StoredFeedChunk[];
  bytes: number;
  updatedAt: number;
}

interface PageEntry {
  kind: 'page';
  response: catalog_PublicationPage;
  bytes: number;
  updatedAt: number;
}

type CacheEntry = FeedEntry | PageEntry;

function estimateBytes(value: unknown): number {
  try {
    return JSON.stringify(value).length * 2;
  } catch {
    return 1024;
  }
}

/**
 * In-memory LRU-кеш уже загруженных порций каталога. Живёт в root-сервисе
 * дольше страницы каталога, поэтому возврат из публикации/по меню к прежним
 * фильтрам восстанавливает ленту без повторных сетевых запросов.
 */
@Injectable({ providedIn: 'root' })
export class CatalogFeedCache {
  private readonly authStore = inject(AuthStore);
  private readonly entries = new Map<string, CacheEntry>();
  private totalBytes = 0;

  /** Собрать закешированную бесконечную ленту (LRU-касание + проверка TTL). */
  getFeed(queryKey: string): CatalogFeedSnapshot | null {
    const entry = this.touch(this.feedKey(queryKey), 'feed');
    if (!entry || entry.kind !== 'feed' || entry.chunks.length === 0) {
      return null;
    }
    const last = entry.chunks[entry.chunks.length - 1];
    return {
      items: entry.chunks.flatMap((chunk) => chunk.items),
      hasMore: last.hasMore,
      nextCursor: last.nextCursor,
      chunkCount: entry.chunks.length,
      lastRequestedSize: last.requestedSize
    };
  }

  /** Дописать успешно загруженную порцию бесконечной ленты. */
  appendFeedChunk(queryKey: string, chunk: CatalogFeedChunk): void {
    const key = this.feedKey(queryKey);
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
  getPage(queryKey: string, pageNumber: number): catalog_PublicationPage | null {
    const entry = this.touch(this.pageKey(queryKey, pageNumber), 'page');
    return entry && entry.kind === 'page' ? entry.response : null;
  }

  /** Сохранить успешный ответ страницы пагинации. */
  putPage(queryKey: string, pageNumber: number, response: catalog_PublicationPage): void {
    const key = this.pageKey(queryKey, pageNumber);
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

  private feedKey(queryKey: string): string {
    return `feed\u0000${this.userId()}\u0000${queryKey}`;
  }

  private pageKey(queryKey: string, pageNumber: number): string {
    return `page\u0000${this.userId()}\u0000${queryKey}\u0000${pageNumber}`;
  }

  private userId(): string {
    return this.authStore.user()?.id || 'guest';
  }

  private touch(key: string, kind: CacheEntry['kind']): CacheEntry | null {
    const entry = this.entries.get(key);
    if (!entry || entry.kind !== kind) {
      return null;
    }
    if (Date.now() - entry.updatedAt > CATALOG_FEED_TTL_MS) {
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
      this.entries.size > CATALOG_FEED_MAX_ENTRIES ||
      (this.totalBytes > CATALOG_FEED_MAX_BYTES && this.entries.size > 0)
    ) {
      const oldest = this.entries.keys().next().value as string | undefined;
      if (oldest === undefined) {
        break;
      }
      this.remove(oldest);
    }
  }
}
