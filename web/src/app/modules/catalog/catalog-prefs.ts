import { Injectable, signal } from '@angular/core';

import { detectFormFactor } from '@app/services/device/device.service';

/** Быстрые фильтры панели каталога — настраиваемое подмножество всех фильтров. */
export const QUICK_FILTER_KEYS = [
  'library',
  'format',
  'availability',
  'language',
  'author',
  'series',
  'genre',
  'keyword',
  'isbn',
  'year',
  'rating',
  'hideDuplicates',
  'hideRead',
  'readingStatus'
] as const;

export type QuickFilterKey = (typeof QUICK_FILTER_KEYS)[number];

/** Фильтры, видимые на панели по умолчанию (до настройки пользователем). */
const DEFAULT_QUICK_FILTERS: QuickFilterKey[] = ['language', 'availability'];

const QUICK_STORAGE_KEY = 'bookcatalog.catalog.quickFilters';
const INFINITE_STORAGE_KEY = 'bookcatalog.catalog.infiniteScroll';
const COMPACT_STORAGE_KEY = 'bookcatalog.catalog.compactPanel';
const LIST_VIEW_STORAGE_KEY = 'bookcatalog.catalog.listView';

/** localStorage может отсутствовать (тесты) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

/** Сохранённый набор быстрых фильтров; битое/пустое значение — дефолт. */
function loadQuickFilters(): QuickFilterKey[] {
  const raw = storage()?.getItem(QUICK_STORAGE_KEY);
  if (!raw) {
    return [...DEFAULT_QUICK_FILTERS];
  }
  try {
    const value: unknown = JSON.parse(raw);
    if (!Array.isArray(value)) {
      return [...DEFAULT_QUICK_FILTERS];
    }
    // Только известные ключи и в каноническом порядке.
    return QUICK_FILTER_KEYS.filter((key) => value.includes(key));
  } catch {
    return [...DEFAULT_QUICK_FILTERS];
  }
}

function loadInfiniteScroll(): boolean {
  return storage()?.getItem(INFINITE_STORAGE_KEY) === 'true';
}

/**
 * Дефолт компактной панели — телефон. DeviceService не инжектим: prefs
 * создают и вне DI-контекста (тесты), а detectFormFactor — чистая функция.
 */
function defaultCompactPanel(): boolean {
  const ua = typeof navigator !== 'undefined' ? navigator.userAgent : '';
  const touch = typeof navigator !== 'undefined' && navigator.maxTouchPoints > 0;
  return detectFormFactor(ua, touch) === 'mobile';
}

/** Сохранённый выбор компактной панели; нет записи — дефолт по устройству. */
function loadCompactPanel(): boolean {
  const raw = storage()?.getItem(COMPACT_STORAGE_KEY);
  return raw === null || raw === undefined ? defaultCompactPanel() : raw === 'true';
}

/** Сохранённый вид каталога; нет записи — сетка карточек. */
function loadListView(): boolean {
  return storage()?.getItem(LIST_VIEW_STORAGE_KEY) === 'true';
}

/**
 * Предпочтения каталога: набор быстрых фильтров панели, режим листания
 * (пейджер / бесконечная лента) и вид списка (сетка карточек / широкие
 * карточки списком). Хранятся в localStorage, позже переедут
 * в профиль пользователя на сервере (как плотность таблиц).
 */
@Injectable({ providedIn: 'root' })
export class CatalogPrefs {
  readonly quickFilters = signal<QuickFilterKey[]>(loadQuickFilters());
  readonly infiniteScroll = signal<boolean>(loadInfiniteScroll());
  /** Компактная панель (всё в одну строку); дефолт — телефон. */
  readonly compactPanel = signal<boolean>(loadCompactPanel());
  /** Вид каталога: false — сетка карточек, true — список широких карточек. */
  readonly listView = signal<boolean>(loadListView());

  setQuickFilters(filters: QuickFilterKey[]): void {
    storage()?.setItem(QUICK_STORAGE_KEY, JSON.stringify(filters));
    this.quickFilters.set(filters);
  }

  toggleQuickFilter(key: QuickFilterKey, checked: boolean): void {
    const current = this.quickFilters();
    const next = checked ? [...current, key] : current.filter((item) => item !== key);
    this.setQuickFilters(QUICK_FILTER_KEYS.filter((item) => next.includes(item)));
  }

  setInfiniteScroll(value: boolean): void {
    storage()?.setItem(INFINITE_STORAGE_KEY, String(value));
    this.infiniteScroll.set(value);
  }

  setCompactPanel(value: boolean): void {
    storage()?.setItem(COMPACT_STORAGE_KEY, String(value));
    this.compactPanel.set(value);
  }

  setListView(value: boolean): void {
    storage()?.setItem(LIST_VIEW_STORAGE_KEY, String(value));
    this.listView.set(value);
  }
}
