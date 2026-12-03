import { Injectable } from '@angular/core';

/**
 * Идентичность и класс текущего устройства.
 *
 * Идентичность (id/name) нужна per-device данным (настройки читалки, позиции
 * чтения) и будущему sync M3: серверный ключ настроек станет
 * (userId, deviceId), origin-device в журнале изменений — подавлением эха.
 * Позже здесь же появятся экран «Мои устройства» и KOSync.
 *
 * Класс устройства (formFactor/touch) — для дефолтов и данных. Адаптивная
 * вёрстка остаётся на CSS-медиазапросах: viewport меняется, класс — нет.
 * e-ink по UA надёжно не определяется — для него в M7 отдельный /ebook.
 */

export type DeviceFormFactor = 'desktop' | 'mobile' | 'tablet';

export const DEVICE_ID_STORAGE_KEY = 'bookcatalog.deviceId';

/** localStorage может отсутствовать (тесты) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

/** UUID v4 через getRandomValues — fallback, если нет crypto.randomUUID. */
function randomUuid(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  bytes[6] = (bytes[6] & 0x0f) | 0x40;
  bytes[8] = (bytes[8] & 0x3f) | 0x80;
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

/**
 * Стабильный id устройства (этого браузера/профиля): генерируется один раз.
 * Потеря localStorage (чистка site data, инкогнито) = новое устройство —
 * это корректная семантика. localStorage, а не IndexedDB: id нужен синхронно
 * и до инициализации локальной БД.
 */
export function resolveDeviceId(): string {
  const saved = storage()?.getItem(DEVICE_ID_STORAGE_KEY);
  if (saved) {
    return saved;
  }
  const id = randomUuid();
  storage()?.setItem(DEVICE_ID_STORAGE_KEY, id);
  return id;
}

/**
 * «Браузер · ОС» из UA-строки. Своя компактная эвристика вместо тяжёлого
 * UA-парсера; порядок проверок браузеров важен (Edge ⊃ Chrome ⊃ Safari).
 * Имена — локаль-нейтральные бренды (как в UA-мире): имя устройства
 * хранится в документах и поедет в sync, язык UI при этом может смениться.
 * При необходимости точности позже добавим navigator.userAgentData.
 */
export function detectDeviceName(userAgent: string, touch: boolean): string {
  const browser = detectBrowser(userAgent);
  const os = detectOs(userAgent, touch);
  return os ? `${browser} · ${os}` : browser;
}

function detectBrowser(ua: string): string {
  if (/\bEdg(e|A|iOS)?\//.test(ua)) {
    return 'Edge';
  }
  if (/\bOPR\/|\bOpera\//.test(ua)) {
    return 'Opera';
  }
  if (/\bYaBrowser\//.test(ua)) {
    return 'Yandex Browser';
  }
  if (/\bSamsungBrowser\//.test(ua)) {
    return 'Samsung Internet';
  }
  if (/\bFirefox\/|\bFxiOS\//.test(ua)) {
    return 'Firefox';
  }
  if (/\bChrome\/|\bCriOS\//.test(ua)) {
    return 'Chrome';
  }
  if (/\bVersion\/[\d.]+.*Safari\//.test(ua)) {
    return 'Safari';
  }
  return 'Browser';
}

function detectOs(ua: string, touch: boolean): string {
  if (/\bWindows NT\b/.test(ua)) {
    return 'Windows';
  }
  if (/\bAndroid\b/.test(ua)) {
    return 'Android';
  }
  if (/\biPhone\b/.test(ua)) {
    return 'iPhone';
  }
  if (/\biPad\b/.test(ua)) {
    return 'iPad';
  }
  // iPadOS 13+ маскируется под macOS (Macintosh UA); тач выдаёт планшет.
  if (/\bMacintosh\b|\bMac OS X\b/.test(ua)) {
    return touch ? 'iPad' : 'macOS';
  }
  if (/\bCrOS\b/.test(ua)) {
    return 'ChromeOS';
  }
  if (/\bLinux\b/.test(ua)) {
    return 'Linux';
  }
  return '';
}

/** Класс устройства по UA; неизвестный UA с тачем считаем планшетом. */
export function detectFormFactor(ua: string, touch: boolean): DeviceFormFactor {
  if (/\bAndroid\b/.test(ua)) {
    return /\bMobile\b/.test(ua) ? 'mobile' : 'tablet';
  }
  if (/\biPhone\b|\biPod\b/.test(ua)) {
    return 'mobile';
  }
  if (/\biPad\b/.test(ua)) {
    return 'tablet';
  }
  if (/\bMacintosh\b|\bMac OS X\b/.test(ua)) {
    return touch ? 'tablet' : 'desktop';
  }
  return touch ? 'tablet' : 'desktop';
}

@Injectable({ providedIn: 'root' })
export class DeviceService {
  /** Стабильный id устройства (браузера/профиля). */
  readonly id = resolveDeviceId();
  /** Человекочитаемое имя «браузер · ОС» — для UI устройств и sync. */
  readonly name: string;
  readonly formFactor: DeviceFormFactor;
  readonly touch: boolean;

  constructor() {
    const ua = typeof navigator !== 'undefined' ? navigator.userAgent : '';
    this.touch = typeof navigator !== 'undefined' && navigator.maxTouchPoints > 0;
    this.formFactor = detectFormFactor(ua, this.touch);
    this.name = detectDeviceName(ua, this.touch);
  }
}
