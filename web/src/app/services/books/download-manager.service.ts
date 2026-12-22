import { Injectable, computed, inject, signal } from '@angular/core';

import { AuthStore } from '@app/services/auth/auth-store';
import { coverUrl } from '@app/services/format';
import { createLocalCollection } from '@app/services/local-db';
import { CoverCache } from '@app/ui/cover/cover-cache';
import { BookFileStore } from './book-file-store';
import { resolveBookSource } from './book-source-resolver';
import { Xxh64 } from './xxh64';

export type DownloadState = 'downloading' | 'ready' | 'failed';

/** Происхождение загрузки: явный жест пользователя или автоматика (читалка,
 * предзагрузка). Явные никогда не вытесняются; авто подчиняется лимитам,
 * grace-периоду и приоритету «прочитанные комиксы первыми». У документов,
 * записанных до появления поля, origin трактуется как 'explicit'. */
export type DownloadOrigin = 'explicit' | 'auto';

/** Книги или комиксы: раздельные лимиты авто-кэша и правила вытеснения. */
export type DownloadKind = 'books' | 'comics';

/** Минимальные метаданные для постановки файла в очередь загрузки. */
export interface DownloadFileMeta {
  publicationId: string;
  fileId: string;
  /** Исходный формат файла каталога (fb2/epub/txt/cbz/cbr/…). */
  format: string;
  title?: string;
  authors?: string[];
  language?: string;
  genres?: string[];
  annotation?: string;
  /** Серия и номер — группировка «На устройстве» и диапазоны томов. */
  seriesName?: string;
  seriesNumber?: string;
  /** Размер в байтах (квота перед стартом и потолок предзагрузки). */
  size?: number;
}

/** Манифест загруженного на устройство файла (локальное состояние устройства, ARCHITECTURE §18.4). */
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
  origin: DownloadOrigin;
  kind: DownloadKind;
  seriesName?: string;
  seriesNumber?: string;
  /** Последнее открытие из кэша — основа LRU и grace-периода вытеснения. */
  lastAccessedAt?: string;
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

/** Кандидат в очереди загрузки: либо свежий meta, либо док failed на resume. */
interface QueueEntry {
  meta: DownloadFileMeta;
  origin: DownloadOrigin;
}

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
 * DownloadManager: загрузки в OPFS (.part → ready, resume через Range,
 * xxh64) через две последовательные полосы очереди — explicit (явные
 * жесты, в т.ч. диапазон томов) и auto (автосохранение читалки и
 * предзагрузка). Полосы не мешают друг другу: тяжёлый монстр в auto не
 * блокирует явную очередь и наоборот. Вытеснение авто-кэша живёт в
 * CacheGc — перед стартом передачи менеджер уведомляет его через
 * beforeTransfer-хук, чтобы освободить место в рамках политики хранения.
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
  /** Элементы в работе и в очередях — для индикаторов в UI. */
  readonly activeCount = computed(
    () =>
      this.itemsSignal().filter((item) => item.state === 'downloading').length +
      this.explicitQueue.length +
      this.autoQueue.length,
  );
  /** Кэш проверок наличия файла в OPFS (включая книги, открытые онлайн). */
  private readonly localPresence = new Map<string, boolean>();

  /** Очереди полос: внутри каждой — строго последовательно. */
  private readonly explicitQueue: QueueEntry[] = [];
  private readonly autoQueue: QueueEntry[] = [];
  private readonly laneRunning: Record<DownloadOrigin, boolean> = {
    explicit: false,
    auto: false,
  };

  /** Файл, открытый в читалке прямо сейчас: CacheGc его не вытесняет. */
  private currentFileId: string | null = null;

  private readonly beforeTransferHooks: Array<
    (neededBytes: number, kind: DownloadKind) => Promise<void>
  > = [];

  private ownerId(): string {
    return this.authStore.state() === 'authenticated' ? (this.authStore.user()?.id ?? '') : '';
  }

  async ready(): Promise<void> {
    await this.collection.ready();
    await this.refresh();
  }

  /** Регистрирует слушателя «перед стартом передачи» (CacheGc). */
  onBeforeTransfer(
    hook: (neededBytes: number, kind: DownloadKind) => Promise<void>,
  ): () => void {
    this.beforeTransferHooks.push(hook);
    return () => {
      const index = this.beforeTransferHooks.indexOf(hook);
      if (index >= 0) {
        this.beforeTransferHooks.splice(index, 1);
      }
    };
  }

  /** Файл, открытый в читалке прямо сейчас: CacheGc его не вытесняет. */
  setCurrentFile(fileId: string | null): void {
    this.currentFileId = fileId;
    if (fileId) {
      void this.touch(fileId);
    }
  }

  /** Открыт ли файл в читалке прямо сейчас (защита от вытеснения). */
  isCurrent(fileId: string): boolean {
    return this.currentFileId === fileId;
  }

  /** Обновляет lastAccessedAt документа с этим fileId (открытие из кэша). */
  async touch(fileId: string): Promise<void> {
    const userId = this.ownerId();
    if (!userId) {
      return;
    }
    const id = `${userId}:${fileId}`;
    const doc = await this.collection.findOne({ id }, { async: true });
    if (!doc || doc.state !== 'ready') {
      return;
    }
    await this.put({ ...doc, lastAccessedAt: new Date().toISOString() });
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

  /**
   * Ставит файл в очередь загрузки (или возобновляет failed). Дедупликация:
   * готовый, качающийся или уже стоящий в очереди файл не дублируется.
   */
  async download(meta: DownloadFileMeta, origin: DownloadOrigin = 'explicit'): Promise<void> {
    const userId = this.ownerId();
    if (
      !userId ||
      !meta.publicationId ||
      !meta.fileId ||
      !meta.format ||
      this.resolveSource(meta.fileId, meta.format) === null
    ) {
      return;
    }
    const id = `${userId}:${meta.fileId}`;
    if (this.abortControllers.has(id) || this.isQueued(id)) {
      return;
    }
    const existing = await this.collection.findOne({ id }, { async: true });
    if (existing?.state === 'ready') {
      return;
    }
    const entry: QueueEntry = {
      meta: { ...meta, authors: meta.authors ?? [] },
      origin: origin === 'auto' ? 'auto' : (existing?.origin ?? 'explicit'),
    };
    this.queueFor(origin).push(entry);
    // Сразу отражаем failed-документ как ожидающий, чтобы UI показывал
    // элемент в очереди, а не мёртвую ошибку.
    if (existing && existing.state === 'failed') {
      await this.put({ ...existing, state: 'downloading', error: undefined });
    }
    this.pump(origin);
  }

  /** Постановка авто-загрузки (автосохранение читалки, предзагрузка). */
  async queueAuto(meta: DownloadFileMeta): Promise<void> {
    await this.download(meta, 'auto');
  }

  private queueFor(origin: DownloadOrigin): QueueEntry[] {
    return origin === 'explicit' ? this.explicitQueue : this.autoQueue;
  }

  private isQueued(id: string): boolean {
    return [...this.explicitQueue, ...this.autoQueue].some(
      (entry) => `${this.ownerId()}:${entry.meta.fileId}` === id,
    );
  }

  /** Запускает полосу, если она свободна: одна передача за раз. */
  private pump(origin: DownloadOrigin): void {
    if (this.laneRunning[origin]) {
      return;
    }
    const entry = this.queueFor(origin).shift();
    if (!entry) {
      return;
    }
    this.laneRunning[origin] = true;
    void this.runTransfer(entry.meta, entry.origin).finally(() => {
      this.laneRunning[origin] = false;
      this.pump(origin);
    });
  }

  private resolveSource(fileId: string, format: string) {
    return resolveBookSource(fileId, format);
  }

  /** Тело передачи: resume через Range, xxh64, .part → ready. */
  private async runTransfer(meta: DownloadFileMeta, origin: DownloadOrigin): Promise<void> {
    const userId = this.ownerId();
    const fileId = meta.fileId;
    const source = this.resolveSource(fileId, meta.format);
    if (!source || !userId) {
      return;
    }
    const id = `${userId}:${fileId}`;
    const controller = new AbortController();
    this.abortControllers.set(id, controller);

    const now = new Date().toISOString();
    const resumeFrom = await this.bookFiles.partSize(fileId, source.opfsFormat);
    const existing = await this.collection.findOne({ id }, { async: true });
    let doc: DownloadDoc = {
      id,
      userId,
      publicationId: meta.publicationId,
      fileId,
      format: source.sourceFormat,
      localFormat: source.localFormat,
      title: existing?.title || meta.title || 'Без названия',
      authors: existing?.authors ?? meta.authors ?? [],
      language: existing?.language ?? meta.language ?? '',
      genres: existing?.genres ?? meta.genres ?? [],
      annotation: existing?.annotation ?? meta.annotation ?? '',
      state: 'downloading',
      origin,
      kind: source.localFormat === 'cbz' ? 'comics' : 'books',
      seriesName: existing?.seriesName ?? meta.seriesName,
      seriesNumber: existing?.seriesNumber ?? meta.seriesNumber,
      lastAccessedAt: existing?.lastAccessedAt ?? now,
      bytesTotal: meta.size ?? existing?.bytesTotal ?? 0,
      bytesReceived: resumeFrom,
      createdAt: existing?.createdAt ?? now,
      updatedAt: now,
    };

    try {
      // Политика хранения получает шанс вытеснить авто-кэш до проверки квоты.
      const needed = Math.max(0, (meta.size ?? doc.bytesTotal) - resumeFrom);
      for (const hook of this.beforeTransferHooks) {
        await hook(needed, doc.kind);
      }
      const quota = await this.estimateQuota();
      const missing = meta.size ? Math.max(0, meta.size - resumeFrom) : 0;
      if (quota.quota > 0 && missing > 0 && quota.quota - quota.usage < missing) {
        await this.fail(doc, 'Недостаточно места в хранилище браузера');
        return;
      }
      await this.put(doc);
      // Сохраняем обложку в локальный кэш, чтобы она была доступна офлайн
      // и на странице «На устройстве», и в карточке публикации.
      const cover = coverUrl(fileId);
      if (cover) {
        void this.coverCache.warm(cover);
      }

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
        if (!meta.size || resumeFrom === meta.size) {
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
        bytesTotal: totalBytesFromHeaders(response.headers, received) || doc.bytesTotal,
        bytesReceived: received,
      };

      // Серверный xxh64 сырых байтов файла сверяем только при загрузке с нуля
      // (и не для серверной конвертации, где байты результата другие).
      const hashHeader = response.headers.get('X-Content-Hash') ?? '';
      const hasher =
        !resumed && !source.convert && hashHeader.startsWith('xxh64:') ? new Xxh64() : null;
      const expectedHash = hasher ? hashHeader.slice('xxh64:'.length).toLowerCase() : '';

      const writable = await this.bookFiles.openPart(fileId, source.opfsFormat, resumed);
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
        await this.bookFiles.deletePart(fileId, source.opfsFormat);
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
        const partSize = await this.bookFiles.partSize(fileId, source.opfsFormat);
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
   * (автосохранение): без повторного сетевого запроса переносит blob
   * в постоянный OPFS-файл и создаёт манифест ready.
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
    if (existing?.state === 'ready' || this.abortControllers.has(id) || this.isQueued(id)) {
      return;
    }
    const source = this.resolveSource(meta.fileId, meta.format);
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
      origin: 'auto',
      kind: localFormat === 'cbz' ? 'comics' : 'books',
      seriesName: existing?.seriesName,
      seriesNumber: existing?.seriesNumber,
      lastAccessedAt: now,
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
  async checkLocal(
    files: ReadonlyArray<{ fileId: string; format: string }>,
  ): Promise<Set<string>> {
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
        const source = this.resolveSource(fileId, format);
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

  /** Отменяет активную загрузку / снимает с очереди и удаляет файл (готовый или .part) с устройства. */
  async remove(id: string): Promise<void> {
    const userId = this.ownerId();
    if (!userId) {
      return;
    }
    this.abortControllers.get(id)?.abort();
    this.dropFromQueues(id);
    const doc = await this.collection.findOne({ id }, { async: true });
    if (doc) {
      await this.bookFiles.delete(doc.fileId, doc.localFormat);
      await this.bookFiles.deletePart(doc.fileId, doc.localFormat);
      this.localPresence.delete(`${doc.fileId}:${doc.localFormat}`);
    }
    await this.collection.removeOne({ id });
    await this.reloadSignal(userId);
  }

  /** Удаляет все готовые авто-документы (кнопка «Очистить авто-кэш»). */
  async removeAllAuto(): Promise<number> {
    const autos = this.itemsSignal().filter((item) => item.state === 'ready' && item.origin === 'auto');
    for (const doc of autos) {
      await this.remove(doc.id);
    }
    return autos.length;
  }

  private dropFromQueues(id: string): void {
    const matches = (entry: QueueEntry) => `${this.ownerId()}:${entry.meta.fileId}` === id;
    for (let i = this.explicitQueue.length - 1; i >= 0; i--) {
      if (matches(this.explicitQueue[i])) {
        this.explicitQueue.splice(i, 1);
      }
    }
    for (let i = this.autoQueue.length - 1; i >= 0; i--) {
      if (matches(this.autoQueue[i])) {
        this.autoQueue.splice(i, 1);
      }
    }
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

  /** Файлы OPFS без манифеста (онлайн-кэш читалки) — для сводки и очистки. */
  async orphanFiles(): Promise<Array<{ fileId: string; format: string; size: number }>> {
    const [files, docs] = await Promise.all([
      this.bookFiles.list(),
      this.collection.find({ userId: this.ownerId() }, { async: true }).fetch(),
    ]);
    const covered = new Set(docs.map((doc) => `${doc.fileId}:${doc.localFormat}`));
    return files.filter((file) => !covered.has(`${file.fileId}:${file.format}`));
  }

  /** Удаляет «сиротские» файлы OPFS (онлайн-кэш читалки без манифеста). */
  async removeOrphans(): Promise<number> {
    const orphans = await this.orphanFiles();
    for (const orphan of orphans) {
      await this.bookFiles.delete(orphan.fileId, orphan.format);
      this.localPresence.delete(`${orphan.fileId}:${orphan.format}`);
    }
    return orphans.length;
  }

  /** Файловый доступ для вытеснения: удаляет документ и его файл OPFS. */
  async evict(id: string): Promise<void> {
    await this.remove(id);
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
