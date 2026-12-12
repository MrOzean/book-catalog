import { DestroyRef, Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import type { reading_Annotation } from '@app/api/generated/models/reading_Annotation';
import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { createLocalCollection } from '@app/services/local-db';
import { ReadingStateService, ReaderLocator } from '@app/services/reading/reading.service';

/** Пауза перед повторной попыткой отправки после сбоя сети/сервера. */
export const ANNOTATIONS_SYNC_RETRY_MS = 10_000;
const PAGE_SIZE = 200;

/**
 * Локальный документ аннотации (SignalDB + IndexedDB). Поля version/updatedAt/
 * deviceId/deleted — задел cursor-sync M3: tombstone удаления не стирается до
 * подтверждения сервером, а грязные документы дожимаются при появлении сети.
 */
export interface ReaderAnnotationDoc {
  /** Серверный UUIDv7 либо локальный UUID до первой синхронизации. */
  id: string;
  userId: string;
  fileId: string;
  kind: 'bookmark' | 'highlight' | 'note';
  locator: ReaderLocator;
  color: string;
  excerpt: string;
  body: string;
  version: number;
  createdAt: string;
  updatedAt: string;
  deviceId: string;
  /** Сервер уже знает об аннотации (false — при flush нужен POST). */
  synced: boolean;
  /** Есть локальные изменения, ожидающие отправки. */
  dirty: boolean;
  /** Tombstone: удалено локально, ждёт DELETE (или уже подтверждено). */
  deleted: boolean;
}

export interface NewAnnotationInput {
  fileId: string;
  kind: 'bookmark' | 'highlight' | 'note';
  locator: ReaderLocator;
  color?: string;
  excerpt?: string;
  body?: string;
}

/** UUID без crypto.randomUUID: на http://<nas> контекст не secure, randomUUID недоступен. */
export function newLocalId(): string {
  const bytes = new Uint8Array(16);
  if (globalThis.crypto?.getRandomValues) {
    globalThis.crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i += 1) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

export function docFromServer(raw: reading_Annotation, userId: string, fileId: string): ReaderAnnotationDoc | null {
  const cfi = raw.locator && typeof raw.locator === 'object' ? (raw.locator as ReaderLocator).cfi : undefined;
  if (!raw.id || raw.locator?.type !== 'cfi' || !cfi || !raw.kind) {
    return null;
  }
  return {
    id: raw.id,
    userId,
    fileId,
    kind: raw.kind,
    locator: { type: 'cfi', cfi },
    color: raw.color ?? '',
    excerpt: raw.excerpt ?? '',
    body: raw.body ?? '',
    version: raw.version ?? 1,
    createdAt: raw.createdAt ?? '',
    updatedAt: raw.updatedAt ?? '',
    deviceId: raw.deviceId ?? '',
    synced: true,
    dirty: false,
    deleted: false
  };
}

/**
 * Локальный кэш аннотаций с фоновой досинхронизацией (M2 → M3): создание,
 * правка и удаление мгновенно пишутся в IndexedDB и работают офлайн, а
 * сервер догоняется фоном (debounce/retry + flush по событию online).
 */
@Injectable({ providedIn: 'root' })
export class ReaderAnnotationsStore {
  private readonly authStore = inject(AuthStore);
  private readonly device = inject(DeviceService);
  private readonly reading = inject(ReadingStateService);
  private readonly collection = createLocalCollection<ReaderAnnotationDoc>('readerAnnotations');

  /** Уведомление страницы о завершённом фоновом обмене с сервером. */
  onSynced?: (fileId: string) => void;

  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private flushing = false;
  private flushAgain = false;

  constructor() {
    if (typeof window !== 'undefined') {
      window.addEventListener('online', () => {
        void this.flush();
      });
    }
    inject(DestroyRef).onDestroy(() => {
      if (this.retryTimer !== null) {
        clearTimeout(this.retryTimer);
        this.retryTimer = null;
      }
    });
  }

  private ownerId(): string {
    return this.authStore.user()?.id || 'guest';
  }

  /** Активные локальные аннотации файла (мгновенно, без сети). */
  async listLocal(fileId: string): Promise<ReaderAnnotationDoc[]> {
    if (!this.reading.enabled()) {
      return [];
    }
    await this.collection.ready();
    const docs = await this.collection.find({ userId: this.ownerId(), fileId }, { async: true }).fetch();
    return docs.filter((doc) => !doc.deleted);
  }

  /**
   * Сверяет локальный кэш с сервером: чистые документы обновляются серверными,
   * исчезнувшие на сервере (удалены с другого устройства) убираются; грязные
   * локальные правки не затираются, а уезжают через flush(). При офлайне
   * возвращает локальный список.
   */
  async reconcile(fileId: string): Promise<ReaderAnnotationDoc[]> {
    if (!this.reading.enabled()) {
      return [];
    }
    const userId = this.ownerId();
    const local = await this.listLocal(fileId);
    let serverDocs: ReaderAnnotationDoc[] | null = null;
    try {
      const fetched: ReaderAnnotationDoc[] = [];
      let cursor: string | undefined;
      do {
        const response = await firstValueFrom(this.reading.annotations(fileId, 1, PAGE_SIZE, cursor));
        for (const raw of response.items ?? []) {
          const doc = docFromServer(raw, userId, fileId);
          if (doc) {
            fetched.push(doc);
          }
        }
        cursor = response.hasMore ? response.nextCursor : undefined;
      } while (cursor);
      serverDocs = fetched;
    } catch {
      // Сервер недоступен — работаем на локальном кэше, flush повторит позже.
    }

    if (serverDocs) {
      const serverById = new Map(serverDocs.map((doc) => [doc.id, doc]));
      const localById = new Map(local.map((doc) => [doc.id, doc]));
      for (const [id, snapshot] of localById) {
        if (snapshot.dirty) {
          continue;
        }
        // Пока шёл GET, документ могли изменить локально — грязную правку не затираем.
        const current = await this.collection.findOne({ id }, { async: true });
        if (!current || current.dirty) {
          continue;
        }
        const serverDoc = serverById.get(id);
        if (serverDoc) {
          await this.put(serverDoc);
        } else {
          // Не грязный и отсутствует на сервере — удалён на другом устройстве.
          await this.collection.removeOne({ id });
        }
      }
      for (const serverDoc of serverDocs) {
        if (!localById.has(serverDoc.id)) {
          await this.put(serverDoc);
        }
      }
    }

    void this.flush();
    return this.listLocal(fileId);
  }

  /** Создаёт аннотацию локально и ставит в очередь отправки. */
  async create(input: NewAnnotationInput): Promise<ReaderAnnotationDoc | null> {
    if (!this.reading.enabled()) {
      return null;
    }
    await this.collection.ready();
    const now = new Date().toISOString();
    const doc: ReaderAnnotationDoc = {
      id: newLocalId(),
      userId: this.ownerId(),
      fileId: input.fileId,
      kind: input.kind,
      locator: input.locator,
      color: input.color ?? '',
      excerpt: input.excerpt ?? '',
      body: input.body ?? '',
      version: 0,
      createdAt: now,
      updatedAt: now,
      deviceId: this.device.id,
      synced: false,
      dirty: true,
      deleted: false
    };
    await this.collection.insert(doc);
    void this.flush();
    return doc;
  }

  /** Локальная правка цвета/текста; непустой текст у выделения делает его заметкой. */
  async update(id: string, patch: { color?: string; body?: string }): Promise<ReaderAnnotationDoc | null> {
    if (!this.reading.enabled()) {
      return null;
    }
    await this.collection.ready();
    const doc = await this.collection.findOne({ id }, { async: true });
    if (!doc || doc.deleted) {
      return null;
    }
    const body = patch.body ?? doc.body;
    const next: ReaderAnnotationDoc = {
      ...doc,
      color: patch.color ?? doc.color,
      body,
      kind: doc.kind === 'highlight' && body.trim() ? 'note' : doc.kind,
      updatedAt: new Date().toISOString(),
      dirty: true
    };
    await this.put(next);
    void this.flush();
    return next;
  }

  /** Локальное удаление: tombstone (dirty), физически уйдёт после DELETE на сервере. */
  async remove(id: string): Promise<boolean> {
    if (!this.reading.enabled()) {
      return false;
    }
    await this.collection.ready();
    const doc = await this.collection.findOne({ id }, { async: true });
    if (!doc || doc.deleted) {
      return false;
    }
    await this.put({ ...doc, deleted: true, dirty: true, updatedAt: new Date().toISOString() });
    void this.flush();
    return true;
  }

  /** Дожимает очередь локальных правок на сервер; при сбое планирует retry. */
  async flush(): Promise<void> {
    if (!this.reading.enabled()) {
      return;
    }
    if (this.flushing) {
      this.flushAgain = true;
      return;
    }
    this.flushing = true;
    const userId = this.ownerId();
    const touchedFiles = new Set<string>();
    try {
      await this.collection.ready();
      do {
        this.flushAgain = false;
        const dirty = (await this.collection.find({ userId }, { async: true }).fetch()).filter((doc) => doc.dirty);
        for (const doc of dirty) {
          // Пользователь сменился во время отправки — остаток уйдёт при следующем входе.
          if (this.ownerId() !== userId) {
            return;
          }
          const ok = await this.pushOne(doc);
          if (!ok) {
            this.scheduleRetry();
            return;
          }
          touchedFiles.add(doc.fileId);
        }
      } while (this.flushAgain);
      for (const fileId of touchedFiles) {
        this.onSynced?.(fileId);
      }
    } finally {
      this.flushing = false;
    }
  }

  private async pushOne(doc: ReaderAnnotationDoc): Promise<boolean> {
    if (doc.deleted) {
      if (doc.synced && !(await this.reading.deleteAnnotation(doc.id))) {
        return false;
      }
      // Tombstone оставляем с чистым флагом как задел merge M3 (не показывается).
      await this.put({ ...doc, synced: false, dirty: false });
      return true;
    }

    if (!doc.synced) {
      const created = await this.reading.createAnnotation({
        fileId: doc.fileId,
        kind: doc.kind,
        locator: doc.locator,
        color: doc.color || undefined,
        excerpt: doc.excerpt || undefined,
        body: doc.body || undefined
      });
      const serverDoc = created ? docFromServer(created, doc.userId, doc.fileId) : null;
      if (!serverDoc) {
        return false;
      }
      const fresh = await this.collection.findOne({ id: doc.id }, { async: true });
      await this.collection.removeOne({ id: doc.id });
      if (fresh?.deleted) {
        await this.reading.deleteAnnotation(serverDoc.id);
        return true;
      }
      // Правили, пока летел POST: применяем свежие поля к серверному id.
      const changed = fresh && fresh.updatedAt !== doc.updatedAt;
      await this.put(
        changed
          ? { ...serverDoc, ...fresh, id: serverDoc.id, version: serverDoc.version, dirty: true, synced: true }
          : serverDoc
      );
      return true;
    }

    const updated = await this.reading.updateAnnotation(doc.id, {
      color: doc.color,
      ...(doc.kind === 'note' ? { body: doc.body } : {})
    });
    if (!updated) {
      return false;
    }
    const serverDoc = docFromServer(updated, doc.userId, doc.fileId);
    const fresh = await this.collection.findOne({ id: doc.id }, { async: true });
    if (serverDoc && fresh && fresh.updatedAt === doc.updatedAt) {
      await this.put(serverDoc);
    }
    return true;
  }

  private async put(doc: ReaderAnnotationDoc): Promise<void> {
    const updated = await this.collection.updateOne({ id: doc.id }, { $set: doc });
    if (updated === 0) {
      try {
        await this.collection.insert(doc);
      } catch {
        await this.collection.updateOne({ id: doc.id }, { $set: doc });
      }
    }
  }

  private scheduleRetry(): void {
    if (this.retryTimer !== null) {
      return;
    }
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null;
      void this.flush();
    }, ANNOTATIONS_SYNC_RETRY_MS);
  }
}
