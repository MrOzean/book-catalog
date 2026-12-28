import type { ParamMap } from '@angular/router';

import type { ShelfStatus } from '@app/services/reading/reading.service';

/** Вкладки «Моего чтения»: полки по статусам, личные полки, умные списки, история и скачанные книги. */
export type ReadingTab = ShelfStatus | 'shelves' | 'smartLists' | 'history' | 'downloads';

/** Вкладки с серверной лентой книг (статусы и история). */
export type ReadingFeedTab = ShelfStatus | 'history';
/** Режим статусной полки «Моего чтения»: публикации (книги/выпуски) или серии комиксов. */
export type ReadingScope = 'books' | 'series';

export const READING_TABS: readonly ReadingTab[] = [
  'reading',
  'want',
  'done',
  'shelves',
  'smartLists',
  'history',
  'downloads'
];

export function isFeedTab(tab: ReadingTab): tab is ReadingFeedTab {
  return tab === 'reading' || tab === 'want' || tab === 'done' || tab === 'history';
}

/** Полки по статусам чтения — единственные вкладки с поисковым запросом q в URL. */
export function isStatusShelfTab(tab: ReadingTab): boolean {
  return tab === 'reading' || tab === 'want' || tab === 'done';
}

/** Состояние страницы из query-параметров (?tab=&page=&shelf=&list=&q=) — постоянные ссылки. */
export interface ReadingQuery {
  tab: ReadingTab;
  page: number;
  /** Выбранная личная полка на вкладке shelves. */
  shelf: string;
  /** Выбранный умный список на вкладке smartLists. */
  list: string;
  /** Поисковый запрос на статусных полках (reading/want/done); на остальных вкладках пусто. */
  q: string;
  /** Переключатель «Книги / Серии» на статусных вкладках (на остальных вкладках всегда books). */
  scope: ReadingScope;
}

export function parseReadingQuery(params: ParamMap): ReadingQuery {
  const tab = params.get('tab') as ReadingTab | null;
  const page = Number(params.get('page'));
  const resolvedTab = tab && READING_TABS.includes(tab) ? tab : 'reading';
  return {
    tab: resolvedTab,
    page: Number.isInteger(page) && page > 0 ? page : 1,
    shelf: resolvedTab === 'shelves' ? (params.get('shelf') ?? '') : '',
    list: resolvedTab === 'smartLists' ? (params.get('list') ?? '') : '',
    q: isStatusShelfTab(resolvedTab) ? (params.get('q') ?? '').trim() : '',
    scope: isStatusShelfTab(resolvedTab) && params.get('scope') === 'series' ? 'series' : 'books'
  };
}

export function readingQueryToParams(query: ReadingQuery): Record<string, string> {
  const params: Record<string, string> = {};
  if (query.tab !== 'reading') {
    params['tab'] = query.tab;
  }
  const pageRelevant =
    query.tab !== 'shelves' &&
    query.tab !== 'downloads' &&
    (query.tab !== 'smartLists' || !!query.list);
  if (pageRelevant && query.page > 1) {
    params['page'] = String(query.page);
  }
  if (query.tab === 'shelves' && query.shelf) {
    params['shelf'] = query.shelf;
  }
  if (query.tab === 'smartLists' && query.list) {
    params['list'] = query.list;
  }
  if (isStatusShelfTab(query.tab) && query.q) {
    params['q'] = query.q;
  }
  if (isStatusShelfTab(query.tab) && query.scope === 'series') {
    params['scope'] = 'series';
  }
  return params;
}
