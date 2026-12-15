import { Injectable, inject } from '@angular/core';

import { isReaderLocator, type ReaderLocator } from '@app/services/reading/reader-locator';
import { pickFresher, ReadingStateService } from '@app/services/reading/reading.service';
import { ReaderPosition, ReaderPositionService } from '@app/services/reading/reader-position';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { withReaderTimeout } from './reader-async';
import type { ReaderLocation } from './reader-contract';

const POSITION_SAVE_DEBOUNCE_MS = 500;
const SERVER_PUSH_DEBOUNCE_MS = 5_000;
const POSITION_TIMEOUT_MS = 3_000;

interface PendingPosition {
  locator: ReaderLocator;
  fraction: number;
  updatedAt: string;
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
  private pushTimer: ReturnType<typeof setTimeout> | null = null;
  private lastPosition: { locator: ReaderLocator; fraction: number } | null = null;
  private pendingPush: PendingPosition | null = null;

  /** Локальная и серверная позиции сходятся по LWW; сбой не мешает открытию. */
  async restore(fileId: string, localFormat: string): Promise<ReaderPosition | null> {
    this.destroy();
    this.fileId = fileId;
    this.localFormat = localFormat;
    this.lastPosition = null;
    this.pendingPush = null;
    const [local, server] = await Promise.all([
      withReaderTimeout(this.positions.positionOf(fileId), POSITION_TIMEOUT_MS, 'загрузка позиции').catch(() => null),
      this.reading.progressOf(fileId)
    ]);
    const serverPosition: ReaderPosition | null =
      server && isReaderLocator(server.locator) && server.updatedAt
        ? { locator: server.locator, fraction: server.fraction ?? 0, updatedAt: server.updatedAt }
        : null;
    const winner = pickFresher(local, serverPosition);
    if (winner && winner === serverPosition) {
      await this.positions
        .save(fileId, serverPosition.locator, serverPosition.fraction, serverPosition.updatedAt)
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
    const current = { locator: location.locator, fraction: location.fraction };
    this.lastPosition = current;
    this.positionSaveTimer = setTimeout(() => {
      this.positionSaveTimer = null;
      void this.save(current.locator, current.fraction);
    }, POSITION_SAVE_DEBOUNCE_MS);
  }

  /** Дожимает локальную запись, outbox и цикл sync; запрос переживает компонент. */
  async flush(): Promise<void> {
    if (this.positionSaveTimer !== null) {
      clearTimeout(this.positionSaveTimer);
      this.positionSaveTimer = null;
    }
    if (this.pushTimer !== null) {
      clearTimeout(this.pushTimer);
      this.pushTimer = null;
    }
    if (this.lastPosition) {
      const current = this.lastPosition;
      this.lastPosition = null;
      const saved = await this.positions
        .save(this.fileId, current.locator, current.fraction, undefined, { dirty: this.reading.enabled() })
        .catch(() => null);
      if (saved) {
        this.pendingPush = { locator: current.locator, fraction: current.fraction, updatedAt: saved.updatedAt };
      }
    }
    await this.flushPush();
    if (this.reading.enabled()) {
      await this.sync.syncNow();
    }
  }

  destroy(): void {
    if (this.positionSaveTimer !== null) {
      clearTimeout(this.positionSaveTimer);
      this.positionSaveTimer = null;
    }
    if (this.pushTimer !== null) {
      clearTimeout(this.pushTimer);
      this.pushTimer = null;
    }
  }

  private async save(locator: ReaderLocator, fraction: number): Promise<void> {
    const saved = await this.positions
      .save(this.fileId, locator, fraction, undefined, { dirty: this.reading.enabled() })
      .catch(() => null);
    if (saved) {
      this.schedulePush({ locator, fraction, updatedAt: saved.updatedAt });
    }
  }

  private schedulePush(position: PendingPosition): void {
    if (!this.reading.enabled()) {
      return;
    }
    this.pendingPush = position;
    if (this.pushTimer !== null) {
      clearTimeout(this.pushTimer);
    }
    this.pushTimer = setTimeout(() => {
      this.pushTimer = null;
      void this.flushPush();
    }, SERVER_PUSH_DEBOUNCE_MS);
  }

  private async flushPush(): Promise<void> {
    const pending = this.pendingPush;
    this.pendingPush = null;
    if (!pending || !this.reading.enabled()) {
      return;
    }
    // LWW-конфликт разрешает SyncGateway; открытую книгу он не двигает.
    await this.sync.enqueue({
      entityType: 'progress',
      entityId: this.fileId,
      operation: 'upsert',
      updatedAt: pending.updatedAt,
      data: {
        locator: pending.locator,
        fraction: pending.fraction,
        format: this.localFormat
      }
    });
  }
}
