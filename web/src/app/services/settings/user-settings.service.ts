import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { Collection } from '@signaldb/core';

import { AuthService } from '@app/api/generated/services/AuthService';
import { AuthStore } from '@app/services/auth/auth-store';
import { createLocalCollection } from '@app/services/local-db';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { compareHlc, SyncClock } from '@app/services/sync/sync-clock.service';

/**
 * Персональные настройки пользователя: единый JSON-документ (язык интерфейса,
 * позже настройки читалки). Локальная копия живёт в SignalDB-коллекции с
 * write-through в IndexedDB — изменения применяются мгновенно и переживают
 * перезапуск, а на сервер уезжают фоном (debounce + retry + flush по online).
 * Отметка `_updatedAt` едет внутри документа: сервер хранит его как есть,
 * поэтому конфликт решается last-writer-wins без отдельного протокола.
 * Это первая ступень sync-архитектуры M3; полноценный cursor-based sync
 * заменит ручной push позже.
 */

/** Ключ отметки времени внутри JSON-документа настроек. */
const META_UPDATED_AT = '_updatedAt';
/** Ключ HLC-метки внутри JSON-документа настроек. */
const META_HLC = '_hlc';

/** Пауза перед фоновой отправкой: серия правок схлопывается в один PUT. */
export const SETTINGS_PUSH_DEBOUNCE_MS = 500;
/** Повтор после неудачной отправки (офлайн, 5xx). */
export const SETTINGS_PUSH_RETRY_MS = 10_000;

/** Документ коллекции: настройки одного пользователя. */
interface SettingsDoc {
  /** userId — первичный ключ, документ на пользователя. */
  id: string;
  /** JSON-документ настроек ровно в том виде, в каком он хранится на сервере. */
  data: Record<string, unknown>;
  /** Есть локальные изменения, не подтверждённые сервером. */
  dirty: boolean;
}

function createCollection(): Collection<SettingsDoc, string> {
  // Стор 'settings' общей локальной БД (см. local-db.ts).
  return createLocalCollection<SettingsDoc>('settings');
}

function timestampOf(data: Record<string, unknown>): string {
  const value = data[META_UPDATED_AT];
  return typeof value === 'string' ? value : '';
}

function hlcOf(data: Record<string, unknown>): string {
  const value = data[META_HLC];
  return typeof value === 'string' ? value : '';
}

/** Сравнение документов: HLC, fallback на _updatedAt. */
export function compareSettingsDocs(
  left: Record<string, unknown>,
  right: Record<string, unknown>,
): number {
  const hlcOrder = compareHlc(hlcOf(left), hlcOf(right));
  if (hlcOrder !== null) {
    return hlcOrder;
  }
  const leftTime = timestampOf(left);
  const rightTime = timestampOf(right);
  return leftTime < rightTime ? -1 : leftTime > rightTime ? 1 : 0;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

@Injectable({ providedIn: 'root' })
export class UserSettingsService {
  private readonly authService = inject(AuthService);
  private readonly authStore = inject(AuthStore);
  private readonly sync = inject(SyncGateway);
  private readonly clock = inject(SyncClock);
  private readonly collection = createCollection();

  /** Для кого документ синхронизирован: защита от повторных GET и чужих данных. */
  private loadedFor: string | null = null;
  private pushTimer: ReturnType<typeof setTimeout> | null = null;
  private pushing = false;

  /** Персистить настройки можно только для реального (не open mode) пользователя. */
  private canPersist(): boolean {
    return this.authStore.state() === 'authenticated' && !this.authStore.isOpenMode();
  }

  private currentUserId(): string {
    return this.authStore.user()?.id ?? '';
  }

  /** Синхронное чтение вне reactive scope в SignalDB v2 запрещено — только async. */
  private async docOf(userId: string): Promise<SettingsDoc | undefined> {
    return userId ? this.collection.findOne({ id: userId }, { async: true }) : undefined;
  }

  /**
   * Загружает настройки: сначала локальную копию (IndexedDB), затем сверяет с
   * сервером по `_updatedAt`. Неподтверждённые локальные изменения не
   * затираются — они дожимаются фоновым push.
   */
  async load(): Promise<void> {
    if (!this.canPersist()) {
      return;
    }
    const userId = this.currentUserId();
    if (this.loadedFor === userId) {
      return;
    }
    await this.collection.ready();
    this.loadedFor = userId;

    let server: Record<string, unknown> | null = null;
    try {
      const doc = await firstValueFrom(this.authService.getApiV1Settings());
      server = isRecord(doc) ? doc : {};
    } catch {
      // Сеть/сервер недоступны — работаем на локальной копии.
    }

    const local = await this.docOf(userId);
    if (local?.dirty) {
      if (server && compareSettingsDocs(server, local.data) > 0) {
        // Серверная копия новее (другое устройство): last-writer-wins.
        await this.putLocal(userId, server, false);
      } else {
        this.schedulePush(0);
      }
      return;
    }
    if (server) {
      await this.putLocal(userId, server, false);
    }
  }

  /** Значение UI-настройки из документа настроек (ui.<key>), если есть. */
  async uiSetting(key: string): Promise<unknown> {
    const data = (await this.docOf(this.currentUserId()))?.data;
    if (data && isRecord(data['ui']) && key in data['ui']) {
      return data['ui'][key];
    }
    return undefined;
  }

  /** Сохранённый в профиле язык интерфейса (ui.language), если есть. */
  async uiLanguage(): Promise<string | null> {
    const language = await this.uiSetting('language');
    return typeof language === 'string' ? language : null;
  }

  /**
   * Сохраняет UI-настройку (ui.<key>): локально — мгновенно (SignalDB пишет в
   * IndexedDB сам), на сервер — фоном с debounce.
   */
  async saveUiSetting(key: string, value: unknown): Promise<void> {
    if (!this.canPersist()) {
      return;
    }
    const userId = this.currentUserId();
    const current = (await this.docOf(userId))?.data ?? {};
    const ui = isRecord(current['ui']) ? current['ui'] : {};
    const stamp = this.clock.stamp();
    const next = {
      ...current,
      ui: { ...ui, [key]: value },
      [META_UPDATED_AT]: stamp.updatedAt,
      [META_HLC]: stamp.hlc,
    };
    await this.putLocal(userId, next, true);
    await this.enqueuePush(userId);
  }

  /** Сохраняет язык интерфейса (ui.language). */
  async saveUiLanguage(lang: string): Promise<void> {
    await this.saveUiSetting('language', lang);
  }

  /** Применяет настройки, полученные SyncGateway от другого устройства. */
  async applyRemoteSettings(userId: string, data: Record<string, unknown>): Promise<void> {
    if (this.loadedFor !== userId) {
      return;
    }
    const local = await this.docOf(userId);
    if (local?.dirty && compareSettingsDocs(local.data, data) > 0) {
      return;
    }
    await this.putLocal(userId, data, false);
  }

  private async enqueuePush(userId: string): Promise<void> {
    const doc = await this.docOf(userId);
    if (!doc?.dirty) {
      return;
    }
    await this.sync.enqueue({
      entityType: 'settings',
      entityId: userId,
      operation: 'upsert',
      updatedAt: timestampOf(doc.data) || this.clock.now(),
      ...(hlcOf(doc.data) ? { hlc: hlcOf(doc.data) } : {}),
      data: doc.data
    });
  }

  /** Сброс при logout: документы per-user и остаются офлайн-кэшем. */
  reset(): void {
    this.loadedFor = null;
    if (this.pushTimer !== null) {
      clearTimeout(this.pushTimer);
      this.pushTimer = null;
    }
  }

  private async putLocal(userId: string, data: Record<string, unknown>, dirty: boolean): Promise<void> {
    // upsert в SignalDB v2 не создаёт документ из селектора — update, а при
    // отсутствии insert. Гонка load/save (параллельные insert) безопасна:
    // проигравший повторяет update.
    const updated = await this.collection.updateOne({ id: userId }, { $set: { data, dirty } });
    if (updated === 0) {
      try {
        await this.collection.insert({ id: userId, data, dirty });
      } catch {
        await this.collection.updateOne({ id: userId }, { $set: { data, dirty } });
      }
    }
  }

  private schedulePush(delay: number): void {
    if (this.pushTimer !== null) {
      clearTimeout(this.pushTimer);
    }
    this.pushTimer = setTimeout(() => {
      this.pushTimer = null;
      void this.push();
    }, delay);
  }

  /** Фоновая отправка документа через общий SyncGateway. */
  private async push(): Promise<void> {
    const userId = this.loadedFor;
    if (!userId || !this.canPersist() || this.pushing) {
      return;
    }
    this.pushing = true;
    try {
      await this.enqueuePush(userId);
      await this.sync.syncNow();
    } finally {
      this.pushing = false;
    }
  }
}
