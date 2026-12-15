import { Injectable } from '@angular/core';

const CACHE_NAME = 'bookcatalog-covers-v1';
/** Держим столько же обложек, сколько и dataGroup book-covers в Service Worker. */
const MAX_ENTRIES = 500;

/**
 * Локальный кэш обложек на Cache API: bc-cover кладёт сюда просмотренные
 * обложки, DownloadManager прогревает обложки скачанных книг, а без сети
 * обложка достаётся отсюда напрямую — без обречённых HTTP-запросов и даже
 * когда Service Worker не активен (dev-режим).
 */
@Injectable({ providedIn: 'root' })
export class CoverCache {
  private readonly supported = typeof caches !== 'undefined';

  async get(url: string): Promise<Blob | null> {
    if (!this.supported) {
      return null;
    }
    try {
      const cache = await caches.open(CACHE_NAME);
      const response = await cache.match(url);
      return response ? await response.blob() : null;
    } catch {
      return null;
    }
  }

  async put(url: string, blob: Blob): Promise<void> {
    if (!this.supported || !blob.size) {
      return;
    }
    try {
      const cache = await caches.open(CACHE_NAME);
      await cache.put(url, new Response(blob, { headers: { 'Content-Type': blob.type || 'image/jpeg' } }));
      await this.trim(cache);
    } catch {
      // Кэш опционален (нехватка квоты или ограничения приватного режима).
    }
  }

  /** Сохраняет обложку в кэш по сети, если её там ещё нет (вызывается при скачивании книги). */
  async warm(url: string): Promise<void> {
    if (!this.supported || (await this.get(url))) {
      return;
    }
    try {
      const response = await fetch(url, { credentials: 'same-origin' });
      if (response.ok) {
        await this.put(url, await response.blob());
      }
    } catch {
      // Нет сети — обложка просто останется незакэшированной.
    }
  }

  /** Вытесняет самые старые записи (keys() возвращает их в порядке добавления). */
  private async trim(cache: Cache): Promise<void> {
    const keys = await cache.keys();
    if (keys.length <= MAX_ENTRIES) {
      return;
    }
    for (const request of keys.slice(0, keys.length - MAX_ENTRIES)) {
      await cache.delete(request);
    }
  }
}
