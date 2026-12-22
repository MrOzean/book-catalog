import { Injectable, signal } from '@angular/core';

/**
 * Политика хранения файлов на устройстве (per-device, localStorage).
 * Заменяет бывший булев флаг autoDownloadOnRead: раздельные правила для
 * книг и комиксов, лимиты авто-кэша, потолок предзагрузки, grace-период
 * вытеснения и ограничение тяжёлых загрузок безлимитной сетью. Хранилище
 * и квота персональны устройству, поэтому синхронизации с сервером нет.
 */

export interface StoragePolicy {
  /** Сохранять книгу в OPFS при открытии в читалке. */
  booksAutoSave: boolean;
  /** Фоном предзагружать следующий том серии после открытия книги. */
  booksPreloadNext: boolean;
  /** Фоном скачивать полный архив комикса при открытии (чтение не блокируется). */
  comicsAutoSave: boolean;
  /** Фоном предзагружать следующий непрочитанный выпуск серии. */
  comicsPreloadNext: boolean;
  /** Лимит авто-кэша книг, МБ (0 — без лимита). Явные загрузки не считаются. */
  autoCacheLimitBooksMb: number;
  /** Лимит авто-кэша комиксов, МБ (0 — без лимита; комиксы по 500+ МБ). */
  autoCacheLimitComicsMb: number;
  /** Не предзагружать файлы крупнее N МБ (0 — без потолка). */
  preloadMaxSizeMb: number;
  /** Не вытеснять авто-кэш моложе N дней с последнего открытия (0 — сразу). */
  evictionGraceDays: number;
  /**
   * Тяжёлые фоновые загрузки (комиксы, предзагрузка) — только по Wi-Fi/ Ethernet
   * и без режима экономии трафика. Эвристика: лимитность Wi-Fi браузер нам не
   * сообщает — блокируем только заведомо платные сети (мобильная, модем,
   * saveData, 2g); лимитный хот-спот под видом Wi-Fi не отличим.
   */
  wifiOnlyHeavy: boolean;
}

export const DEFAULT_STORAGE_POLICY: StoragePolicy = {
  booksAutoSave: false,
  booksPreloadNext: false,
  comicsAutoSave: false,
  comicsPreloadNext: false,
  autoCacheLimitBooksMb: 0,
  autoCacheLimitComicsMb: 2048,
  preloadMaxSizeMb: 150,
  evictionGraceDays: 3,
  wifiOnlyHeavy: true,
};

const POLICY_STORAGE_KEY = 'bookcatalog.storagePolicy.v1';
const LEGACY_AUTO_DOWNLOAD_KEY = 'bookcatalog.reading.autoDownloadOnRead';

/** localStorage может отсутствовать (тесты) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

function clampNonNegative(value: unknown, fallback: number): number {
  const parsed = typeof value === 'number' ? value : Number(value);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : fallback;
}

/** Нормализация числового поля правки: undefined — оставить текущее, иначе ≥0 целое. */
function normalizeNumber(value: number | undefined, current: number): number {
  if (value === undefined) {
    return current;
  }
  return Number.isFinite(value) && value >= 0 ? Math.floor(value) : 0;
}

/** Читает политику из localStorage, мигрируя бывший флаг autoDownloadOnRead. */
function loadPolicy(): StoragePolicy {
  const raw = storage()?.getItem(POLICY_STORAGE_KEY);
  if (raw) {
    try {
      const parsed = JSON.parse(raw) as Partial<StoragePolicy>;
      return {
        ...DEFAULT_STORAGE_POLICY,
        ...Object.fromEntries(
          Object.entries(parsed).filter(([, value]) => value !== undefined),
        ),
        autoCacheLimitBooksMb: clampNonNegative(parsed.autoCacheLimitBooksMb, DEFAULT_STORAGE_POLICY.autoCacheLimitBooksMb),
        autoCacheLimitComicsMb: clampNonNegative(parsed.autoCacheLimitComicsMb, DEFAULT_STORAGE_POLICY.autoCacheLimitComicsMb),
        preloadMaxSizeMb: clampNonNegative(parsed.preloadMaxSizeMb, DEFAULT_STORAGE_POLICY.preloadMaxSizeMb),
        evictionGraceDays: clampNonNegative(parsed.evictionGraceDays, DEFAULT_STORAGE_POLICY.evictionGraceDays),
      };
    } catch {
      // Повреждённый JSON — дефолты.
    }
  }
  // Миграция: бывший булев флаг → autoSave книг. Политика сразу
  // персистится: повторная загрузка не должна проходить миграцию заново.
  const legacy = storage()?.getItem(LEGACY_AUTO_DOWNLOAD_KEY);
  if (legacy !== undefined && legacy !== null) {
    storage()?.removeItem(LEGACY_AUTO_DOWNLOAD_KEY);
    const migrated = {
      ...DEFAULT_STORAGE_POLICY,
      booksAutoSave: legacy === 'true',
    };
    storage()?.setItem(POLICY_STORAGE_KEY, JSON.stringify(migrated));
    return migrated;
  }
  return { ...DEFAULT_STORAGE_POLICY };
}

/** Минимальный срез Network Information API (в стандартном dom lib его нет). */
interface NetworkInformationLike {
  saveData?: boolean;
  effectiveType?: string;
  type?: string;
}

function connectionInfo(): NetworkInformationLike | null {
  const nav = navigator as Navigator & { connection?: NetworkInformationLike };
  return typeof nav === 'undefined' ? null : (nav.connection ?? null);
}

/**
 * Разрешена ли тяжёлая фоновая загрузка текущей сетью. Лимитность Wi-Fi
 * браузер не отдаёт — разрешаем всё, кроме заведомо платного: мобильная
 * сеть/модем (type), режим экономии трафика (saveData) и 2g. Десктопный
 * Chrome type не сообщает — решают saveData/effectiveType.
 */
export function networkAllowsHeavyTransfer(): boolean {
  if (typeof navigator === 'undefined') {
    return true;
  }
  const connection = connectionInfo();
  if (!connection) {
    return true;
  }
  if (connection.saveData === true) {
    return false;
  }
  if (connection.effectiveType === 'slow-2g' || connection.effectiveType === '2g') {
    return false;
  }
  if (
    connection.type === 'cellular' ||
    connection.type === 'bluetooth' ||
    connection.type === 'wimax'
  ) {
    return false;
  }
  return true;
}

/** Лимит авто-кэша вида в байтах; 0 — без лимита. */
export function autoCacheLimitBytes(policy: StoragePolicy, kind: 'books' | 'comics'): number {
  const mb = kind === 'books' ? policy.autoCacheLimitBooksMb : policy.autoCacheLimitComicsMb;
  return mb > 0 ? mb * 1024 * 1024 : 0;
}

/** Потолок размера предзагрузки в байтах; 0 — без потолка. */
export function preloadMaxBytes(policy: StoragePolicy): number {
  return policy.preloadMaxSizeMb > 0 ? policy.preloadMaxSizeMb * 1024 * 1024 : 0;
}

/** Grace-период вытеснения в миллисекундах. */
export function evictionGraceMs(policy: StoragePolicy): number {
  return policy.evictionGraceDays * 24 * 60 * 60 * 1000;
}

@Injectable({ providedIn: 'root' })
export class StoragePolicyService {
  readonly policy = signal<StoragePolicy>(loadPolicy());

  snapshot(): StoragePolicy {
    return this.policy();
  }

  update(patch: Partial<StoragePolicy>): void {
    const next: StoragePolicy = {
      ...this.policy(),
      ...patch,
      autoCacheLimitBooksMb: normalizeNumber(patch.autoCacheLimitBooksMb, this.policy().autoCacheLimitBooksMb),
      autoCacheLimitComicsMb: normalizeNumber(patch.autoCacheLimitComicsMb, this.policy().autoCacheLimitComicsMb),
      preloadMaxSizeMb: normalizeNumber(patch.preloadMaxSizeMb, this.policy().preloadMaxSizeMb),
      evictionGraceDays: normalizeNumber(patch.evictionGraceDays, this.policy().evictionGraceDays),
    };
    storage()?.setItem(POLICY_STORAGE_KEY, JSON.stringify(next));
    this.policy.set(next);
  }
}
