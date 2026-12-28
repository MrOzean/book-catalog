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
import { compareHlc, SyncClock } from '@app/services/sync/sync-clock.service';
import { cfiFromLocator, isReaderLocator } from '@app/services/reading/reader-locator';
import type { PositionDoc } from '@app/services/reading/reader-position';
import type { ReaderAnnotationDoc } from '@app/services/reading/reader-annotations';
import { canonicalShelfItemId } from '@app/services/reading/shelf-item-id';
import type { ShelfDoc, ShelfItemDoc, SmartListDoc } from '@app/services/reading/shelves.service';
import type { SeriesStatusDoc, SeriesStatusValue } from '@app/services/reading/series-status.service';
import type { SmartListRule } from '@app/services/reading/smart-list-rule';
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

function settingsHlc(data: Record<string, unknown> | undefined): string | undefined {
  const value = data?.['_hlc'];
  return typeof value === 'string' && value ? value : undefined;
}

function payloadHlc(value: unknown): string | undefined {
  if (isRecord(value) && typeof value['hlc'] === 'string' && value['hlc']) {
    return value['hlc'];
  }
  return undefined;
}

/** Сравнение HLC с fallback на updatedAt для старых записей. */
function compareEntityClock(
  leftHlc: string | undefined,
  leftUpdatedAt: string | undefined,
  rightHlc: string | undefined,
  rightUpdatedAt: string | undefined,
): number {
  const hlcOrder = compareHlc(leftHlc, rightHlc);
  if (hlcOrder !== null) {
    return hlcOrder;
  }
  const leftTime = timeMs(leftUpdatedAt);
  const rightTime = timeMs(rightUpdatedAt);
  return leftTime < rightTime ? -1 : leftTime > rightTime ? 1 : 0;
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
  private readonly clock = inject(SyncClock);

  private readonly outbox = createLocalCollection<OutboxDoc>('syncOutbox');
  private readonly metadata = createLocalCollection<SyncMetadataDoc>('syncMetadata');
  private readonly positions = createLocalCollection<PositionDoc>('readerPositions');
  private readonly annotations = createLocalCollection<ReaderAnnotationDoc>('readerAnnotations');
  private readonly settings = createLocalCollection<SettingsDoc>('settings');
  private readonly shelves = createLocalCollection<ShelfDoc>('shelves');
  private readonly shelfItems = createLocalCollection<ShelfItemDoc>('shelfItems');
  private readonly smartLists = createLocalCollection<SmartListDoc>('smartLists');
  private readonly seriesStatuses = createLocalCollection<SeriesStatusDoc>('seriesStatuses');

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
  private syncingEpoch = -1;
  private syncAgain = false;
  /** Поколение сессии: старые in-flight ответы не применяются после logout/смены пользователя. */
  private epoch = 0;
  private legacyShelfItemMigration: Promise<void> | null = null;

  constructor() {
    // Смена пользователя (login/logout) — останавливаем старый цикл: его
    // операции остаются в IndexedDB под прежним userId и не смешиваются.
    effect(() => {
      const userId =
        this.authStore.state() === 'authenticated' ? (this.authStore.user()?.id ?? null) : null;
      if (userId !== this.activeUserId) {
        // Первичный вход (null → user) не отменяет цикл: до аутентификации
        // синхронизация не запускалась. Смена/выход пользователя — новая эпоха.
        if (this.activeUserId !== null) {
          this.epoch += 1;
        }
        this.activeUserId = userId;
        this.clearTimers();
        this.closeEventStream();
        this.syncing = false;
        this.syncingEpoch = -1;
        this.syncAgain = false;
        this.pendingCount.set(0);
        this.lastSyncedAt.set(null);
        if (userId) {
          void this.migrateLegacyShelfItemIds();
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
    await this.migrateLegacyShelfItemIds();
    await this.syncNow();
    this.schedulePoll();
  }

  /**
   * Чинит локальные документы элементов полок и операции outbox, созданные
   * старым uuidV5 с 44-символьным entityId: иначе сервер отклоняет весь
   * push-батч как невалидный JSON (invalid UUID length: 44).
   */
  async migrateLegacyShelfItemIds(): Promise<void> {
    if (!this.legacyShelfItemMigration) {
      this.legacyShelfItemMigration = this.runLegacyShelfItemMigration().catch(() => {
        this.legacyShelfItemMigration = null;
      });
    }
    await this.legacyShelfItemMigration;
  }

  private async runLegacyShelfItemMigration(): Promise<void> {
    await this.shelfItems.ready();
    await this.outbox.ready();
    const items = await this.shelfItems.find(undefined, { async: true }).fetch();
    for (const doc of items) {
      const id = canonicalShelfItemId(doc.id);
      if (id === doc.id) {
        continue;
      }
      const existing = await this.shelfItems.findOne({ id }, { async: true });
      if (
        !existing ||
        compareEntityClock(doc.hlc, doc.updatedAt, existing.hlc, existing.updatedAt) > 0
      ) {
        await this.putShelfItem({ ...doc, id });
      }
      await this.shelfItems.removeOne({ id: doc.id });
    }
    const operations = await this.outbox.find({ entityType: 'shelfItem' }, { async: true }).fetch();
    for (const doc of operations) {
      const entityId = canonicalShelfItemId(doc.entityId);
      if (entityId === doc.entityId) {
        continue;
      }
      const id = `${doc.userId}:shelfItem:${entityId}`;
      const existing = await this.outbox.findOne({ id }, { async: true });
      if (
        !existing ||
        compareEntityClock(doc.hlc, doc.updatedAt, existing.hlc, existing.updatedAt) > 0
      ) {
        await this.putOutbox({ ...doc, id, entityId });
      }
      await this.outbox.removeOne({ id: doc.id });
    }
  }

  /** Сброс при logout: локальные per-user данные остаются под своим userId. */
  reset(): void {
    this.epoch += 1;
    this.activeUserId = null;
    this.clearTimers();
    this.closeEventStream();
    this.syncing = false;
    this.syncingEpoch = -1;
    this.syncAgain = false;
    this.pendingCount.set(0);
    this.lastSyncedAt.set(null);
  }

  /**
   * Best-effort дожим outbox перед logout, пока сессия ещё валидна.
   * При офлайне/таймауте операции остаются в IndexedDB и уедут после входа.
   */
  async flushBeforeLogout(timeoutMs = 2_000): Promise<void> {
    if (!this.canSync() || !this.network.online()) {
      return;
    }
    await Promise.race([
      this.syncNow().catch(() => undefined),
      new Promise<void>((resolve) => setTimeout(resolve, timeoutMs)),
    ]);
  }

  private isCurrentSession(userId: string, epoch: number): boolean {
    return this.epoch === epoch && this.currentUserId() === userId;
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
    const wake = (event?: MessageEvent): void => {
      try {
        const data = JSON.parse(String(event?.data ?? '{}')) as { serverHlc?: string };
        if (data.serverHlc) {
          this.clock.observeHlc(data.serverHlc, undefined);
        }
      } catch {
        // Некорректный payload события не должен блокировать pull.
      }
      void this.syncNow();
    };
    source.addEventListener('ready', wake as EventListener);
    source.addEventListener('change', wake as EventListener);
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
    await this.migrateLegacyShelfItemIds();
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
      ...(input.hlc ? { hlc: input.hlc } : {}),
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
    const userId = this.currentUserId();
    if (!userId) {
      return;
    }
    const epoch = this.epoch;
    if (this.syncing) {
      if (this.syncingEpoch === epoch) {
        this.syncAgain = true;
      }
      return;
    }
    this.syncing = true;
    this.syncingEpoch = epoch;
    try {
      do {
        this.syncAgain = false;
        if (!(await this.pushPending(userId, epoch))) {
          if (this.isCurrentSession(userId, epoch)) {
            this.scheduleRetry();
          }
          return;
        }
        if (!(await this.pullChanges(userId, epoch))) {
          if (this.isCurrentSession(userId, epoch)) {
            this.scheduleRetry();
          }
          return;
        }
        if (!this.isCurrentSession(userId, epoch)) {
          return;
        }
        if (this.retryTimer !== null) {
          clearTimeout(this.retryTimer);
          this.retryTimer = null;
        }
        this.lastSyncedAt.set(Date.now());
        await this.refreshPendingCount(userId);
      } while (this.syncAgain && this.isCurrentSession(userId, epoch));
    } finally {
      if (this.syncingEpoch === epoch) {
        this.syncing = false;
        this.syncingEpoch = -1;
      }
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
  private async pushPending(userId: string, epoch: number): Promise<boolean> {
    await this.migrateLegacyShelfItemIds();
    await this.outbox.ready();
    if (!this.isCurrentSession(userId, epoch)) {
      return false;
    }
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
      ...(doc.hlc ? { hlc: doc.hlc } : {}),
      deviceId: doc.deviceId,
      ...(doc.data !== undefined ? { data: doc.data } : {}),
    }));

    let response;
    try {
      response = await firstValueFrom(
        this.api.postApiV1SyncPush({
          batch: {
            batchId: newSyncId(),
            deviceId: this.device.id,
            operations,
          },
        }),
      );
    } catch {
      return false;
    }
    const results = response.results ?? [];
    this.clock.observeHlc(response.serverHlc, response.serverTime);
    let missingResult = false;

    if (!this.isCurrentSession(userId, epoch)) {
      return false;
    }
    for (const doc of batchDocs) {
      if (!this.isCurrentSession(userId, epoch)) {
        return false;
      }
      const result = results.find((item) => item.operationId === doc.operationId);
      if (!result) {
        missingResult = true;
        continue;
      }
      this.observeEntityHlc(result.entity);
      const fresh = await this.outbox.findOne({ id: doc.id }, { async: true });
      if (!fresh || fresh.operationId !== doc.operationId) {
        // Пока запрос летел, сущность изменили повторно: свежую локальную
        // правку не затираем, но переносим в неё серверную версию, чтобы
        // следующий push не получил конфликт из-за собственной старой операции.
        if (fresh && result.entity !== undefined && result.entity !== null) {
          await this.rebaseSuperseded(
            userId,
            doc.entityType,
            doc.entityId,
            fresh,
            result.entity,
          );
        }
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
      this.notifyApplied(
        userId,
        doc.entityType,
        doc.entityId,
        doc.operation,
        result.entity,
      );
    }
    if (!this.isCurrentSession(userId, epoch)) {
      return false;
    }
    await this.refreshPendingCount(userId);
    if (missingResult) {
      // Сервер не вернул результат по части операций — они остались в outbox,
      // планируем повторную доставку (идемпотентную по operationId).
      this.schedulePush(SYNC_RETRY_MS);
    }
    // Если операций было больше размера батча — продолжаем в этом же цикле.
    if (all.length > batchDocs.length) {
      this.syncAgain = true;
    }
    return true;
  }

  /** Наблюдает HLC из сущности ответа push/pull (receive-правило). */
  private observeEntityHlc(raw: unknown): void {
    const hlc = payloadHlc(raw) ?? (isRecord(raw) ? settingsHlc(raw) : undefined);
    if (hlc) {
      this.clock.observeHlc(hlc, undefined);
    }
  }

  /**
   * Старая операция успела примениться/отклониться на сервере, пока в
   * outbox уже лежала более свежая правка той же сущности. Серверное
   * удаление сильнее всего; для аннотации подтягиваем версию, сохраняя
   * локальные изменённые поля.
   */
  private async rebaseSuperseded(
    userId: string,
    entityType: OutboxDoc['entityType'],
    entityId: string,
    fresh: OutboxDoc,
    raw: unknown,
  ): Promise<void> {
    if (isRecord(raw) && raw['deleted'] === true) {
      // Элемент полки с детерминированным id можно добавить заново: если в
      // outbox лежит более свежий upsert (HLC позже tombstone), он не
      // затирается удалением и уедет следующим push.
      if (entityType === 'shelfItem') {
        const deleteHlc = payloadHlc(raw);
        const deleteAt = typeof raw['deletedAt'] === 'string' ? raw['deletedAt'] : undefined;
        if (
          (deleteHlc || deleteAt) &&
          compareEntityClock(fresh.hlc, fresh.updatedAt, deleteHlc, deleteAt) > 0
        ) {
          return;
        }
      }
      await this.applyServerEntity(userId, entityType, entityId, raw);
      await this.outbox.removeOne({ id: fresh.id });
      this.notifyApplied(userId, entityType, entityId, fresh.operation);
      return;
    }
    if (entityType === 'annotation' && isRecord(raw)) {
      const version = typeof raw['version'] === 'number' ? raw['version'] : 0;
      if (version > 0 && fresh.baseVersion !== version) {
        await this.putOutbox({ ...fresh, baseVersion: version });
        const local = await this.annotations.findOne({ id: entityId }, { async: true });
        if (local && local.userId === userId && !local.deleted) {
          await this.annotations.updateOne({ id: entityId }, { $set: { version } });
        }
      }
    }
  }

  private async pullChanges(userId: string, epoch: number): Promise<boolean> {
    await this.metadata.ready();
    if (!this.isCurrentSession(userId, epoch)) {
      return false;
    }
    let meta = await this.metadata.findOne({ id: userId }, { async: true });
    let cursor = meta?.cursor ?? 0;

    try {
      for (;;) {
        const response = await firstValueFrom(
          this.api.getApiV1SyncPull({ cursor, limit: PULL_PAGE_SIZE }),
        );
        this.clock.observeHlc(response.serverHlc, response.serverTime);
        if (!this.isCurrentSession(userId, epoch)) {
          return false;
        }
        if (response.reset) {
          await this.resetCleanCaches(userId);
        }
        for (const entry of response.changes ?? []) {
          if (!this.isCurrentSession(userId, epoch)) {
            return false;
          }
          await this.applyEntry(userId, entry);
        }
        if (!this.isCurrentSession(userId, epoch)) {
          return false;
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
    for (const doc of await this.shelves.find({ userId }, { async: true }).fetch()) {
      if (!doc.dirty) {
        await this.shelves.removeOne({ id: doc.id });
      }
    }
    for (const doc of await this.shelfItems.find({ userId }, { async: true }).fetch()) {
      if (!doc.dirty) {
        await this.shelfItems.removeOne({ id: doc.id });
      }
    }
    for (const doc of await this.smartLists.find({ userId }, { async: true }).fetch()) {
      if (!doc.dirty) {
        await this.smartLists.removeOne({ id: doc.id });
      }
    }
    for (const doc of await this.seriesStatuses.find({ userId }, { async: true }).fetch()) {
      if (!doc.dirty) {
        await this.seriesStatuses.removeOne({ id: doc.id });
      }
    }
  }

  private async applyEntry(userId: string, entry: syncer_Entry): Promise<void> {
    const entityType = entry.entityType;
    const entityId = entry.entityId;
    if (!entityType || !entityId) {
      return;
    }
    this.observeEntityHlc(entry.payload);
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
      this.observeEntityHlc(progress);
      // Неотправленная локальная правка не старше входящей (HLC+updatedAt) —
      // она сама сейчас уедет.
      if (
        pending &&
        compareEntityClock(pending.hlc, pending.updatedAt, progress?.hlc, progress?.updatedAt) >= 0
      ) {
        return;
      }
      await this.applyServerEntity(userId, entityType, entityId, progress);
      this.notifyApplied(userId, entityType, entityId, 'upsert');
      return;
    }

    if (entityType === 'status') {
      if (entry.operation === 'delete') {
        this.notifyApplied(userId, entityType, entityId, 'delete');
        return;
      }
      const record = entry.payload as Record<string, unknown> | undefined;
      this.observeEntityHlc(record);
      if (
        pending &&
        compareEntityClock(pending.hlc, pending.updatedAt, payloadHlc(record), record?.['updatedAt'] as string | undefined) >= 0
      ) {
        return;
      }
      // Локального стора статусов нет: событие обновляет кэш полок и
      // открытые страницы через onDidApply, данные подтягиваются с сервера.
      this.notifyApplied(userId, entityType, entityId, 'upsert', record);
      return;
    }

    if (entityType === 'annotation') {
      if (entry.operation === 'delete') {
        // Удаление по неизменяемому UUID окончательное: tombstone сильнее
        // любой офлайн-правки, сравнение часов здесь не нужно.
        const local = await this.annotations.findOne({ id: entityId }, { async: true });
        if (local?.userId && local.userId !== userId) {
          return;
        }
        if (local) {
          await this.annotations.removeOne({ id: entityId });
        }
        if (pending) {
          await this.outbox.removeOne({ id: pending.id });
        }
        if (local || pending) {
          this.notifyApplied(userId, entityType, entityId, 'delete');
        }
        return;
      }
      const annotation = entry.payload as reading_Annotation;
      this.observeEntityHlc(annotation);
      if (
        pending &&
        compareEntityClock(pending.hlc, pending.updatedAt, annotation?.hlc, annotation?.updatedAt) >= 0
      ) {
        return;
      }
      await this.applyServerEntity(userId, entityType, entityId, annotation);
      this.notifyApplied(userId, entityType, entityId, 'upsert');
      return;
    }

    if (entityType === 'seriesStatus') {
      const payload = isRecord(entry.payload) ? entry.payload : undefined;
      const localId = `${userId}:${entityId}`;
      if (entry.operation === 'delete') {
        // Как и у элементов полок, более свежий локальный повторный upsert
        // (HLC позже tombstone) не затирается старым удалением.
        if (
          pending &&
          compareEntityClock(
            pending.hlc,
            pending.updatedAt,
            payloadHlc(payload),
            typeof payload?.['deletedAt'] === 'string' ? payload['deletedAt'] : undefined,
          ) > 0
        ) {
          return;
        }
        await this.seriesStatuses.removeOne({ id: localId });
        if (pending) {
          await this.outbox.removeOne({ id: pending.id });
        }
        this.notifyApplied(userId, entityType, entityId, 'delete');
        return;
      }
      if (
        !payload ||
        (payload['status'] !== 'want' && payload['status'] !== 'reading' && payload['status'] !== 'done')
      ) {
        return;
      }
      if (
        pending &&
        compareEntityClock(
          pending.hlc,
          pending.updatedAt,
          payloadHlc(payload),
          payload['updatedAt'] as string | undefined,
        ) >= 0
      ) {
        return;
      }
      await this.applyServerEntity(userId, entityType, entityId, payload);
      this.notifyApplied(userId, entityType, entityId, 'upsert', payload);
      return;
    }

    if (entityType === 'shelf' || entityType === 'shelfItem' || entityType === 'smartList') {
      const payload = isRecord(entry.payload) ? entry.payload : undefined;
      if (entry.operation === 'delete') {
        // Удаление сильнее офлайн-правок: убираем локальную копию и pending.
        // Исключение — элемент полки с детерминированным id: более свежий
        // локальный upsert (повторное добавление, HLC позже tombstone) не
        // затирается старым удалением и уедет следующим push.
        if (
          entityType === 'shelfItem' &&
          pending &&
          compareEntityClock(
            pending.hlc,
            pending.updatedAt,
            payloadHlc(payload),
            typeof payload?.['deletedAt'] === 'string' ? payload['deletedAt'] : undefined,
          ) > 0
        ) {
          return;
        }
        if (entityType === 'shelf') {
          await this.removeShelfLocal(entityId);
        } else if (entityType === 'shelfItem') {
          await this.shelfItems.removeOne({ id: entityId });
        } else {
          await this.smartLists.removeOne({ id: entityId });
        }
        if (pending) {
          await this.outbox.removeOne({ id: pending.id });
        }
        this.notifyApplied(userId, entityType, entityId, 'delete');
        return;
      }
      if (
        pending &&
        compareEntityClock(
          pending.hlc,
          pending.updatedAt,
          payloadHlc(payload),
          payload?.['updatedAt'] as string | undefined,
        ) >= 0
      ) {
        return;
      }
      await this.applyServerEntity(userId, entityType, entityId, payload);
      this.notifyApplied(userId, entityType, entityId, 'upsert');
      return;
    }

    if (entityType === 'settings') {
      const payload = isRecord(entry.payload) ? entry.payload : {};
      const serverSettings = isRecord(payload['settings']) ? payload['settings'] : {};
      this.observeEntityHlc(serverSettings);
      const local = await this.settings.findOne({ id: userId }, { async: true });
      if (
        local?.dirty &&
        compareEntityClock(
          settingsHlc(local.data),
          settingsUpdatedAt(local.data),
          settingsHlc(serverSettings),
          settingsUpdatedAt(serverSettings),
        ) >= 0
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
      if (isRecord(raw) && raw['deleted'] === true) {
        await this.positions.removeOne({ id: `${userId}:${entityId}` });
        return;
      }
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
        ...(progress.hlc ? { hlc: progress.hlc } : {}),
        deviceId: progress.deviceId ?? '',
        dirty: false,
      });
      return;
    }

    if (entityType === 'annotation') {
      if (isRecord(raw) && raw['deleted'] === true) {
        const local = await this.annotations.findOne({ id: entityId }, { async: true });
        if (!local || local.userId === userId) {
          await this.annotations.removeOne({ id: entityId });
        }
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
        ...(annotation.hlc ? { hlc: annotation.hlc } : {}),
        deviceId: annotation.deviceId ?? '',
        synced: true,
        dirty: false,
        deleted: false,
      });
      return;
    }

    if (entityType === 'shelf') {
      if (!isRecord(raw) || raw['deleted'] === true) {
        await this.removeShelfLocal(entityId);
        return;
      }
      await this.putShelf({
        id: entityId,
        userId,
        name: typeof raw['name'] === 'string' ? raw['name'] : '',
        description: typeof raw['description'] === 'string' ? raw['description'] : '',
        version: typeof raw['version'] === 'number' ? raw['version'] : 1,
        createdAt: typeof raw['createdAt'] === 'string' ? raw['createdAt'] : '',
        updatedAt: typeof raw['updatedAt'] === 'string' ? raw['updatedAt'] : '',
        ...(typeof raw['hlc'] === 'string' && raw['hlc'] ? { hlc: raw['hlc'] } : {}),
        deviceId: typeof raw['deviceId'] === 'string' ? raw['deviceId'] : '',
        dirty: false,
      });
      return;
    }

    if (entityType === 'seriesStatus') {
      if (!isRecord(raw)) {
        return;
      }
      const localId = `${userId}:${entityId}`;
      if (raw['deleted'] === true || raw['status'] === 'none') {
        await this.seriesStatuses.removeOne({ id: localId });
        return;
      }
      const status = raw['status'];
      if (status !== 'want' && status !== 'reading' && status !== 'done') {
        return;
      }
      const existing = await this.seriesStatuses.findOne({ id: localId }, { async: true });
      const seriesName = typeof raw['seriesName'] === 'string' ? raw['seriesName'] : existing?.seriesName;
      await this.putSeriesStatus({
        id: localId,
        userId,
        seriesId: entityId,
        status: status as SeriesStatusValue,
        updatedAt: typeof raw['updatedAt'] === 'string' && raw['updatedAt'] ? raw['updatedAt'] : new Date().toISOString(),
        ...(typeof raw['hlc'] === 'string' && raw['hlc'] ? { hlc: raw['hlc'] } : {}),
        deviceId: typeof raw['deviceId'] === 'string' ? raw['deviceId'] : '',
        ...(seriesName ? { seriesName } : {}),
        dirty: false,
      });
      return;
    }

    if (entityType === 'shelfItem') {
      if (!isRecord(raw) || raw['deleted'] === true) {
        await this.shelfItems.removeOne({ id: entityId });
        return;
      }
      if (
        typeof raw['shelfId'] !== 'string' ||
        (typeof raw['publicationId'] !== 'string' && typeof raw['seriesId'] !== 'string')
      ) {
        return;
      }
      const existing = await this.shelfItems.findOne({ id: entityId }, { async: true });
      const seriesName =
        typeof raw['seriesName'] === 'string' ? raw['seriesName'] : existing?.seriesName;
      const seriesCoverFileId =
        typeof raw['seriesCoverFileId'] === 'string' ? raw['seriesCoverFileId'] : existing?.seriesCoverFileId;
      await this.putShelfItem({
        id: entityId,
        userId,
        shelfId: raw['shelfId'],
        ...(typeof raw['publicationId'] === 'string' ? { publicationId: raw['publicationId'] } : {}),
        ...(typeof raw['seriesId'] === 'string' ? { seriesId: raw['seriesId'] } : {}),
        ...(seriesName ? { seriesName } : {}),
        ...(seriesCoverFileId ? { seriesCoverFileId } : {}),
        position: typeof raw['position'] === 'string' ? raw['position'] : '',
        addedAt: typeof raw['addedAt'] === 'string' ? raw['addedAt'] : '',
        version: typeof raw['version'] === 'number' ? raw['version'] : 1,
        updatedAt: typeof raw['updatedAt'] === 'string' ? raw['updatedAt'] : '',
        ...(typeof raw['hlc'] === 'string' && raw['hlc'] ? { hlc: raw['hlc'] } : {}),
        deviceId: typeof raw['deviceId'] === 'string' ? raw['deviceId'] : '',
        dirty: false,
      });
      return;
    }

    if (entityType === 'smartList') {
      if (!isRecord(raw) || raw['deleted'] === true) {
        await this.smartLists.removeOne({ id: entityId });
        return;
      }
      const rule = isRecord(raw['rule']) ? (raw['rule'] as SmartListRule) : {};
      await this.putSmartList({
        id: entityId,
        userId,
        name: typeof raw['name'] === 'string' ? raw['name'] : '',
        rule,
        version: typeof raw['version'] === 'number' ? raw['version'] : 1,
        createdAt: typeof raw['createdAt'] === 'string' ? raw['createdAt'] : '',
        updatedAt: typeof raw['updatedAt'] === 'string' ? raw['updatedAt'] : '',
        ...(typeof raw['hlc'] === 'string' && raw['hlc'] ? { hlc: raw['hlc'] } : {}),
        deviceId: typeof raw['deviceId'] === 'string' ? raw['deviceId'] : '',
        dirty: false,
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

  private async removeShelfLocal(shelfId: string): Promise<void> {
    await this.shelves.removeOne({ id: shelfId });
    for (const item of await this.shelfItems.find({ shelfId }, { async: true }).fetch()) {
      await this.shelfItems.removeOne({ id: item.id });
    }
  }

  private async putShelf(doc: ShelfDoc): Promise<void> {
    const updated = await this.shelves.updateOne({ id: doc.id }, { $set: doc });
    if (updated === 0) {
      try {
        await this.shelves.insert(doc);
      } catch {
        await this.shelves.updateOne({ id: doc.id }, { $set: doc });
      }
    }
  }

  private async putShelfItem(doc: ShelfItemDoc): Promise<void> {
    // При смене типа цели (или сходимости к серверной сущности) поле другого
    // типа цели не должно оставаться в локальном документе.
    const unset: Record<string, boolean> = {};
    if (!doc.publicationId) unset['publicationId'] = true;
    if (!doc.seriesId) unset['seriesId'] = true;
    const modifier = Object.keys(unset).length ? { $set: doc, $unset: unset } : { $set: doc };
    const updated = await this.shelfItems.updateOne({ id: doc.id }, modifier);
    if (updated === 0) {
      try {
        await this.shelfItems.insert(doc);
      } catch {
        await this.shelfItems.updateOne({ id: doc.id }, modifier);
      }
    }
  }

  private async putSeriesStatus(doc: SeriesStatusDoc): Promise<void> {
    const updated = await this.seriesStatuses.updateOne({ id: doc.id }, { $set: doc });
    if (updated === 0) {
      try {
        await this.seriesStatuses.insert(doc);
      } catch {
        await this.seriesStatuses.updateOne({ id: doc.id }, { $set: doc });
      }
    }
  }

  private async putSmartList(doc: SmartListDoc): Promise<void> {
    const updated = await this.smartLists.updateOne(
      { id: doc.id },
      { $set: doc as unknown as Record<string, unknown> },
    );
    if (updated === 0) {
      try {
        await this.smartLists.insert(doc);
      } catch {
        await this.smartLists.updateOne(
          { id: doc.id },
          { $set: doc as unknown as Record<string, unknown> },
        );
      }
    }
  }

  private notifyApplied(
    userId: string,
    entityType: OutboxDoc['entityType'],
    entityId: string,
    operation: OutboxDoc['operation'],
    data?: unknown,
  ): void {
    for (const listener of this.applyListeners) {
      listener({
        userId,
        entityType,
        entityId,
        operation,
        ...(data !== undefined ? { data } : {}),
      });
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
    // Коалесценция upsert → delete не должна оставлять старый data на операции delete.
    const modifier =
      doc.data === undefined ? { $set: doc, $unset: { data: true } } : { $set: doc };
    const updated = await this.outbox.updateOne({ id: doc.id }, modifier);
    if (updated === 0) {
      try {
        await this.outbox.insert(doc);
      } catch {
        await this.outbox.updateOne({ id: doc.id }, modifier);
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
