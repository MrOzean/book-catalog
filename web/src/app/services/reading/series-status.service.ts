import { DestroyRef, Injectable, computed, effect, inject, signal } from '@angular/core';

import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { createLocalCollection } from '@app/services/local-db';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SyncClock } from '@app/services/sync/sync-clock.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';

export type SeriesStatusValue = 'want' | 'reading' | 'done';

/** Локальная копия явного статуса чтения комиксной серии. */
export interface SeriesStatusDoc {
  /** `${userId}:${seriesId}` — локальный ключ; в sync entityId уходит seriesId. */
  id: string;
  userId: string;
  /** UUID серии (comic_series.id) — entityId синхронизации. */
  seriesId: string;
  status: SeriesStatusValue;
  updatedAt: string;
  hlc?: string;
  deviceId: string;
  /** Локальный снимок названия для офлайн-подписи (не входит в push data). */
  seriesName?: string;
  dirty?: boolean;
}

const APPLY_RELOAD_DEBOUNCE_MS = 60;

function isSeriesStatusValue(value: unknown): value is SeriesStatusValue {
  return value === 'want' || value === 'reading' || value === 'done';
}

/**
 * Локальные статусы комиксных серий: мгновенный снимок в signal + SignalDB,
 * синхронизация через outbox SyncGateway (сущность seriesStatus).
 */
@Injectable({ providedIn: 'root' })
export class SeriesStatusStore {
  private readonly authStore = inject(AuthStore);
  private readonly reading = inject(ReadingStateService);
  private readonly device = inject(DeviceService);
  private readonly clock = inject(SyncClock);
  private readonly network = inject(NetworkStatus);
  private readonly sync = inject(SyncGateway);
  private readonly collection = createLocalCollection<SeriesStatusDoc>('seriesStatuses');

  readonly enabled = this.reading.enabled;
  private readonly docsSignal = signal<SeriesStatusDoc[]>([]);
  readonly bySeriesId = computed<ReadonlyMap<string, SeriesStatusDoc>>(
    () => new Map(this.docsSignal().map((doc) => [doc.seriesId, doc])),
  );

  private reloadTimer: ReturnType<typeof setTimeout> | null = null;
  private reloadSeq = 0;

  constructor() {
    effect(() => {
      const userId = this.enabled() ? (this.authStore.user()?.id ?? '') : '';
      if (!userId) {
        this.reloadSeq += 1;
        this.docsSignal.set([]);
        return;
      }
      this.scheduleReload(0);
    });

    const unsubscribe = this.sync.onDidApply((event) => {
      if (event.entityType !== 'seriesStatus') return;
      if (event.userId !== this.authStore.user()?.id) return;
      this.scheduleReload(APPLY_RELOAD_DEBOUNCE_MS);
    });
    inject(DestroyRef).onDestroy(() => {
      if (this.reloadTimer !== null) {
        clearTimeout(this.reloadTimer);
        this.reloadTimer = null;
      }
      this.reloadSeq += 1;
      unsubscribe();
    });
  }

  private scheduleReload(delay: number): void {
    if (this.reloadTimer !== null) {
      clearTimeout(this.reloadTimer);
    }
    this.reloadTimer = setTimeout(() => {
      this.reloadTimer = null;
      void this.reload();
    }, delay);
  }

  private async reload(): Promise<void> {
    const seq = ++this.reloadSeq;
    const userId = this.enabled() ? (this.authStore.user()?.id ?? '') : '';
    if (!userId) {
      this.docsSignal.set([]);
      return;
    }
    await this.collection.ready();
    const docs = await this.collection.find({ userId }, { async: true }).fetch();
    if (seq !== this.reloadSeq || !this.enabled() || this.authStore.user()?.id !== userId) {
      return;
    }
    this.docsSignal.set(docs);
  }

  statusOf(seriesId: string): SeriesStatusValue | 'none' {
    return this.bySeriesId().get(seriesId)?.status ?? 'none';
  }

  async listByStatus(status: SeriesStatusValue): Promise<SeriesStatusDoc[]> {
    const userId = this.enabled() ? (this.authStore.user()?.id ?? '') : '';
    if (!userId) return [];
    await this.collection.ready();
    const docs = await this.collection.find({ userId, status }, { async: true }).fetch();
    return docs.slice().sort((a, b) => b.updatedAt.localeCompare(a.updatedAt) || a.id.localeCompare(b.id));
  }

  async setStatus(
    seriesId: string,
    status: SeriesStatusValue | 'none',
    seriesName?: string,
  ): Promise<void> {
    const userId = this.authStore.user()?.id ?? '';
    if (!seriesId || !this.enabled() || !userId) return;

    await this.collection.ready();
    const id = `${userId}:${seriesId}`;
    const existing = await this.collection.findOne({ id }, { async: true });
    const stamp = this.clock.stamp();

    // Инвалидация in-flight чтения, чтобы оно не затёрло оптимистичный сигнал.
    this.reloadSeq += 1;
    if (status === 'none') {
      await this.collection.removeOne({ id });
      this.docsSignal.update((docs) => docs.filter((doc) => doc.id !== id));
      await this.sync.enqueue({
        entityType: 'seriesStatus',
        entityId: seriesId,
        operation: 'delete',
        updatedAt: stamp.updatedAt,
        hlc: stamp.hlc,
      });
    } else if (isSeriesStatusValue(status)) {
      const resolvedName = seriesName ?? existing?.seriesName;
      const doc: SeriesStatusDoc = {
        id,
        userId,
        seriesId,
        status,
        updatedAt: stamp.updatedAt,
        hlc: stamp.hlc,
        deviceId: this.device.id,
        ...(resolvedName ? { seriesName: resolvedName } : {}),
        dirty: true,
      };
      await this.putDoc(doc);
      this.docsSignal.update((docs) => {
        const index = docs.findIndex((item) => item.id === id);
        if (index < 0) return [...docs, doc];
        const next = docs.slice();
        next[index] = doc;
        return next;
      });
      await this.sync.enqueue({
        entityType: 'seriesStatus',
        entityId: seriesId,
        operation: 'upsert',
        updatedAt: stamp.updatedAt,
        hlc: stamp.hlc,
        data: { status },
      });
    }

    if (this.network.online()) {
      try {
        await this.sync.syncNow();
      } catch {
        // Операция остаётся в outbox — SyncGateway повторит доставку.
      }
    }
  }

  private async putDoc(doc: SeriesStatusDoc): Promise<void> {
    const updated = await this.collection.updateOne({ id: doc.id }, { $set: doc });
    if (updated === 0) {
      try {
        await this.collection.insert(doc);
      } catch {
        await this.collection.updateOne({ id: doc.id }, { $set: doc });
      }
    }
  }
}
