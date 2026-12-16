import { Injectable } from '@angular/core';

const OFFSET_STORAGE_KEY = 'bookcatalog.syncClockOffsetMs';

function readOffset(): number {
  try {
    const raw = globalThis.localStorage?.getItem(OFFSET_STORAGE_KEY);
    const parsed = raw === null ? NaN : Number(raw);
    return Number.isFinite(parsed) ? parsed : 0;
  } catch {
    return 0;
  }
}

/**
 * Часы для LWW-меток синхронизации: поправка к локальным часам по
 * serverTime из ответов pull/push. Нужна, чтобы устройство с уехавшими
 * часами не выигрывало (или не проигрывало) LWW всегда.
 */
@Injectable({ providedIn: 'root' })
export class SyncClock {
  private offsetMs = readOffset();

  /** Запоминает смещение по серверному времени из ответа sync API. */
  observe(serverTime: string | null | undefined): void {
    if (!serverTime) {
      return;
    }
    const serverMs = Date.parse(serverTime);
    if (Number.isNaN(serverMs)) {
      return;
    }
    this.offsetMs = serverMs - Date.now();
    try {
      globalThis.localStorage?.setItem(OFFSET_STORAGE_KEY, String(Math.round(this.offsetMs)));
    } catch {
      // localStorage недоступен — поправка живёт до перезагрузки вкладки.
    }
  }

  /** Текущее серверное время в ISO-формате (для updatedAt/_updatedAt). */
  now(): string {
    return new Date(Date.now() + this.offsetMs).toISOString();
  }

  /** Сброс для тестов. */
  resetForTests(): void {
    this.offsetMs = 0;
    try {
      globalThis.localStorage?.removeItem(OFFSET_STORAGE_KEY);
    } catch {
      // ignore
    }
  }
}
