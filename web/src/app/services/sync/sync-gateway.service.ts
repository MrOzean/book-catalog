import { DestroyRef, Injectable, effect, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { SyncService } from '@app/api/generated/services/SyncService';
import type { syncer_Entry } from '@app/api/generated/models/syncer_Entry';
import type { syncer_PushOperation } from '@app/api/generated/models/syncer_PushOperation';
import type { reading_Annotation } from '@app/api/generated/models/reading_Annotation';
import type { reading_Progress } from '@app/api/generated/models/reading_Progress';
import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { createLocalCollection } from '@app/services/local-db';
import { NetworkStatus } from '@app/services/network-status.service';
import { cfiFromLocator, isReaderLocator } from '@app/services/reading/reader-locator';
import type { PositionDoc } from '@app/services/reading/reader-position';
import type { ReaderAnnotationDoc } from '@app/services/reading/reader-annotations';
import { EnqueueInput, OutboxDoc, SyncApplyEvent, SyncMetadataDoc, newSyncId } from './sync-types';

/** Пауза перед отправкой накопленных операций (листание/серия правок схлопывается). */
export const SYNC_PUSH_DEBOUNCE_MS = 1_500;
/** Повтор после сетевого сбоя или 5xx. */
export const SYNC_RETRY_MS = 10_000;
/** Страховочный опрос, пока realtime (SSE) не подключён. */
export const SYNC_POLL_INTERVAL_MS = 60_000;
const PUSH_BATCH_SIZE = 100;
const PULL_PAGE_SIZE = 200;

interface SettingsDoc {
  id: string;
  data: Record<string, unknown>;
  dirty: boolean;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function timeMs(value: unknown): number {
  const parsed = typeof value === 'string' ? Date.parse(value) : NaN;
  return Number.isNaN(parsed) ? 0 : parsed;
}

function settingsUpdatedAt(data: Record<string, unknown> | undefined): string {
  const value = data?.['_updatedAt'];
  return typeof value === 'string' ? value : '';
}

/**
 * Единый клиентский шлюз синхронизации личных данных (M3):
 * локальные сервисы мгновенно пишут в свои коллекции и ставят операцию в
 * outbox (IndexedDB), а SyncGateway выполняет цикл push → pull:
 * - push идемпотентен по operationId, коалесцирует повторные правки сущности;
 * - pull идёт по монотонному курсору серверного журнала (не по часам клиента);
 * - realtime/online/visibility лишь будят pull — потерянное уведомление не
 *   приводит к потере изменений;
 * - reset (после restore серверной БД) сбрасывает чистые кэши для ресинхронизации.
 */
@Injectable({ providedIn: 'root' })
export class SyncGateway {
  private readonly api = inject(SyncService);
  private readonly authStore = inject(AuthStore);
  private readonly device = inject(DeviceService);
  private readonly network = inject(NetworkStatus);

  private readonly outbox = createLocalCollection<OutboxDoc>('syncOutbox');
  private readonly metadata = createLocalCollection<SyncMetadataDoc>('syncMetadata');
  private readonly positions = createLocalCollection<PositionDoc>('readerPositions');
  private readonly annotations = createLocalCollection<ReaderAnnotationDoc>('readerAnnotations');
  private readonly settings = createLocalCollection<SettingsDoc>('settings');

  /** Число операций в outbox текущего пользователя (для индикатора в профиле). */
  readonly pendingCount = signal(0);
  /** Метка последнего успешного цикла синхронизации. */
  readonly lastSyncedAt = signal<number | null>(null);
  private readonly applyListeners = new Set<(event: SyncApplyEvent) => void>();

  private activeUserId: string | null = null;
  private pushTimer: ReturnType<typeof setTimeout> | null = null;
  private retryTimer: ReturnType<typeof setTimeout> | null = null;
  private pollTimer: ReturnType<typeof setTimeout> | null = null;
  private eventSource: EventSource | null = null;
  private syncing = false;
  private syncAgain = false;

  constructor() {
    // Смена пользователя (login/logout) — останавливаем старый цикл: его
    // операции остаются в IndexedDB под прежним userId и не смешиваются.
    effect(() => {
      const userId =
        this.authStore.state() === 'authenticated' ? (this.authStore.user()?.id ?? null) : null;
      if (userId !== this.activeUserId) {
        this.activeUserId = userId;
        this.clearTimers();
        this.closeEventStream();
        this.pendingCount.set(0);
        if (userId) {
          void this.refreshPendingCount(userId);
          this.openEventStream();
        }
      }
    });

    if (typeof window !== 'undefined') {
      window.addEventListener('online', () => {
        void this.syncNow();
      });
    }
    if (typeof document !== 'undefined') {
      document.addEventListener('visibilitychange', () => {
        if (document.visibilityState === 'visible') {
          void this.syncNow();
        }
      });
    }
    inject(DestroyRef).onDestroy(() => this.clearTimers());
  }

  private canSync(): boolean {
    return this.authStore.state() === 'authenticated' && !!this.authStore.user()?.id;
  }

  private currentUserId(): string {
    return this.canSync() ? (this.authStore.user()?.id ?? '') : '';
  }

  /** Подписка на применение серверных изменений к локальному кэшу. */
  onDidApply(listener: (event: SyncApplyEvent) => void): () => void {
    this.applyListeners.add(listener);
    return () => this.applyListeners.delete(listener);
  }

  /** Первичный запуск после восстановления сессии (App). */
  async start(): Promise<void> {
    await this.syncNow();
    this.schedulePoll();
  }

  /** Сброс при logout: локальные per-user данные остаются на устройстве. */
  reset(): void {
    this.activeUserId = null;
    this.clearTimers();
    this.closeEventStream();
    this.pendingCount.set(0);
  }

  /**
   * SSE — только ускоритель pull: события ready/change будят syncNow(),
   * который дочитывает журнал от курсора. Потерянное событие (обрыв сети,
   * спящая вкладка) наверстывается автоматическим reconnect EventSource
   * (ready на новом соединении сверит cursor) и страховочным poll.
   */
  private openEventStream(): void {
    if (typeof EventSource === 'undefined' || this.eventSource || !this.currentUserId()) {
      return;
    }
    const source = new EventSource('/api/v1/sync/events');
    source.addEventListener('ready', () => {
      void this.syncNow();
    });
    source.addEventListener('change', () => {
      void this.syncNow();
    });
    this.eventSource = source;
  }

  private closeEventStream(): void {
    this.eventSource?.close();
    this.eventSource = null;
  }

  /**
   * Ставит операцию в outbox. Повторная правка той же сущности заменяет
   * отложенную операцию (с новым operationId — старая могла уже уйти на
   * сервер, и серверная идемпотентность отклонила бы изменённое тело).
   */
  async enqueue(input: EnqueueInput): Promise<void> {
    const userId = this.currentUserId();
    if (!userId) {
      return;
    }
    await this.outbox.ready();
    if (this.currentUserId() !== userId) {
      return;
    }
    const now = new Date().toISOString();
    const doc: OutboxDoc = {
      id: `${userId}:${input.entityType}:${input.entityId}`,
      operationId: newSyncId(),
      userId,
      entityType: input.entityType,
      entityId: input.entityId,
      operation: input.operation,
      baseVersion: input.baseVersion ?? 0,
      updatedAt: input.updatedAt,
      deviceId: this.device.id,
      ...(input.data !== undefined ? { data: input.data } : {}),
      createdAt: now,
    };
    await this.putOutbox(doc);
    await this.refreshPendingCount(userId);
    this.schedulePush(SYNC_PUSH_DEBOUNCE_MS);
  }

  /** Отменяет отложенную операцию (например, удаление ещё не отправленной аннотации). */
  async cancel(entityType: EnqueueInput['entityType'], entityId: string): Promise<void> {
    const userId = this.currentUserId();
    if (!userId) {
      return;
    }
    await this.outbox.removeOne({ id: `${userId}:${entityType}:${entityId}` }).catch(() => 0);
    await this.refreshPendingCount(userId);
  }

  /** Немедленный цикл push → pull (online, возврат во вкладку, закрытие читалки). */
  async syncNow(): Promise<void> {
    if (!this.canSync() || !this.network.online()) {
      return;
    }
    if (this.syncing) {
      this.syncAgain = true;
      return;
    }
    const userId = this.currentUserId();
    if (!userId) {
      return;
    }
    this.syncing = true;
    try {
      do {
        this.syncAgain = false;
        if (!(await this.pushPending(userId))) {
          this.scheduleRetry();
          return;
        }
        if (!(await this.pullChanges(userId))) {
          this.scheduleRetry();
          return;
        }
        if (this.retryTimer !== null) {
          clearTimeout(this.retryTimer);
          this.retryTimer = null;
        }
        if (this.currentUserId() === userId) {
          this.lastSyncedAt.set(Date.now());
          await this.refreshPendingCount(userId);
        }
      } while (this.syncAgain && this.currentUserId() === userId);
    } finally {
      this.syncing = false;
    }
  }

  private schedulePush(delay: number): void {
    if (this.pushTimer !== null) {
      clearTimeout(this.pushTimer);
    }
    this.pushTimer = setTimeout(() => {
      this.pushTimer = null;
      void this.syncNow();
    }, delay);
  }

  private scheduleRetry(): void {
    if (this.retryTimer !== null || !this.canSync()) {
      return;
    }
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null;
      void this.syncNow();
    }, SYNC_RETRY_MS);
  }

  private schedulePoll(): void {
    if (this.pollTimer !== null) {
      return;
    }
    this.pollTimer = setTimeout(() => {
      this.pollTimer = null;
      void this.syncNow().finally(() => this.schedulePoll());
    }, SYNC_POLL_INTERVAL_MS);
  }

  private clearTimers(): void {
    if (this.pushTimer !== null) {
      clearTimeout(this.pushTimer);
      this.pushTimer = null;
    }
    if (this.retryTimer !== null) {
      clearTimeout(this.retryTimer);
      this.retryTimer = null;
    }
    if (this.pollTimer !== null) {
      clearTimeout(this.pollTimer);
      this.pollTimer = null;
    }
  }

  /** Возвращает false при сетевом сбое (операции остаются в outbox). */
  private async pushPending(userId: string): Promise<boolean> {
    await this.outbox.ready();
    const all = (await this.outbox.find({ userId }, { async: true }).fetch()).sort((a, b) =>
      a.createdAt.localeCompare(b.createdAt),
    );
    if (all.length === 0) {
      return true;
    }
    const batchDocs = all.slice(0, PUSH_BATCH_SIZE);
    const operations: syncer_PushOperation[] = batchDocs.map((doc) => ({
      operationId: doc.operationId,
      entityType: doc.entityType,
      entityId: doc.entityId,
      operation: doc.operation,
      baseVersion: doc.baseVersion,
      updatedAt: doc.updatedAt,
      deviceId: doc.deviceId,
      ...(doc.data !== undefined ? { data: doc.data } : {}),
    }));

    let results;
    try {
      const response = await firstValueFrom(
        this.api.postApiV1SyncPush({
          batch: {
            batchId: newSyncId(),
            deviceId: this.device.id,
            operations,
          },
        }),
      );
      results = response.results ?? [];
    } catch {
      return false;
    }

    if (this.currentUserId() !== userId) {
      return false;
    }
    for (const doc of batchDocs) {
      const result = results.find((item) => item.operationId === doc.operationId);
      if (!result) {
        continue;
      }
      // Пока запрос летел, сущность могли изменить повторно: свежую операцию
      // из outbox не удаляем и её локальное состояние старым ответом не затираем.
      const fresh = await this.outbox.findOne({ id: doc.id }, { async: true });
      if (!fresh || fresh.operationId !== doc.operationId) {
        continue;
      }
      await this.outbox.removeOne({ id: doc.id });
      if (result.status === 'applied' || result.status === 'conflict') {
        if (result.entity !== undefined && result.entity !== null) {
          await this.applyServerEntity(userId, doc.entityType, doc.entityId, result.entity);
        }
      } else if (result.status === 'rejected') {
        console.warn(
          'sync: операция отклонена сервером',
          doc.entityType,
          doc.entityId,
          result.error,
        );
      }
      this.notifyApplied(userId, doc.entityType, doc.entityId, doc.operation);
    }
    await this.refreshPendingCount(userId);
    // Если операций было больше размера батча — продолжаем в этом же цикле.
    if (all.length > batchDocs.length) {
      this.syncAgain = true;
    }
    return true;
  }

  private async pullChanges(userId: string): Promise<boolean> {
    await this.metadata.ready();
    let meta = await this.metadata.findOne({ id: userId }, { async: true });
    let cursor = meta?.cursor ?? 0;

    try {
      for (;;) {
        const response = await firstValueFrom(
          this.api.getApiV1SyncPull({ cursor, limit: PULL_PAGE_SIZE }),
        );
        if (this.currentUserId() !== userId) {
          return false;
        }
        if (response.reset) {
          await this.resetCleanCaches(userId);
        }
        for (const entry of response.changes ?? []) {
          await this.applyEntry(userId, entry);
        }
        const nextCursor = response.nextCursor ?? cursor;
        await this.putMetadata({ id: userId, cursor: nextCursor });
        cursor = nextCursor;
        if (!response.hasMore) {
          break;
        }
      }
      return true;
    } catch {
      return false;
    }
  }

  /** После restore серверной БД: убираем чистые копии, dirty-правки сохраняем. */
  private async resetCleanCaches(userId: string): Promise<void> {
    for (const doc of await this.positions.find({ userId }, { async: true }).fetch()) {
      if (!doc.dirty) {
        await this.positions.removeOne({ id: doc.id });
      }
    }
    for (const doc of await this.annotations.find({ userId }, { async: true }).fetch()) {
      if (!doc.dirty) {
        await this.annotations.removeOne({ id: doc.id });
      }
    }
    const settingsDoc = await this.settings.findOne({ id: userId }, { async: true });
    if (settingsDoc && !settingsDoc.dirty) {
      await this.settings.removeOne({ id: userId });
    }
  }

  private async applyEntry(userId: string, entry: syncer_Entry): Promise<void> {
    const entityType = entry.entityType;
    const entityId = entry.entityId;
    if (!entityType || !entityId) {
      return;
    }
    const pending = await this.outbox.findOne(
      { id: `${userId}:${entityType}:${entityId}` },
      { async: true },
    );

    if (entityType === 'progress') {
      if (entry.operation === 'delete') {
        if (!pending) {
          await this.positions.removeOne({ id: `${userId}:${entityId}` });
          this.notifyApplied(userId, entityType, entityId, 'delete');
        }
        return;
      }
      const progress = entry.payload as reading_Progress;
      // Неотправленная локальная правка не старше входящей — она сама сейчас уедет.
      if (pending && timeMs(pending.updatedAt) >= timeMs(progress?.updatedAt)) {
        return;
      }
      await this.applyServerEntity(userId, entityType, entityId, progress);
      this.notifyApplied(userId, entityType, entityId, 'upsert');
      return;
    }

    if (entityType === 'annotation') {
      if (entry.operation === 'delete') {
        const local = await this.annotations.findOne({ id: entityId }, { async: true });
        if (local && (!local.dirty || pending?.operation === 'delete')) {
          await this.annotations.removeOne({ id: entityId });
          if (pending?.operation === 'delete') {
            await this.outbox.removeOne({ id: pending.id });
          }
          this.notifyApplied(userId, entityType, entityId, 'delete');
        } else if (local?.dirty && pending?.operation === 'upsert') {
          // Серверное удаление новее нашей отложенной правки (tombstone-гард).
          const deletedAt = timeMs(
            isRecord(entry.payload) ? entry.payload['deletedAt'] : undefined,
          );
          if (deletedAt >= timeMs(local.updatedAt)) {
            await this.annotations.removeOne({ id: entityId });
            await this.outbox.removeOne({ id: pending.id });
            this.notifyApplied(userId, entityType, entityId, 'delete');
          }
        }
        return;
      }
      const annotation = entry.payload as reading_Annotation;
      if (pending && timeMs(pending.updatedAt) >= timeMs(annotation?.updatedAt)) {
        return;
      }
      await this.applyServerEntity(userId, entityType, entityId, annotation);
      this.notifyApplied(userId, entityType, entityId, 'upsert');
      return;
    }

    if (entityType === 'settings') {
      const payload = isRecord(entry.payload) ? entry.payload : {};
      const serverSettings = isRecord(payload['settings']) ? payload['settings'] : {};
      const local = await this.settings.findOne({ id: userId }, { async: true });
      if (
        local?.dirty &&
        timeMs(settingsUpdatedAt(local.data)) >= timeMs(settingsUpdatedAt(serverSettings))
      ) {
        return;
      }
      await this.putSettings({ id: userId, data: serverSettings, dirty: false });
      for (const listener of this.applyListeners) {
        listener({ userId, entityType, entityId, operation: 'upsert', data: serverSettings });
      }
    }
  }

  /** Применяет эффективную серверную сущность (из pull или ack/conflict push). */
  private async applyServerEntity(
    userId: string,
    entityType: OutboxDoc['entityType'],
    entityId: string,
    raw: unknown,
  ): Promise<void> {
    if (entityType === 'progress') {
      const progress = raw as reading_Progress;
      const locator = progress?.locator;
      if (!isReaderLocator(locator) || !progress.updatedAt) {
        return;
      }
      const cfi = cfiFromLocator(locator);
      await this.putPosition({
        id: `${userId}:${entityId}`,
        userId,
        fileId: entityId,
        locator,
        ...(cfi ? { cfi } : {}),
        fraction: progress.fraction ?? 0,
        updatedAt: progress.updatedAt,
        deviceId: progress.deviceId ?? '',
        dirty: false,
      });
      return;
    }

    if (entityType === 'annotation') {
      if (isRecord(raw) && raw['deleted'] === true) {
        await this.annotations.removeOne({ id: entityId });
        return;
      }
      const annotation = raw as reading_Annotation;
      const locator = annotation?.locator;
      if (!isReaderLocator(locator) || !annotation.kind || !annotation.updatedAt) {
        return;
      }
      const existing = await this.annotations.findOne({ id: entityId }, { async: true });
      await this.putAnnotation({
        id: entityId,
        userId,
        fileId: annotation.fileId ?? existing?.fileId ?? '',
        kind: annotation.kind,
        // Не сужаем серверный локатор до CFI: page/unknown проходят без потерь.
        locator,
        color: annotation.color ?? '',
        excerpt: annotation.excerpt ?? '',
        body: annotation.body ?? '',
        version: annotation.version ?? 1,
        createdAt: annotation.createdAt ?? existing?.createdAt ?? annotation.updatedAt,
        updatedAt: annotation.updatedAt,
        deviceId: annotation.deviceId ?? '',
        synced: true,
        dirty: false,
        deleted: false,
      });
      return;
    }

    if (entityType === 'settings' && isRecord(raw)) {
      await this.putSettings({ id: userId, data: raw, dirty: false });
      for (const listener of this.applyListeners) {
        listener({ userId, entityType, entityId, operation: 'upsert', data: raw });
      }
    }
  }

  private notifyApplied(
    userId: string,
    entityType: OutboxDoc['entityType'],
    entityId: string,
    operation: OutboxDoc['operation'],
  ): void {
    for (const listener of this.applyListeners) {
      listener({ userId, entityType, entityId, operation });
    }
  }

  private async refreshPendingCount(userId: string): Promise<void> {
    if (this.currentUserId() !== userId) {
      return;
    }
    await this.outbox.ready();
    const count = await this.outbox.find({ userId }, { async: true }).count();
    if (this.currentUserId() === userId) {
      this.pendingCount.set(count);
    }
  }

  private async putOutbox(doc: OutboxDoc): Promise<void> {
    const updated = await this.outbox.updateOne({ id: doc.id }, { $set: doc });
    if (updated === 0) {
      try {
        await this.outbox.insert(doc);
      } catch {
        await this.outbox.updateOne({ id: doc.id }, { $set: doc });
      }
    }
  }

  private async putMetadata(doc: SyncMetadataDoc): Promise<void> {
    const updated = await this.metadata.updateOne({ id: doc.id }, { $set: doc });
    if (updated === 0) {
      try {
        await this.metadata.insert(doc);
      } catch {
        await this.metadata.updateOne({ id: doc.id }, { $set: doc });
      }
    }
  }

  private async putPosition(doc: PositionDoc): Promise<void> {
    // При смене типа позиции legacy-CFI прежнего движка не должно остаться.
    const modifier = cfiFromLocator(doc.locator)
      ? { $set: doc }
      : { $set: doc, $unset: { cfi: true } };
    const updated = await this.positions.updateOne({ id: doc.id }, modifier);
    if (updated === 0) {
      try {
        await this.positions.insert(doc);
      } catch {
        await this.positions.updateOne({ id: doc.id }, modifier);
      }
    }
  }

  private async putAnnotation(doc: ReaderAnnotationDoc): Promise<void> {
    const updated = await this.annotations.updateOne(
      { id: doc.id },
      { $set: doc as Record<string, any> },
    );
    if (updated === 0) {
      try {
        await this.annotations.insert(doc);
      } catch {
        await this.annotations.updateOne({ id: doc.id }, { $set: doc as Record<string, any> });
      }
    }
  }

  private async putSettings(doc: SettingsDoc): Promise<void> {
    const patch = { data: doc.data, dirty: doc.dirty };
    const updated = await this.settings.updateOne({ id: doc.id }, { $set: patch });
    if (updated === 0) {
      try {
        await this.settings.insert(doc);
      } catch {
        await this.settings.updateOne({ id: doc.id }, { $set: patch });
      }
    }
  }
}
