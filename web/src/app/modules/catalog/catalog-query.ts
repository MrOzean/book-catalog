import { ParamMap } from '@angular/router';

/** Состояние каталога, полностью описанное query-параметрами URL (постоянные ссылки). */
export interface CatalogQuery {
  q: string;
  libraryId: string;
  format: '' | 'fb2' | 'epub';
  availability: '' | 'available' | 'missing';
  language: string;
  author: string;
  series: string;
  genre: string;
  keyword: string;
  isbn: string;
  /** Год издания, 0 — без фильтра. */
  year: number;
  /** Минимальный рейтинг (0–10), 0 — без фильтра. */
  ratingMin: number;
  sort: 'title' | 'createdAt' | 'relevance';
  order: 'asc' | 'desc';
  page: number;
  hideDuplicates: boolean;
}

export const DEFAULT_CATALOG_QUERY: CatalogQuery = {
  q: '',
  libraryId: '',
  format: '',
  availability: '',
  language: '',
  author: '',
  series: '',
  genre: '',
  keyword: '',
  isbn: '',
  year: 0,
  ratingMin: 0,
  sort: 'title',
  order: 'asc',
  page: 1,
  hideDuplicates: false
};

export function parseCatalogQuery(params: ParamMap): CatalogQuery {
  const q = params.get('q')?.trim() ?? '';
  const format = params.get('format');
  const availability = params.get('availability');
  const sort = params.get('sort');
  const order = params.get('order');
  const page = Number(params.get('page'));

  // Без явного sort текстовый поиск ранжируется по релевантности, пустой
  // каталог — по названию. Явный выбор пользователя (sort в URL) важнее.
  const effectiveSort =
    sort === 'title' || sort === 'createdAt' || sort === 'relevance' ? sort : q ? 'relevance' : 'title';

  return {
    q,
    libraryId: params.get('libraryId') ?? '',
    format: format === 'fb2' || format === 'epub' ? format : '',
    availability: availability === 'available' || availability === 'missing' ? availability : '',
    language: params.get('language') ?? '',
    author: params.get('author') ?? '',
    series: params.get('series') ?? '',
    genre: params.get('genre') ?? '',
    keyword: params.get('keyword') ?? '',
    isbn: params.get('isbn') ?? '',
    year: parseNonNegativeInt(params.get('year')),
    ratingMin: parseRatingMin(params.get('ratingMin')),
    sort: effectiveSort,
    // Релевантность всегда по убыванию скора — другого направления у неё нет.
    order: effectiveSort === 'relevance' ? 'desc' : order === 'desc' ? 'desc' : 'asc',
    page: Number.isInteger(page) && page > 1 ? page : 1,
    hideDuplicates: params.get('hideDuplicates') === 'true'
  };
}

/** Неотрицательное целое из строки; пусто/невалидно → 0 (без фильтра). */
function parseNonNegativeInt(raw: string | null): number {
  if (raw === null || raw.trim() === '') {
    return 0;
  }
  const value = Number(raw);
  return Number.isInteger(value) && value >= 0 ? value : 0;
}

/** ratingMin ограничен диапазоном 1–10; 0 — «без фильтра». */
function parseRatingMin(raw: string | null): number {
  const value = parseNonNegativeInt(raw);
  return value >= 1 && value <= 10 ? value : 0;
}

export type FilterChipKey = 'author' | 'series' | 'genre' | 'language' | 'keyword' | 'isbn' | 'year' | 'ratingMin';

export interface FilterChip {
  key: FilterChipKey;
  value: string;
}

/** Активные строковые фильтры, отображаемые чипсами над результатами. Подписи — ключи `filter.<key>`. */
export function activeFilterChips(query: CatalogQuery): FilterChip[] {
  const chips: FilterChip[] = [];
  if (query.author) {
    chips.push({ key: 'author', value: query.author });
  }
  if (query.series) {
    chips.push({ key: 'series', value: query.series });
  }
  if (query.genre) {
    chips.push({ key: 'genre', value: query.genre });
  }
  if (query.language) {
    chips.push({ key: 'language', value: query.language });
  }
  if (query.keyword) {
    chips.push({ key: 'keyword', value: query.keyword });
  }
  if (query.isbn) {
    chips.push({ key: 'isbn', value: query.isbn });
  }
  if (query.year > 0) {
    chips.push({ key: 'year', value: String(query.year) });
  }
  if (query.ratingMin > 0) {
    chips.push({ key: 'ratingMin', value: String(query.ratingMin) });
  }
  return chips;
}
