import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import type { reading_Annotation } from '@app/api/generated/models/reading_Annotation';
import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { createLocalCollection } from '@app/services/local-db';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { SyncClock } from '@app/services/sync/sync-clock.service';
import { isReaderLocator } from './reader-locator';
import type { ReaderLocator } from './reader-locator';

const PAGE_SIZE = 200;

/**
 * Локальный документ аннотации (SignalDB + IndexedDB). Поля version/updatedAt/
 * hlc/deviceId/deleted — контракт синхронизации через SyncGateway/outbox:
 * tombstone удаления не стирается до подтверждения сервером, а грязные
 * документы дожимаются после возврата сети.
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
  /** HLC правки (physical:logical:deviceId). */
  hlc?: string;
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

export function docFromServer(
  raw: reading_Annotation,
  userId: string,
  fileId: string,
): ReaderAnnotationDoc | null {
  const locator = raw.locator;
  if (!raw.id || !isReaderLocator(locator) || !raw.kind) {
    return null;
  }
  return {
    id: raw.id,
    userId,
    fileId,
    kind: raw.kind,
    // Локатор opaque: page и будущие типы проходят кэш без потери полей.
    locator,
    color: raw.color ?? '',
    excerpt: raw.excerpt ?? '',
    body: raw.body ?? '',
    version: raw.version ?? 1,
    createdAt: raw.createdAt ?? '',
    updatedAt: raw.updatedAt ?? '',
    ...(raw.hlc ? { hlc: raw.hlc } : {}),
    deviceId: raw.deviceId ?? '',
    synced: true,
    dirty: false,
    deleted: false,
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
  private readonly network = inject(NetworkStatus);
  private readonly sync = inject(SyncGateway);
  private readonly clock = inject(SyncClock);
  private readonly collection = createLocalCollection<ReaderAnnotationDoc>('readerAnnotations');

  /** Уведомление страницы о завершённом фоновом обмене с сервером. */
  onSynced?: (fileId: string) => void;

  private ownerId(): string {
    return this.authStore.user()?.id || 'guest';
  }

  /** Активные локальные аннотации файла (мгновенно, без сети). */
  async listLocal(fileId: string): Promise<ReaderAnnotationDoc[]> {
    if (!this.reading.enabled()) {
      return [];
    }
    await this.collection.ready();
    const docs = await this.collection
      .find({ userId: this.ownerId(), fileId }, { async: true })
      .fetch();
    return docs.filter((doc) => !doc.deleted);
  }

  /**
   * Сверяет локальный кэш с сервером: чистые документы обновляются серверными,
   * исчезнувшие на сервере (удалены с другого устройства) убираются; грязные
   * локальные правки не затираются, а уезжают через flush(). При офлайне
   * возвращает локальный список.
   */
  async reconcile(fileId: string): Promise<ReaderAnnotationDoc[]> {
    if (!this.reading.enabled() || !this.network.online()) {
      return this.listLocal(fileId);
    }
    const userId = this.ownerId();
    const local = await this.listLocal(fileId);
    let serverDocs: ReaderAnnotationDoc[] | null = null;
    try {
      const fetched: ReaderAnnotationDoc[] = [];
      let cursor: string | undefined;
      do {
        const response = await firstValueFrom(
          this.reading.annotations(fileId, 1, PAGE_SIZE, cursor),
        );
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

    // Досылка грязных документов — через SyncGateway (debounce/online).
    return this.listLocal(fileId);
  }

  /** Создаёт аннотацию локально и ставит в очередь отправки. */
  async create(input: NewAnnotationInput): Promise<ReaderAnnotationDoc | null> {
    if (!this.reading.enabled()) {
      return null;
    }
    await this.collection.ready();
    const stamp = this.clock.stamp();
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
      createdAt: stamp.updatedAt,
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
      deviceId: this.device.id,
      synced: false,
      dirty: true,
      deleted: false,
    };
    await this.collection.insert(doc);
    await this.enqueueUpsert(doc);
    void this.flush();
    return doc;
  }

  /** Локальная правка цвета/текста; непустой текст у выделения делает его заметкой. */
  async update(
    id: string,
    patch: { color?: string; body?: string },
  ): Promise<ReaderAnnotationDoc | null> {
    if (!this.reading.enabled()) {
      return null;
    }
    await this.collection.ready();
    const doc = await this.collection.findOne({ id }, { async: true });
    if (!doc || doc.deleted) {
      return null;
    }
    const body = patch.body ?? doc.body;
    const stamp = this.clock.stamp();
    const next: ReaderAnnotationDoc = {
      ...doc,
      color: patch.color ?? doc.color,
      body,
      kind: doc.kind === 'highlight' && body.trim() ? 'note' : doc.kind,
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
      dirty: true,
    };
    await this.put(next);
    await this.enqueueUpsert(next);
    void this.flush();
    return next;
  }

  /**
   * Локальное удаление: tombstone (dirty) уезжает через SyncGateway;
   * ещё не отправленная на сервер аннотация просто удаляется из кэша и outbox.
   */
  async remove(id: string): Promise<boolean> {
    if (!this.reading.enabled()) {
      return false;
    }
    await this.collection.ready();
    const doc = await this.collection.findOne({ id }, { async: true });
    if (!doc || doc.deleted) {
      return false;
    }
    if (!doc.synced) {
      await this.collection.removeOne({ id });
      await this.sync.cancel('annotation', id);
      return true;
    }
    const stamp = this.clock.stamp();
    await this.put({ ...doc, deleted: true, dirty: true, updatedAt: stamp.updatedAt, hlc: stamp.hlc });
    await this.sync.enqueue({
      entityType: 'annotation',
      entityId: id,
      operation: 'delete',
      baseVersion: doc.version,
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
    });
    void this.flush();
    return true;
  }

  /** Дожимает очередь локальных правок через общий SyncGateway. */
  async flush(): Promise<void> {
    if (!this.reading.enabled()) {
      return;
    }
    await this.sync.syncNow();
  }

  private async enqueueUpsert(doc: ReaderAnnotationDoc): Promise<void> {
    await this.sync.enqueue({
      entityType: 'annotation',
      entityId: doc.id,
      operation: 'upsert',
      baseVersion: doc.synced ? doc.version : 0,
      updatedAt: doc.updatedAt,
      ...(doc.hlc ? { hlc: doc.hlc } : {}),
      data: {
        fileId: doc.fileId,
        kind: doc.kind,
        locator: doc.locator,
        color: doc.color,
        excerpt: doc.excerpt,
        body: doc.body,
      },
    });
  }

  private async put(doc: ReaderAnnotationDoc): Promise<void> {
    // DotNotation SignalDB не раскладывает рекурсивный JSON-index локатора;
    // приведение влияет только на типы, runtime-$set остаётся полной заменой полей.
    const updated = await this.collection.updateOne(
      { id: doc.id },
      { $set: doc as Record<string, any> },
    );
    if (updated === 0) {
      try {
        await this.collection.insert(doc);
      } catch {
        await this.collection.updateOne({ id: doc.id }, { $set: doc as Record<string, any> });
      }
    }
  }
}
