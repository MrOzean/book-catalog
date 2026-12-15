import { Injectable, inject } from '@angular/core';

import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { createLocalCollection } from '@app/services/local-db';

/** Позиция чтения книги. */
export interface ReaderPosition {
  /** CFI (EPUB) или аналог движка для FB2. */
  cfi: string;
  /** Общий прогресс книги 0..1 — для будущих полок и «Продолжить чтение». */
  fraction: number;
  updatedAt: string;
}

/** Документ коллекции: позиция пользователя в конкретном файле. */
export interface PositionDoc extends ReaderPosition {
  /** `${userId}:${fileId}` — первичный ключ. */
  id: string;
  userId: string;
  fileId: string;
  /** Устройство последнего изменения: tie-break LWW и диагностика. */
  deviceId: string;
  /** Есть локальная правка, ожидающая отправки через SyncGateway. */
  dirty?: boolean;
}

/**
 * Локальное хранение позиций чтения: SignalDB-коллекция с write-through в
 * IndexedDB. Первая ступень серверного прогресса M2/M3: документы уже
 * per-user и с updatedAt, поэтому cursor-based sync добавится без смены
 * модели; серверный ReaderLocator заменит этот сервис по тому же API.
 * Для гостя — тот же механизм под общим id 'guest'.
 */
@Injectable({ providedIn: 'root' })
export class ReaderPositionService {
  private readonly authStore = inject(AuthStore);
  private readonly device = inject(DeviceService);
  private readonly collection = createLocalCollection<PositionDoc>('readerPositions');

  private ownerId(): string {
    return this.authStore.user()?.id || 'guest';
  }

  /** Сохранённая позиция или null, если книгу ещё не открывали. */
  async positionOf(fileId: string): Promise<ReaderPosition | null> {
    await this.collection.ready();
    const doc = await this.collection.findOne({ id: `${this.ownerId()}:${fileId}` }, { async: true });
    return doc ? { cfi: doc.cfi, fraction: doc.fraction, updatedAt: doc.updatedAt } : null;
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
    cfi: string,
    fraction: number,
    updatedAt?: string,
    options?: { dirty?: boolean }
  ): Promise<ReaderPosition> {
    const userId = this.ownerId();
    const id = `${userId}:${fileId}`;
    const patch = {
      userId,
      fileId,
      cfi,
      fraction,
      deviceId: this.device.id,
      dirty: options?.dirty ?? false,
      updatedAt: updatedAt ?? new Date().toISOString()
    };
    // upsert в SignalDB v2 не создаёт документ из селектора — update, а при
    // отсутствии insert; гонка параллельных insert безопасна (см. user-settings).
    const updated = await this.collection.updateOne({ id }, { $set: patch });
    if (updated === 0) {
      try {
        await this.collection.insert({ id, ...patch });
      } catch {
        await this.collection.updateOne({ id }, { $set: patch });
      }
    }
    return { cfi, fraction, updatedAt: patch.updatedAt };
  }
}
