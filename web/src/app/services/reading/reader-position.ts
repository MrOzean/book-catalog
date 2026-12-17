import { Injectable, inject } from '@angular/core';

import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { createLocalCollection } from '@app/services/local-db';
import { SyncClock } from '@app/services/sync/sync-clock.service';
import { cfiFromLocator, isReaderLocator } from './reader-locator';
import type { ReaderLocator } from './reader-locator';

/** Позиция чтения книги в форматно-нейтральном локаторе движка. */
export interface ReaderPosition {
  locator: ReaderLocator;
  /** Общий прогресс книги 0..1 — для полок и «Продолжить чтение». */
  fraction: number;
  updatedAt: string;
  /** HLC правки; отсутствует у старых локальных/серверных записей. */
  hlc?: string;
  deviceId?: string;
}

/** Документ коллекции: позиция пользователя в конкретном файле. */
export interface PositionDoc extends Omit<ReaderPosition, 'locator'> {
  /** `${userId}:${fileId}` — первичный ключ. */
  id: string;
  userId: string;
  fileId: string;
  /** Отсутствует только в документах старой CFI-схемы. */
  locator?: ReaderLocator;
  /** Legacy-поле для старых записей и совместимости CFI-потребителей. */
  cfi?: string;
  /** HLC последней записи (если есть). */
  hlc?: string;
  /** Устройство последнего изменения: tie-break LWW и диагностика. */
  deviceId: string;
  /** Есть локальная правка, ожидающая отправки через SyncGateway. */
  dirty?: boolean;
}

/**
 * Локальное хранение позиций чтения: SignalDB-коллекция с write-through в
 * IndexedDB. Старые документы cfi читаются как { type: 'cfi', cfi }; новые
 * CFI-документы сохраняют оба представления, а page/unknown — только opaque
 * locator. Явный updatedAt и dirty сохраняют семантику LWW и SyncGateway.
 * Для гостя используется общий владелец 'guest'.
 */
@Injectable({ providedIn: 'root' })
export class ReaderPositionService {
  private readonly authStore = inject(AuthStore);
  private readonly device = inject(DeviceService);
  private readonly clock = inject(SyncClock);
  private readonly collection = createLocalCollection<PositionDoc>('readerPositions');

  private ownerId(): string {
    return this.authStore.user()?.id || 'guest';
  }

  /** Сохранённая позиция или null, если книгу ещё не открывали. */
  async positionOf(fileId: string): Promise<ReaderPosition | null> {
    await this.collection.ready();
    const doc = await this.collection.findOne(
      { id: `${this.ownerId()}:${fileId}` },
      { async: true },
    );
    if (!doc) {
      return null;
    }
    const locator = isReaderLocator(doc.locator)
      ? doc.locator
      : typeof doc.cfi === 'string' && doc.cfi
        ? { type: 'cfi', cfi: doc.cfi }
        : null;
    return locator
      ? {
          locator,
          fraction: doc.fraction,
          updatedAt: doc.updatedAt,
          ...(doc.hlc ? { hlc: doc.hlc, deviceId: doc.deviceId } : {}),
        }
      : null;
  }

  /**
   * Сохраняет позицию и возвращает записанный документ (updatedAt нужен
   * вызывающему для серверного push — LWW метка обязана совпадать).
   * Явный updatedAt — при схлопывании серверной позиции в локальную:
   * перезаписывать чужую LWW-метку свежей нельзя, иначе устаревшая
   * позиция станет «новее» реальной.
   */
  async save(
    fileId: string,
    locator: ReaderLocator,
    fraction: number,
    updatedAt?: string,
    options?: { dirty?: boolean; hlc?: string; deviceId?: string },
  ): Promise<ReaderPosition> {
    const userId = this.ownerId();
    const id = `${userId}:${fileId}`;
    const cfi = cfiFromLocator(locator);
    const stamp = updatedAt ? null : this.clock.stamp();
    const resolvedUpdatedAt = updatedAt ?? stamp!.updatedAt;
    const resolvedHlc = options?.hlc ?? stamp?.hlc;
    const patch = {
      userId,
      fileId,
      locator,
      ...(cfi ? { cfi } : {}),
      fraction,
      deviceId: options?.deviceId ?? this.device.id,
      dirty: options?.dirty ?? false,
      updatedAt: resolvedUpdatedAt,
      ...(resolvedHlc ? { hlc: resolvedHlc } : {}),
    };
    // При смене CFI на page старое legacy-поле удаляем, а не оставляем ложный CFI.
    const modifier = cfi ? { $set: patch } : { $set: patch, $unset: { cfi: true } };
    // upsert в SignalDB v2 не создаёт документ из селектора — update, а при
    // отсутствии insert; гонка параллельных insert безопасна (см. user-settings).
    const updated = await this.collection.updateOne({ id }, modifier);
    if (updated === 0) {
      try {
        await this.collection.insert({ id, ...patch });
      } catch {
        await this.collection.updateOne({ id }, modifier);
      }
    }
    return {
      locator,
      fraction,
      updatedAt: patch.updatedAt,
      ...(resolvedHlc ? { hlc: resolvedHlc } : {}),
      deviceId: patch.deviceId,
    };
  }
}
