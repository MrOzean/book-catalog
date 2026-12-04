import { Injectable, signal } from '@angular/core';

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
  'hideRead'
] as const;

export type QuickFilterKey = (typeof QUICK_FILTER_KEYS)[number];

/** Фильтры, видимые на панели по умолчанию (до настройки пользователем). */
const DEFAULT_QUICK_FILTERS: QuickFilterKey[] = ['language', 'availability'];

const QUICK_STORAGE_KEY = 'bookcatalog.catalog.quickFilters';
const INFINITE_STORAGE_KEY = 'bookcatalog.catalog.infiniteScroll';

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
 * Предпочтения каталога: набор быстрых фильтров панели и режим листания
 * (пейджер / бесконечная лента). Хранятся в localStorage, позже переедут
 * в профиль пользователя на сервере (как плотность таблиц).
 */
@Injectable({ providedIn: 'root' })
export class CatalogPrefs {
  readonly quickFilters = signal<QuickFilterKey[]>(loadQuickFilters());
  readonly infiniteScroll = signal<boolean>(loadInfiniteScroll());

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
}
