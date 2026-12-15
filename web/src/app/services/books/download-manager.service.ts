import { Injectable, computed, inject, signal } from '@angular/core';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import { coverUrl } from '@app/services/format';
import { createLocalCollection } from '@app/services/local-db';
import { CoverCache } from '@app/ui/cover/cover-cache';
import { BookFileStore } from './book-file-store';
import { resolveBookSource } from './book-source-resolver';
import { Xxh64 } from './xxh64';

export type DownloadState = 'downloading' | 'ready' | 'failed';

/** Манифест явно скачанной книги (локальное состояние устройства, ARCHITECTURE §18.4). */
export interface DownloadDoc {
  /** `${userId}:${fileId}` — первичный ключ. */
  id: string;
  userId: string;
  publicationId: string;
  fileId: string;
  /** Исходный формат файла (txt/md). */
  format: string;
  /** Формат в OPFS и читалке (fb2 для сконвертированных txt/md). */
  localFormat: string;
  title: string;
  authors: string[];
  language: string;
  genres: string[];
  annotation: string;
  state: DownloadState;
  bytesTotal: number;
  bytesReceived: number;
  error?: string;
  createdAt: string;
  updatedAt: string;
}

export interface StorageInfo {
  supported: boolean;
  persisted: boolean;
  usage: number;
  quota: number;
}

const PROGRESS_FLUSH_MS = 300;

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === 'AbortError';
}

/** Парсит общий размер из Content-Range ("bytes 100-199/5000") или Content-Length. */
export function totalBytesFromHeaders(headers: Headers, receivedBefore: number): number {
  const contentRange = headers.get('Content-Range');
  const match = contentRange ? /\/(\d+)$/.exec(contentRange) : null;
  if (match) {
    return Number(match[1]);
  }
  const length = Number(headers.get('Content-Length'));
  return Number.isFinite(length) && length > 0 ? receivedBefore + length : 0;
}

/**
 * DownloadManager (M3): явные загрузки книг в OPFS с resume (.part → ready),
 * проверкой xxh64 (при полной загрузке), контролем квоты и persist().
 * Скачанные книги открываются тем же ReaderPage из BookFileStore без сети,
 * а список манифестов обслуживает страницу «Загрузки» и офлайн-поиск.
 */
@Injectable({ providedIn: 'root' })
export class DownloadManager {
  private readonly authStore = inject(AuthStore);
  private readonly bookFiles = inject(BookFileStore);
  private readonly coverCache = inject(CoverCache);
  private readonly collection = createLocalCollection<DownloadDoc>('downloads');
  private readonly abortControllers = new Map<string, AbortController>();

  private readonly itemsSignal = signal<DownloadDoc[]>([]);
  readonly items = this.itemsSignal.asReadonly();
  readonly activeCount = computed(
    () => this.itemsSignal().filter((item) => item.state === 'downloading').length,
  );
  /** Кэш проверок наличия файла в OPFS (включая книги, открытые онлайн). */
  private readonly localPresence = new Map<string, boolean>();

  private ownerId(): string {
    return this.authStore.state() === 'authenticated' ? (this.authStore.user()?.id ?? '') : '';
  }

  async ready(): Promise<void> {
    await this.collection.ready();
    await this.refresh();
  }

  /** Загружает манифесты текущего пользователя; прерванные загрузки → failed (с .part для resume). */
  async refresh(): Promise<void> {
    const userId = this.ownerId();
    if (!userId) {
      this.itemsSignal.set([]);
      return;
    }
    await this.collection.ready();
    const docs = await this.collection.find({ userId }, { async: true }).fetch();
    for (const doc of docs) {
      if (doc.state === 'downloading' && !this.abortControllers.has(doc.id)) {
        await this.put({
          ...doc,
          state: 'failed',
          error: 'interrupted',
          updatedAt: new Date().toISOString(),
        });
      }
    }
    await this.reloadSignal(userId);
  }

  /** Запускает (или возобновляет после сбоя) загрузку книги на устройство. */
  async download(publication: catalog_Publication): Promise<void> {
    const userId = this.ownerId();
    const file = publication.file;
    if (
      !userId ||
      !publication.id ||
      !file?.id ||
      !file.format ||
      file.availability === 'missing'
    ) {
      return;
    }
    const source = resolveBookSource(file.id, file.format);
    if (!source) {
      return;
    }
    const format = source.sourceFormat;
    const convert = source.convert;
    const localFormat = source.localFormat;
    const opfsFormat = source.opfsFormat;
    const id = `${userId}:${file.id}`;
    if (this.abortControllers.has(id)) {
      return;
    }

    const now = new Date().toISOString();
    const resumeFrom = await this.bookFiles.partSize(file.id, opfsFormat);
    const existing = await this.collection.findOne({ id }, { async: true });
    let doc: DownloadDoc = {
      id,
      userId,
      publicationId: publication.id,
      fileId: file.id,
      format,
      localFormat,
      title: publication.title || file.relativePath || file.innerPath || 'Без названия',
      authors: (publication.authors ?? []).map((author) => author.name ?? '').filter(Boolean),
      language: publication.language ?? '',
      genres: publication.genres ?? [],
      annotation: publication.annotation ?? '',
      state: 'downloading',
      bytesTotal: file.size ?? 0,
      bytesReceived: resumeFrom,
      createdAt: existing?.createdAt ?? now,
      updatedAt: now,
    };
    if (resumeFrom > 0) {
      const quota = await this.estimateQuota();
      if (
        quota.quota > 0 &&
        quota.quota - quota.usage < Math.max(0, (file.size ?? 0) - resumeFrom)
      ) {
        await this.fail(doc, 'Недостаточно места в хранилище браузера');
        return;
      }
    } else {
      const quota = await this.estimateQuota();
      if (file.size && quota.quota > 0 && quota.quota - quota.usage < file.size) {
        await this.fail(doc, 'Недостаточно места в хранилище браузера');
        return;
      }
    }
    await this.put(doc);
    // Сохраняем обложку в локальный кэш, чтобы она была доступна офлайн
    // и на странице «На устройстве», и в карточке публикации.
    const cover = coverUrl(file.id);
    if (cover) {
      void this.coverCache.warm(cover);
    }

    const controller = new AbortController();
    this.abortControllers.set(id, controller);
    try {
      // Закрепляем хранилище по жесту пользователя, чтобы ОС не вытеснила книги.
      if (typeof navigator !== 'undefined' && typeof navigator.storage?.persist === 'function') {
        void navigator.storage.persist().catch(() => false);
      }

      const headers: Record<string, string> =
        resumeFrom > 0 ? { Range: `bytes=${resumeFrom}-` } : {};
      const response = await fetch(source.downloadUrl, {
        headers,
        signal: controller.signal,
        credentials: 'same-origin',
      });
      if (response.status === 416 && resumeFrom > 0) {
        // Сервер считает диапазон невалидным — локальный .part уже полный.
        if (!file.size || resumeFrom === file.size) {
          await this.finish(doc, 0);
          return;
        }
      }
      if (!response.ok) {
        throw new Error(`HTTP ${response.status}`);
      }

      const resumed = response.status === 206 && resumeFrom > 0;
      let received = resumed ? resumeFrom : 0;
      doc = {
        ...doc,
        bytesTotal: totalBytesFromHeaders(response.headers, received),
        bytesReceived: received,
      };

      // Серверный xxh64 сырых байтов файла сверяем только при загрузке с нуля
      // (и не для серверной конвертации, где байты результата другие).
      const hashHeader = response.headers.get('X-Content-Hash') ?? file.hash ?? '';
      const hasher = !resumed && !convert && hashHeader.startsWith('xxh64:') ? new Xxh64() : null;
      const expectedHash = hasher ? hashHeader.slice('xxh64:'.length).toLowerCase() : '';

      const writable = await this.bookFiles.openPart(file.id, opfsFormat, resumed);
      if (!writable) {
        throw new Error('OPFS недоступен');
      }

      if (!response.body) {
        await writable.close();
        throw new Error('Пустой ответ сервера');
      }
      const reader = response.body.getReader();
      let lastFlush = Date.now();
      try {
        for (;;) {
          const { done, value } = await reader.read();
          if (done) {
            break;
          }
          if (!value || value.byteLength === 0) {
            continue;
          }
          await writable.write(value);
          hasher?.update(value);
          received += value.byteLength;
          if (Date.now() - lastFlush >= PROGRESS_FLUSH_MS) {
            lastFlush = Date.now();
            doc = { ...doc, bytesReceived: received, updatedAt: new Date().toISOString() };
            await this.put(doc);
          }
        }
        await writable.close();
      } catch (err) {
        await writable.abort().catch(() => undefined);
        throw err;
      }

      if (doc.bytesTotal > 0 && received !== doc.bytesTotal) {
        throw new Error(`Загружено ${received} из ${doc.bytesTotal} байт`);
      }
      if (hasher && hasher.digestHex() !== expectedHash) {
        await this.bookFiles.deletePart(file.id, opfsFormat);
        await this.fail(
          { ...doc, bytesReceived: 0 },
          'Контрольная сумма не совпала — файл повреждён',
        );
        return;
      }
      await this.finish({ ...doc, bytesReceived: received }, received);
    } catch (err) {
      if (isAbortError(err)) {
        await this.put({
          ...doc,
          state: 'failed',
          error: 'cancelled',
          updatedAt: new Date().toISOString(),
        });
      } else {
        const partSize = await this.bookFiles.partSize(file.id, opfsFormat);
        const message = err instanceof Error ? err.message : 'Ошибка загрузки';
        await this.fail({ ...doc, bytesReceived: partSize }, message);
      }
    } finally {
      this.abortControllers.delete(id);
      await this.reloadSignal(userId);
    }
  }

  /**
   * Регистрирует книгу, которую читалка только что скачала по сети
   * (настройка «Скачивать при чтении»): без повторного сетевого запроса
   * переносит blob в постоянный OPFS-файл и создаёт манифест ready.
   */
  async registerDownloaded(
    meta: { publicationId: string; fileId: string; format: string; title?: string },
    blob: Blob,
  ): Promise<void> {
    const userId = this.ownerId();
    if (!userId || blob.size === 0) {
      return;
    }
    const id = `${userId}:${meta.fileId}`;
    const existing = await this.collection.findOne({ id }, { async: true });
    if (existing?.state === 'ready' || this.abortControllers.has(id)) {
      return;
    }
    const source = resolveBookSource(meta.fileId, meta.format);
    if (!source) {
      return;
    }
    const localFormat = source.localFormat;
    const now = new Date().toISOString();
    const doc: DownloadDoc = {
      id,
      userId,
      publicationId: meta.publicationId,
      fileId: meta.fileId,
      format: source.sourceFormat,
      localFormat,
      title: existing?.title || meta.title || 'Без названия',
      authors: existing?.authors ?? [],
      language: existing?.language ?? '',
      genres: existing?.genres ?? [],
      annotation: existing?.annotation ?? '',
      state: 'ready',
      bytesTotal: blob.size,
      bytesReceived: blob.size,
      createdAt: existing?.createdAt ?? now,
      updatedAt: now,
    };
    await this.put(doc);
    if (!(await this.bookFiles.has(meta.fileId, source.opfsFormat))) {
      await this.bookFiles.put(meta.fileId, source.opfsFormat, blob);
    }
    const cover = coverUrl(meta.fileId);
    if (cover) {
      void this.coverCache.warm(cover);
    }
    this.localPresence.set(`${meta.fileId}:${source.opfsFormat}`, true);
    await this.reloadSignal(userId);
  }

  /**
   * Возвращает множество fileId, доступных локально без сети: явно скачанные
   * (ready) или уже сохранённые в OPFS при предыдущем онлайн-чтении.
   */
  async checkLocal(files: ReadonlyArray<{ fileId: string; format: string }>): Promise<Set<string>> {
    const readyIds = new Set(
      this.itemsSignal()
        .filter((item) => item.state === 'ready')
        .map((item) => item.fileId),
    );
    const result = new Set<string>();
    await Promise.all(
      files.map(async ({ fileId, format }) => {
        if (readyIds.has(fileId)) {
          result.add(fileId);
          return;
        }
        const source = resolveBookSource(fileId, format);
        if (!source) {
          return;
        }
        const cacheKey = `${fileId}:${source.opfsFormat}`;
        let present = this.localPresence.get(cacheKey);
        if (present === undefined) {
          present = await this.bookFiles.has(fileId, source.opfsFormat);
          this.localPresence.set(cacheKey, present);
        }
        if (present) {
          result.add(fileId);
        }
      }),
    );
    return result;
  }

  /** Отменяет активную загрузку и удаляет книгу (готовую или .part) с устройства. */
  async remove(id: string): Promise<void> {
    const userId = this.ownerId();
    if (!userId) {
      return;
    }
    this.abortControllers.get(id)?.abort();
    const doc = await this.collection.findOne({ id }, { async: true });
    if (doc) {
      await this.bookFiles.delete(doc.fileId, doc.localFormat);
      await this.bookFiles.deletePart(doc.fileId, doc.localFormat);
      this.localPresence.delete(`${doc.fileId}:${doc.localFormat}`);
    }
    await this.collection.removeOne({ id });
    await this.reloadSignal(userId);
  }

  async storageInfo(): Promise<StorageInfo> {
    const { usage, quota } = await this.estimateQuota();
    let persisted = false;
    if (typeof navigator !== 'undefined' && typeof navigator.storage?.persisted === 'function') {
      persisted = await navigator.storage.persisted().catch(() => false);
    }
    return {
      supported:
        typeof navigator !== 'undefined' && typeof navigator.storage?.getDirectory === 'function',
      persisted,
      usage,
      quota,
    };
  }

  async requestPersist(): Promise<boolean> {
    if (typeof navigator === 'undefined' || typeof navigator.storage?.persist !== 'function') {
      return false;
    }
    return navigator.storage.persist().catch(() => false);
  }

  private async finish(doc: DownloadDoc, received: number): Promise<void> {
    const ok = await this.bookFiles.promotePart(doc.fileId, doc.localFormat);
    if (!ok) {
      await this.fail(doc, 'Не удалось сохранить файл в OPFS');
      return;
    }
    this.localPresence.set(`${doc.fileId}:${doc.localFormat}`, true);
    await this.put({
      ...doc,
      state: 'ready',
      bytesReceived: received > 0 ? received : doc.bytesTotal,
      error: undefined,
      updatedAt: new Date().toISOString(),
    });
  }

  private async fail(doc: DownloadDoc, error: string): Promise<void> {
    await this.put({ ...doc, state: 'failed', error, updatedAt: new Date().toISOString() });
  }

  private async estimateQuota(): Promise<{ usage: number; quota: number }> {
    if (typeof navigator === 'undefined' || typeof navigator.storage?.estimate !== 'function') {
      return { usage: 0, quota: 0 };
    }
    const estimate = await navigator.storage.estimate().catch(() => ({ usage: 0, quota: 0 }));
    return { usage: estimate.usage ?? 0, quota: estimate.quota ?? 0 };
  }

  private async reloadSignal(userId: string): Promise<void> {
    if (this.ownerId() !== userId) {
      return;
    }
    const docs = await this.collection.find({ userId }, { async: true }).fetch();
    docs.sort((a, b) => b.updatedAt.localeCompare(a.updatedAt));
    this.itemsSignal.set(docs);
  }

  private async put(doc: DownloadDoc): Promise<void> {
    const updated = await this.collection.updateOne({ id: doc.id }, { $set: doc });
    if (updated === 0) {
      try {
        await this.collection.insert(doc);
      } catch {
        await this.collection.updateOne({ id: doc.id }, { $set: doc });
      }
    }
    await this.reloadSignal(doc.userId);
  }
}
