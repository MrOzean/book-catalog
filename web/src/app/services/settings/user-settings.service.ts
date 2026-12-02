import { Injectable, inject } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { Collection, DefaultDataAdapter } from '@signaldb/core';
import angularReactivityAdapter from '@signaldb/angular';
import prepareIndexedDB from '@signaldb/indexeddb';

import { AuthService } from '@app/api/generated/services/AuthService';
import { AuthStore } from '@app/services/auth/auth-store';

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
  // В тестах (jsdom) IndexedDB нет — коллекция работает в памяти.
  const storage =
    typeof indexedDB === 'undefined'
      ? undefined
      : prepareIndexedDB({
          databaseName: 'bookcatalog',
          version: 1,
          schema: { settings: [] }
        })<SettingsDoc, string>('settings');
  const dataAdapter = new DefaultDataAdapter({
    storage: () => storage,
    // Сбой персистентности не должен ронять приложение: живём в памяти.
    onError: () => undefined
  });
  return new Collection<SettingsDoc, string>('settings', dataAdapter, {
    reactivity: angularReactivityAdapter
  });
}

function timestampOf(data: Record<string, unknown>): string {
  const value = data[META_UPDATED_AT];
  return typeof value === 'string' ? value : '';
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

@Injectable({ providedIn: 'root' })
export class UserSettingsService {
  private readonly authService = inject(AuthService);
  private readonly authStore = inject(AuthStore);
  private readonly collection = createCollection();

  /** Для кого документ синхронизирован: защита от повторных GET и чужих данных. */
  private loadedFor: string | null = null;
  private pushTimer: ReturnType<typeof setTimeout> | null = null;
  private pushing = false;

  constructor() {
    // Возврат сети — повод немедленно дожать отложенные изменения.
    if (typeof window !== 'undefined') {
      window.addEventListener('online', () => {
        void this.docOf(this.loadedFor ?? '').then((doc) => {
          if (doc?.dirty) {
            this.schedulePush(0);
          }
        });
      });
    }
  }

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
      if (server && timestampOf(server) > timestampOf(local.data)) {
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

  /** Сохранённый в профиле язык интерфейса (ui.language), если есть. */
  async uiLanguage(): Promise<string | null> {
    const data = (await this.docOf(this.currentUserId()))?.data;
    if (data && isRecord(data['ui']) && typeof data['ui']['language'] === 'string') {
      return data['ui']['language'];
    }
    return null;
  }

  /**
   * Сохраняет язык интерфейса: локально — мгновенно (SignalDB пишет в
   * IndexedDB сам), на сервер — фоном с debounce.
   */
  async saveUiLanguage(lang: string): Promise<void> {
    if (!this.canPersist()) {
      return;
    }
    const userId = this.currentUserId();
    const current = (await this.docOf(userId))?.data ?? {};
    const ui = isRecord(current['ui']) ? current['ui'] : {};
    const next = {
      ...current,
      ui: { ...ui, language: lang },
      [META_UPDATED_AT]: new Date().toISOString()
    };
    await this.putLocal(userId, next, true);
    this.schedulePush(SETTINGS_PUSH_DEBOUNCE_MS);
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

  /** Фоновая отправка документа на сервер; при сбое — повтор по таймеру. */
  private async push(): Promise<void> {
    const userId = this.loadedFor;
    if (!userId || !this.canPersist() || this.pushing) {
      return;
    }
    const local = await this.docOf(userId);
    if (!local?.dirty) {
      return;
    }
    this.pushing = true;
    try {
      await firstValueFrom(this.authService.putApiV1Settings({ settings: local.data }));
      const fresh = await this.docOf(userId);
      if (fresh && timestampOf(fresh.data) === timestampOf(local.data)) {
        await this.collection.updateOne({ id: userId }, { $set: { dirty: false } });
      } else {
        // За время push документ изменился — отправляем свежую версию.
        this.schedulePush(SETTINGS_PUSH_DEBOUNCE_MS);
      }
    } catch {
      this.schedulePush(SETTINGS_PUSH_RETRY_MS);
    } finally {
      this.pushing = false;
    }
  }
}
