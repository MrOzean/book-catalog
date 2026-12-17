import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { PublicationsService } from '@app/api/generated/services/PublicationsService';
import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { createLocalCollection } from '@app/services/local-db';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingCacheService } from '@app/services/reading/reading-cache.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { SyncClock } from '@app/services/sync/sync-clock.service';
import { newLocalId } from './reader-annotations';
import { normalizeSmartListRule, SmartListRule } from './smart-list-rule';

/** Локальная полка (метаданные). */
export interface ShelfDoc {
  id: string;
  userId: string;
  name: string;
  description: string;
  version: number;
  createdAt: string;
  updatedAt: string;
  hlc?: string;
  deviceId: string;
  dirty: boolean;
}

/** Элемент личной полки: position — фиксированной ширины индекс порядка. */
export interface ShelfItemDoc {
  id: string;
  userId: string;
  shelfId: string;
  publicationId: string;
  position: string;
  addedAt: string;
  version: number;
  updatedAt: string;
  hlc?: string;
  deviceId: string;
  dirty: boolean;
}

/** Локальный умный список. */
export interface SmartListDoc {
  id: string;
  userId: string;
  name: string;
  rule: SmartListRule;
  version: number;
  createdAt: string;
  updatedAt: string;
  hlc?: string;
  deviceId: string;
  dirty: boolean;
}

/** Кэш последней выдачи умного списка (офлайн). */
export interface SmartListCacheDoc {
  id: string;
  userId: string;
  listId: string;
  items: catalog_Publication[];
  page: number;
  pageSize: number;
  hasMore: boolean;
  nextCursor?: string;
  cachedAt: string;
}

const ITEM_NAMESPACE = '6ba7b810-9dad-11d1-80b4-00c04fd430c8';
const POSITION_WIDTH = 8;

/** Детерминированный UUIDv5 (SHA-1) — одинаковый на всех устройствах. */
export function uuidV5(namespace: string, name: string): string {
  const nsHex = namespace.replace(/-/g, '');
  const nsBytes: number[] = [];
  for (let i = 0; i < 32; i += 2) {
    nsBytes.push(parseInt(nsHex.slice(i, i + 2), 16));
  }
  const nameBytes = Array.from(new TextEncoder().encode(name));
  const bytes = sha1([...nsBytes, ...nameBytes]);
  bytes[6] = (bytes[6] & 0x0f) | 0x50;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = bytes.map((b) => b.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

function sha1(message: number[]): number[] {
  const ml = message.length * 8;
  const data = message.slice();
  data.push(0x80);
  while (data.length % 64 !== 56) data.push(0);
  for (let i = 7; i >= 0; i -= 1) {
    data.push(Number((BigInt(ml) >> BigInt(i * 8)) & 0xffn));
  }
  let h0 = 0x67452301;
  let h1 = 0xefcdab89;
  let h2 = 0x98badcfe;
  let h3 = 0x10325476;
  let h4 = 0xc3d2e1f0;
  const rol = (value: number, bits: number) => ((value << bits) | (value >>> (32 - bits))) >>> 0;
  for (let offset = 0; offset < data.length; offset += 64) {
    const words = new Array<number>(80);
    for (let i = 0; i < 16; i += 1) {
      const base = offset + i * 4;
      words[i] = (((data[base] << 24) | (data[base + 1] << 16) | (data[base + 2] << 8) | data[base + 3]) >>> 0);
    }
    for (let i = 16; i < 80; i += 1) {
      words[i] = rol(words[i - 3] ^ words[i - 8] ^ words[i - 14] ^ words[i - 16], 1);
    }
    let a = h0;
    let b = h1;
    let c = h2;
    let d = h3;
    let e = h4;
    for (let i = 0; i < 80; i += 1) {
      let f = 0;
      let k = 0;
      if (i < 20) {
        f = (b & c) | (~b & d);
        k = 0x5a827999;
      } else if (i < 40) {
        f = b ^ c ^ d;
        k = 0x6ed9eba1;
      } else if (i < 60) {
        f = (b & c) | (b & d) | (c & d);
        k = 0x8f1bbcdc;
      } else {
        f = b ^ c ^ d;
        k = 0xca62c1d6;
      }
      const temp = (rol(a, 5) + (f >>> 0) + e + k + words[i]) >>> 0;
      e = d;
      d = c;
      c = rol(b, 30);
      b = a;
      a = temp;
    }
    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
  }
  const out: number[] = [];
  for (const h of [h0, h1, h2, h3, h4]) {
    out.push((h >>> 24) & 0xff, (h >>> 16) & 0xff, (h >>> 8) & 0xff, h & 0xff);
  }
  return out;
}

export function shelfItemId(shelfId: string, publicationId: string): string {
  return uuidV5(ITEM_NAMESPACE, `${shelfId}:${publicationId}`);
}

function positionAt(index: number): string {
  return String(index).padStart(POSITION_WIDTH, '0');
}

function compareItems(a: ShelfItemDoc, b: ShelfItemDoc): number {
  return a.position.localeCompare(b.position) || a.addedAt.localeCompare(b.addedAt) || a.id.localeCompare(b.id);
}

/**
 * Личные полки (M2): local-first хранилище в SignalDB/IndexedDB, изменения
 * мгновенные и офлайн-устойчивые, синхронизация — через SyncGateway/outbox.
 */
@Injectable({ providedIn: 'root' })
export class ShelvesStore {
  private readonly authStore = inject(AuthStore);
  private readonly device = inject(DeviceService);
  private readonly reading = inject(ReadingStateService);
  private readonly network = inject(NetworkStatus);
  private readonly sync = inject(SyncGateway);
  private readonly clock = inject(SyncClock);
  private readonly publicationsApi = inject(PublicationsService);
  private readonly readingCache = inject(ReadingCacheService);
  private readonly shelves = createLocalCollection<ShelfDoc>('shelves');
  private readonly items = createLocalCollection<ShelfItemDoc>('shelfItems');

  private userId(): string {
    return this.authStore.user()?.id || 'guest';
  }

  async listShelves(): Promise<ShelfDoc[]> {
    if (!this.reading.enabled()) return [];
    await this.shelves.ready();
    const docs = await this.shelves.find({ userId: this.userId() }, { async: true }).fetch();
    return docs.slice().sort((a, b) => a.createdAt.localeCompare(b.createdAt) || a.id.localeCompare(b.id));
  }

  async getShelf(id: string): Promise<ShelfDoc | null> {
    await this.shelves.ready();
    const doc = await this.shelves.findOne({ id }, { async: true });
    return doc && doc.userId === this.userId() ? doc : null;
  }

  async createShelf(name: string, description = ''): Promise<ShelfDoc | null> {
    const trimmed = name.trim();
    if (!this.reading.enabled() || !trimmed) return null;
    const userId = this.userId();
    const stamp = this.clock.stamp();
    const doc: ShelfDoc = {
      id: newLocalId(),
      userId,
      name: trimmed,
      description: description.trim(),
      version: 0,
      createdAt: stamp.updatedAt,
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
      deviceId: this.device.id,
      dirty: true,
    };
    await this.putShelf(doc);
    await this.sync.enqueue({
      entityType: 'shelf',
      entityId: doc.id,
      operation: 'upsert',
      updatedAt: doc.updatedAt,
      hlc: doc.hlc,
      data: { name: doc.name, description: doc.description, createdAt: doc.createdAt },
    });
    return doc;
  }

  async updateShelf(id: string, patch: { name?: string; description?: string }): Promise<void> {
    const doc = await this.getShelf(id);
    if (!doc) return;
    const name = (patch.name ?? doc.name).trim();
    if (!name) return;
    const stamp = this.clock.stamp();
    const updated: ShelfDoc = {
      ...doc,
      name,
      description: (patch.description ?? doc.description).trim(),
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
      deviceId: this.device.id,
      dirty: true,
    };
    await this.putShelf(updated);
    await this.sync.enqueue({
      entityType: 'shelf',
      entityId: id,
      operation: 'upsert',
      updatedAt: updated.updatedAt,
      hlc: updated.hlc,
      data: { name: updated.name, description: updated.description, createdAt: updated.createdAt },
    });
  }

  async deleteShelf(id: string): Promise<void> {
    if (!this.reading.enabled()) return;
    const items = await this.listItems(id);
    for (const item of items) {
      await this.items.removeOne({ id: item.id });
      await this.enqueueItemDelete(item);
    }
    await this.shelves.removeOne({ id });
    await this.enqueueDelete('shelf', id);
  }

  async listItems(shelfId: string): Promise<ShelfItemDoc[]> {
    if (!this.reading.enabled()) return [];
    await this.items.ready();
    const docs = await this.items.find({ userId: this.userId(), shelfId }, { async: true }).fetch();
    return docs.sort(compareItems);
  }

  async addToShelf(shelfId: string, publicationId: string): Promise<ShelfItemDoc | null> {
    if (!this.reading.enabled()) return null;
    const id = shelfItemId(shelfId, publicationId);
    await this.items.ready();
    const existing = await this.items.findOne({ id }, { async: true });
    if (existing) return existing;
    const items = await this.listItems(shelfId);
    const maxIndex = items.reduce((max, item) => Math.max(max, Number(item.position) || 0), 0);
    const stamp = this.clock.stamp();
    const doc: ShelfItemDoc = {
      id,
      userId: this.userId(),
      shelfId,
      publicationId,
      position: positionAt(maxIndex + 1),
      addedAt: stamp.updatedAt,
      version: 0,
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
      deviceId: this.device.id,
      dirty: true,
    };
    await this.putItem(doc);
    await this.sync.enqueue({
      entityType: 'shelfItem',
      entityId: doc.id,
      operation: 'upsert',
      updatedAt: doc.updatedAt,
      hlc: doc.hlc,
      data: { shelfId: doc.shelfId, publicationId: doc.publicationId, position: doc.position, addedAt: doc.addedAt },
    });
    return doc;
  }

  async removeFromShelf(itemId: string): Promise<void> {
    if (!this.reading.enabled()) return;
    await this.items.ready();
    const item = await this.items.findOne({ id: itemId }, { async: true });
    if (!item) return;
    await this.items.removeOne({ id: itemId });
    await this.enqueueItemDelete(item);
  }

  /** Переставляет элементы полки в указанном порядке (drag-and-drop). */
  async reorderShelf(shelfId: string, orderedIds: string[]): Promise<void> {
    if (!this.reading.enabled()) return;
    const items = await this.listItems(shelfId);
    const byId = new Map(items.map((item) => [item.id, item]));
    const finalOrder: ShelfItemDoc[] = [];
    for (const id of orderedIds) {
      const item = byId.get(id);
      if (item) {
        finalOrder.push(item);
        byId.delete(id);
      }
    }
    for (const item of items) {
      if (byId.has(item.id)) finalOrder.push(item);
    }
    for (let index = 0; index < finalOrder.length; index += 1) {
      const item = finalOrder[index];
      const position = positionAt(index + 1);
      if (item.position === position) continue;
      const stamp = this.clock.stamp();
      const updated: ShelfItemDoc = {
        ...item,
        position,
        updatedAt: stamp.updatedAt,
        hlc: stamp.hlc,
        deviceId: this.device.id,
        dirty: true,
      };
      await this.putItem(updated);
      await this.sync.enqueue({
        entityType: 'shelfItem',
        entityId: updated.id,
        operation: 'upsert',
        updatedAt: updated.updatedAt,
        hlc: updated.hlc,
        data: {
          shelfId: updated.shelfId,
          publicationId: updated.publicationId,
          position: updated.position,
          addedAt: updated.addedAt,
        },
      });
    }
  }

  /** Полки, в которых состоит публикация. */
  async membership(publicationId: string): Promise<Set<string>> {
    if (!this.reading.enabled()) return new Set();
    await this.items.ready();
    const docs = await this.items.find({ userId: this.userId(), publicationId }, { async: true }).fetch();
    return new Set(docs.map((doc) => doc.shelfId));
  }

  async setMembership(shelfId: string, publicationId: string, member: boolean): Promise<void> {
    if (member) {
      await this.addToShelf(shelfId, publicationId);
    } else {
      await this.removeFromShelf(shelfItemId(shelfId, publicationId));
    }
  }

  /**
   * Карточки публикаций по ID для локальных элементов полок: онлайн — батч
   * /publications/batch, офлайн/при сбое — из кэша полок и скачанных книг.
   */
  async hydratePublications(ids: string[]): Promise<Map<string, catalog_Publication>> {
    const result = new Map<string, catalog_Publication>();
    if (ids.length === 0) return result;
    if (this.network.online()) {
      for (let start = 0; start < ids.length; start += 200) {
        const chunk = ids.slice(start, start + 200);
        try {
          const response = await firstValueFrom(
            this.publicationsApi.postApiV1PublicationsBatch({
              request: { ids: chunk },
            }),
          );
          for (const publication of response.items ?? []) {
            if (publication.id) result.set(publication.id, publication);
          }
        } catch {
          // Часть карточек не загрузилась — доберём из локального кэша ниже.
        }
      }
    }
    const userId = this.userId();
    for (const id of ids) {
      if (result.has(id)) continue;
      const cached = await this.readingCache.findPublication(userId, id);
      if (cached) result.set(id, cached);
    }
    return result;
  }

  async putShelf(doc: ShelfDoc): Promise<void> {
    const updated = await this.shelves.updateOne({ id: doc.id }, { $set: doc });
    if (updated === 0) {
      try {
        await this.shelves.insert(doc);
      } catch {
        await this.shelves.updateOne({ id: doc.id }, { $set: doc });
      }
    }
  }

  async putItem(doc: ShelfItemDoc): Promise<void> {
    const updated = await this.items.updateOne({ id: doc.id }, { $set: doc });
    if (updated === 0) {
      try {
        await this.items.insert(doc);
      } catch {
        await this.items.updateOne({ id: doc.id }, { $set: doc });
      }
    }
  }

  private async enqueueItemDelete(item: ShelfItemDoc): Promise<void> {
    await this.enqueueDelete('shelfItem', item.id, item.shelfId);
  }

  private async enqueueDelete(
    entityType: 'shelf' | 'shelfItem' | 'smartList',
    entityId: string,
    _extra?: string,
  ): Promise<void> {
    const stamp = this.clock.stamp();
    await this.sync.enqueue({
      entityType,
      entityId,
      operation: 'delete',
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
    });
  }
}

/**
 * Умные списки (M2): правила хранятся локально и синхронизируются, выдача
 * вычисляется сервером; последняя выдача кэшируется для офлайна.
 */
@Injectable({ providedIn: 'root' })
export class SmartListsStore {
  private readonly authStore = inject(AuthStore);
  private readonly device = inject(DeviceService);
  private readonly reading = inject(ReadingStateService);
  private readonly network = inject(NetworkStatus);
  private readonly sync = inject(SyncGateway);
  private readonly clock = inject(SyncClock);
  private readonly lists = createLocalCollection<SmartListDoc>('smartLists');
  private readonly cache = createLocalCollection<SmartListCacheDoc>('smartListCache');

  private userId(): string {
    return this.authStore.user()?.id || 'guest';
  }

  async list(): Promise<SmartListDoc[]> {
    if (!this.reading.enabled()) return [];
    await this.lists.ready();
    const docs = await this.lists.find({ userId: this.userId() }, { async: true }).fetch();
    return docs.slice().sort((a, b) => a.createdAt.localeCompare(b.createdAt) || a.id.localeCompare(b.id));
  }

  async get(id: string): Promise<SmartListDoc | null> {
    await this.lists.ready();
    const doc = await this.lists.findOne({ id }, { async: true });
    return doc && doc.userId === this.userId() ? doc : null;
  }

  async create(name: string, rule: SmartListRule): Promise<SmartListDoc | null> {
    const trimmed = name.trim();
    if (!this.reading.enabled() || !trimmed) return null;
    const stamp = this.clock.stamp();
    const normalized = normalizeSmartListRule(rule);
    const doc: SmartListDoc = {
      id: newLocalId(),
      userId: this.userId(),
      name: trimmed,
      rule: normalized,
      version: 0,
      createdAt: stamp.updatedAt,
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
      deviceId: this.device.id,
      dirty: true,
    };
    await this.putList(doc);
    await this.sync.enqueue({
      entityType: 'smartList',
      entityId: doc.id,
      operation: 'upsert',
      updatedAt: doc.updatedAt,
      hlc: doc.hlc,
      data: { name: doc.name, rule: doc.rule, createdAt: doc.createdAt },
    });
    return doc;
  }

  async update(id: string, patch: { name?: string; rule?: SmartListRule }): Promise<void> {
    const doc = await this.get(id);
    if (!doc) return;
    const name = (patch.name ?? doc.name).trim();
    if (!name) return;
    const stamp = this.clock.stamp();
    const updated: SmartListDoc = {
      ...doc,
      name,
      rule: patch.rule ? normalizeSmartListRule(patch.rule) : doc.rule,
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
      deviceId: this.device.id,
      dirty: true,
    };
    await this.putList(updated);
    await this.sync.enqueue({
      entityType: 'smartList',
      entityId: id,
      operation: 'upsert',
      updatedAt: updated.updatedAt,
      hlc: updated.hlc,
      data: { name: updated.name, rule: updated.rule, createdAt: updated.createdAt },
    });
  }

  async remove(id: string): Promise<void> {
    if (!this.reading.enabled()) return;
    await this.lists.removeOne({ id });
    await this.cache.removeOne({ id: `${this.userId()}:${id}` });
    const stamp = this.clock.stamp();
    await this.sync.enqueue({
      entityType: 'smartList',
      entityId: id,
      operation: 'delete',
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
    });
  }

  /** Выдача списка: онлайн — сервер, офлайн — последний кэш с пометкой. */
  async loadResults(
    listId: string,
    page = 1,
    pageSize = 20,
  ): Promise<{
    items: catalog_Publication[];
    hasMore: boolean;
    nextCursor?: string;
    fromCache: boolean;
  }> {
    const userId = this.userId();
    const cacheId = `${userId}:${listId}`;
    if (this.reading.enabled() && this.network.online()) {
      try {
        const result = await firstValueFrom(
          this.reading.smartListPublications(listId, page, pageSize),
        );
        const items = result.items ?? [];
        const cached: SmartListCacheDoc = {
          id: cacheId,
          userId,
          listId,
          items,
          page,
          pageSize,
          hasMore: result.hasMore ?? false,
          ...(result.nextCursor ? { nextCursor: result.nextCursor } : {}),
          cachedAt: new Date().toISOString(),
        };
        await this.putCache(cached);
        return {
          items,
          hasMore: cached.hasMore,
          ...(cached.nextCursor ? { nextCursor: cached.nextCursor } : {}),
          fromCache: false,
        };
      } catch {
        // Сервер недоступен — показываем последний кэш.
      }
    }
    await this.cache.ready();
    const cached = await this.cache.findOne({ id: cacheId }, { async: true });
    return {
      items: cached?.items ?? [],
      hasMore: false,
      fromCache: true,
    };
  }

  private async putList(doc: SmartListDoc): Promise<void> {
    const updated = await this.lists.updateOne(
      { id: doc.id },
      { $set: doc as unknown as Record<string, unknown> },
    );
    if (updated === 0) {
      try {
        await this.lists.insert(doc);
      } catch {
        await this.lists.updateOne(
          { id: doc.id },
          { $set: doc as unknown as Record<string, unknown> },
        );
      }
    }
  }

  private async putCache(doc: SmartListCacheDoc): Promise<void> {
    const updated = await this.cache.updateOne(
      { id: doc.id },
      { $set: doc as unknown as Record<string, unknown> },
    );
    if (updated === 0) {
      try {
        await this.cache.insert(doc);
      } catch {
        await this.cache.updateOne(
          { id: doc.id },
          { $set: doc as unknown as Record<string, unknown> },
        );
      }
    }
  }
}
