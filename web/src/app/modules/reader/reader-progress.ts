import { Injectable, inject } from '@angular/core';

import { isReaderLocator, type ReaderLocator } from '@app/services/reading/reader-locator';
import { pickFresher, ReadingStateService } from '@app/services/reading/reading.service';
import { ReaderPosition, ReaderPositionService } from '@app/services/reading/reader-position';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { withReaderTimeout } from './reader-async';
import type { ReaderLocation } from './reader-contract';

const POSITION_SAVE_DEBOUNCE_MS = 500;
const POSITION_TIMEOUT_MS = 3_000;

interface PendingPosition {
  fileId: string;
  localFormat: string;
  locator: ReaderLocator;
  fraction: number;
}

/** Позиция открытой книги: локальный SignalDB, LWW-restore и SyncGateway outbox. */
@Injectable()
export class ReaderProgressService {
  private readonly positions = inject(ReaderPositionService);
  private readonly reading = inject(ReadingStateService);
  private readonly sync = inject(SyncGateway);

  private fileId = '';
  private localFormat = '';
  private positionSaveTimer: ReturnType<typeof setTimeout> | null = null;
  private lastPosition: PendingPosition | null = null;
  private saving: Promise<void> = Promise.resolve();

  /** Локальная и серверная позиции сходятся по LWW; сбой не мешает открытию. */
  async restore(fileId: string, localFormat: string): Promise<ReaderPosition | null> {
    this.destroy();
    this.fileId = fileId;
    this.localFormat = localFormat;
    this.lastPosition = null;
    const [local, server] = await Promise.all([
      withReaderTimeout(this.positions.positionOf(fileId), POSITION_TIMEOUT_MS, 'загрузка позиции').catch(() => null),
      this.reading.progressOf(fileId)
    ]);
    const serverPosition: ReaderPosition | null =
      server && isReaderLocator(server.locator) && server.updatedAt
        ? {
            locator: server.locator,
            fraction: server.fraction ?? 0,
            updatedAt: server.updatedAt,
            ...(server.hlc ? { hlc: server.hlc } : {}),
            ...(server.deviceId ? { deviceId: server.deviceId } : {}),
          }
        : null;
    const winner = pickFresher(local, serverPosition);
    if (winner && winner === serverPosition) {
      await this.positions
        .save(fileId, serverPosition.locator, serverPosition.fraction, serverPosition.updatedAt, {
          hlc: serverPosition.hlc,
          deviceId: serverPosition.deviceId,
        })
        .catch(() => null);
    }
    return winner;
  }

  /** Запоминает relocate и откладывает локальную запись серии листаний. */
  record(location: ReaderLocation): void {
    if (!this.fileId || !location.locator) {
      return;
    }
    if (this.positionSaveTimer !== null) {
      clearTimeout(this.positionSaveTimer);
    }
    const current: PendingPosition = {
      fileId: this.fileId,
      localFormat: this.localFormat,
      locator: location.locator,
      fraction: location.fraction,
    };
    this.lastPosition = current;
    this.positionSaveTimer = setTimeout(() => {
      this.positionSaveTimer = null;
      void this.persist(current);
    }, POSITION_SAVE_DEBOUNCE_MS);
  }

  /** Дожимает локальную запись, outbox и цикл sync; запрос переживает компонент. */
  async flush(): Promise<void> {
    if (this.positionSaveTimer !== null) {
      clearTimeout(this.positionSaveTimer);
      this.positionSaveTimer = null;
    }
    if (this.lastPosition) {
      void this.persist(this.lastPosition);
    }
    await this.saving;
    if (this.reading.enabled()) {
      await this.sync.syncNow();
    }
  }

  destroy(): void {
    if (this.positionSaveTimer !== null) {
      clearTimeout(this.positionSaveTimer);
      this.positionSaveTimer = null;
    }
    this.lastPosition = null;
  }

  /**
   * Локальная запись + немедленная постановка в outbox (чтобы закрытие
   * вкладки/logout не теряло позицию в окне отложенного push).
   */
  private persist(position: PendingPosition): Promise<void> {
    if (this.lastPosition === position) {
      this.lastPosition = null;
    }
    const enabled = this.reading.enabled();
    this.saving = this.saving
      .then(async () => {
        const saved = await this.positions
          .save(position.fileId, position.locator, position.fraction, undefined, { dirty: enabled })
          .catch(() => null);
        if (saved && enabled) {
          await this.sync.enqueue({
            entityType: 'progress',
            entityId: position.fileId,
            operation: 'upsert',
            updatedAt: saved.updatedAt,
            ...(saved.hlc ? { hlc: saved.hlc } : {}),
            data: {
              locator: position.locator,
              fraction: position.fraction,
              format: position.localFormat,
            },
          });
        }
      })
      .catch(() => undefined);
    return this.saving;
  }
}
