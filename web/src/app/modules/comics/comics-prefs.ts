import { Injectable, signal } from '@angular/core';

import { detectFormFactor } from '@app/services/device/device.service';

/** Быстрые фильтры панели комиксов — настраиваемое подмножество всех фильтров. */
export const COMIC_QUICK_FILTER_KEYS = [
  'library',
  'medium',
  'readingStatus',
  'seriesStatus',
  'year',
  'hideRead',
  'specialOnly',
  'publisher',
  'imprint',
  'ageRating',
  'comicFormat',
  'storyArc',
  'readingDirection',
  'issueKind',
  'writer',
  'artist',
  'inker',
  'colorist',
  'letterer',
  'editor',
  'translator',
  'character',
  'team',
  'location',
] as const;

export type ComicQuickFilterKey = (typeof COMIC_QUICK_FILTER_KEYS)[number];

/** Быстрые фильтры панели по умолчанию (до настройки пользователем). */
export const DEFAULT_COMIC_QUICK_FILTERS: readonly ComicQuickFilterKey[] = ['medium', 'hideRead'];

/** Вид выдачи каталога комиксов: плитка, широкий список или плотные строки. */
export type ComicsCardLayout = 'grid' | 'list' | 'compact';

const QUICK_STORAGE_KEY = 'bookcatalog.comics.quickFilters';
const INFINITE_STORAGE_KEY = 'bookcatalog.comics.infiniteScroll';
const COMPACT_STORAGE_KEY = 'bookcatalog.comics.compactPanel';
const CARD_LAYOUT_STORAGE_KEY = 'bookcatalog.comics.cardLayout';

/** localStorage может отсутствовать (тесты) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

/** Сохранённый набор быстрых фильтров; битое/пустое значение — дефолт. */
function loadQuickFilters(): ComicQuickFilterKey[] {
  const raw = storage()?.getItem(QUICK_STORAGE_KEY);
  if (!raw) {
    return [...DEFAULT_COMIC_QUICK_FILTERS];
  }
  try {
    const value: unknown = JSON.parse(raw);
    if (!Array.isArray(value)) {
      return [...DEFAULT_COMIC_QUICK_FILTERS];
    }
    return COMIC_QUICK_FILTER_KEYS.filter((key) => value.includes(key));
  } catch {
    return [...DEFAULT_COMIC_QUICK_FILTERS];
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

function loadCompactPanel(): boolean {
  const raw = storage()?.getItem(COMPACT_STORAGE_KEY);
  return raw === null || raw === undefined ? defaultCompactPanel() : raw === 'true';
}

/** Сохранённый вид выдачи; нет записи или неизвестное значение — сетка. */
function loadCardLayout(): ComicsCardLayout {
  const raw = storage()?.getItem(CARD_LAYOUT_STORAGE_KEY);
  return raw === 'list' || raw === 'compact' ? raw : 'grid';
}

/**
 * Предпочтения каталога комиксов: быстрые фильтры панели, режим листания
 * (пейджер / бесконечная лента), компактная панель и вид выдачи. Хранятся
 * в localStorage per-device (как CatalogPrefs).
 */
@Injectable({ providedIn: 'root' })
export class ComicsPrefs {
  readonly quickFilters = signal<ComicQuickFilterKey[]>(loadQuickFilters());
  readonly infiniteScroll = signal<boolean>(loadInfiniteScroll());
  readonly compactPanel = signal<boolean>(loadCompactPanel());
  readonly cardLayout = signal<ComicsCardLayout>(loadCardLayout());

  setQuickFilters(filters: ComicQuickFilterKey[]): void {
    storage()?.setItem(QUICK_STORAGE_KEY, JSON.stringify(filters));
    this.quickFilters.set(filters);
  }

  toggleQuickFilter(key: ComicQuickFilterKey, checked: boolean): void {
    const current = this.quickFilters();
    const next = checked ? [...current, key] : current.filter((item) => item !== key);
    this.setQuickFilters(COMIC_QUICK_FILTER_KEYS.filter((item) => next.includes(item)));
  }

  setInfiniteScroll(value: boolean): void {
    storage()?.setItem(INFINITE_STORAGE_KEY, String(value));
    this.infiniteScroll.set(value);
  }

  setCompactPanel(value: boolean): void {
    storage()?.setItem(COMPACT_STORAGE_KEY, String(value));
    this.compactPanel.set(value);
  }

  setCardLayout(value: ComicsCardLayout): void {
    storage()?.setItem(CARD_LAYOUT_STORAGE_KEY, value);
    this.cardLayout.set(value);
  }
}
