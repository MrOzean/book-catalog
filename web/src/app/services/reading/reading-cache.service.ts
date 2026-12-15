import { Injectable } from '@angular/core';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { createLocalCollection } from '@app/services/local-db';

/** Ключ кэшируемого списка: полки, история и блок «Продолжить чтение» на главной. */
export type ReadingCacheTab = 'reading' | 'want' | 'done' | 'history' | 'continue';

/** Нормализованная строка списка чтения (полка или сессия истории). */
export interface ReadingRow {
  key: string;
  publication: catalog_Publication;
  status: reading_Status;
  statusUpdatedAt?: string;
  sessionAt?: string;
  sessionFraction?: number;
  fraction?: number;
  progressFileId?: string;
  progressFormat?: string;
}

export interface ReadingCacheDoc {
  /** `${userId}:${tab}` — первичный ключ. */
  id: string;
  userId: string;
  tab: ReadingCacheTab;
  rows: ReadingRow[];
  updatedAt: string;
}

/**
 * Локальный снимок списков «Моего чтения» и «Продолжить чтение» (M3).
 * Это read-кэш серверных выборок для живого офлайн-интерфейса: без сети
 * пользователь видит начатые книги и прогресс, а незагруженные файлы
 * блокируются на уровне кнопки чтения. Источник истины — сервер.
 */
@Injectable({ providedIn: 'root' })
export class ReadingCacheService {
  private readonly collection = createLocalCollection<ReadingCacheDoc>('readingCache');

  async get(userId: string, tab: ReadingCacheTab): Promise<ReadingCacheDoc | null> {
    if (!userId) {
      return null;
    }
    await this.collection.ready();
    return (await this.collection.findOne({ id: `${userId}:${tab}` }, { async: true })) ?? null;
  }

  async save(userId: string, tab: ReadingCacheTab, rows: ReadingRow[]): Promise<void> {
    if (!userId) {
      return;
    }
    await this.collection.ready();
    const doc: ReadingCacheDoc = {
      id: `${userId}:${tab}`,
      userId,
      tab,
      rows,
      updatedAt: new Date().toISOString()
    };
    const updated = await this.collection.updateOne({ id: doc.id }, { $set: { rows, updatedAt: doc.updatedAt } });
    if (updated === 0) {
      try {
        await this.collection.insert(doc);
      } catch {
        await this.collection.updateOne({ id: doc.id }, { $set: { rows, updatedAt: doc.updatedAt } });
      }
    }
  }

  /** Ищет карточку публикации во всех кэшированных списках пользователя. */
  async findPublication(userId: string, publicationId: string): Promise<catalog_Publication | null> {
    if (!userId) {
      return null;
    }
    await this.collection.ready();
    const docs = await this.collection.find({ userId }, { async: true }).fetch();
    for (const doc of docs) {
      const match = doc.rows.find((row) => row.publication.id === publicationId)?.publication;
      if (match) {
        return match;
      }
    }
    return null;
  }

  /** Убирает публикацию из кэшированных полок (при смене статуса офлайн). */
  async removeFromShelves(userId: string, publicationId: string): Promise<void> {
    if (!userId) {
      return;
    }
    await this.collection.ready();
    const docs = await this.collection.find({ userId }, { async: true }).fetch();
    for (const doc of docs) {
      if (doc.tab === 'history') {
        continue;
      }
      const next = doc.rows.filter((row) => row.publication.id !== publicationId);
      if (next.length !== doc.rows.length) {
        await this.collection.updateOne(
          { id: doc.id },
          { $set: { rows: next, updatedAt: new Date().toISOString() } }
        );
      }
    }
  }
}
