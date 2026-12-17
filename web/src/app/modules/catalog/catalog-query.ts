import { ParamMap } from '@angular/router';

/** Состояние каталога, полностью описанное query-параметрами URL (постоянные ссылки). */
export interface CatalogQuery {
  q: string;
  /** Библиотеки фильтра (OR); пустой список — все библиотеки. */
  libraryIds: string[];
  /** Форматы файлов (OR): fb2/epub. */
  formats: string[];
  availability: '' | 'available' | 'missing';
  /** Языки (OR). */
  languages: string[];
  /** Авторы (OR). */
  authors: string[];
  /** Серии (OR). */
  series: string[];
  /** Жанры (OR). */
  genres: string[];
  /** Ключевые слова (OR). */
  keywords: string[];
  /** ISBN (OR). */
  isbns: string[];
  /** Диапазон годов издания (включительно), 0 — граница не задана. */
  yearMin: number;
  yearMax: number;
  /** Минимальный рейтинг (0–10), 0 — без фильтра. */
  ratingMin: number;
  sort: 'title' | 'createdAt' | 'relevance';
  order: 'asc' | 'desc';
  page: number;
  hideDuplicates: boolean;
  /** Скрыть прочитанное текущим пользователем (статус done или fraction ≥ 0.98). */
  hideRead: boolean;
  /** Эффективный статус чтения (OR): notstarted/want/reading/done. */
  readingStatuses: string[];
}

export const DEFAULT_CATALOG_QUERY: CatalogQuery = {
  q: '',
  libraryIds: [],
  formats: [],
  availability: '',
  languages: [],
  authors: [],
  series: [],
  genres: [],
  keywords: [],
  isbns: [],
  yearMin: 0,
  yearMax: 0,
  ratingMin: 0,
  sort: 'title',
  order: 'asc',
  page: 1,
  hideDuplicates: false,
  hideRead: false,
  readingStatuses: [],
};

/** Повторяемый query-параметр → список непустых значений (API принимает OR-списки). */
function parseList(params: ParamMap, key: string): string[] {
  return params
    .getAll(key)
    .map((value) => value.trim())
    .filter((value) => value !== '');
}

export function parseCatalogQuery(params: ParamMap): CatalogQuery {
  const q = params.get('q')?.trim() ?? '';
  const availability = params.get('availability');
  const sort = params.get('sort');
  const order = params.get('order');
  const page = Number(params.get('page'));

  // Без явного sort текстовый поиск ранжируется по релевантности, пустой
  // каталог — по названию. Явный выбор пользователя (sort в URL) важнее.
  const effectiveSort =
    sort === 'title' || sort === 'createdAt' || sort === 'relevance'
      ? sort
      : q
        ? 'relevance'
        : 'title';

  // Точный год из старых ссылок (year=2006) — частный случай диапазона.
  let yearMin = parseNonNegativeInt(params.get('yearMin'));
  let yearMax = parseNonNegativeInt(params.get('yearMax'));
  const exactYear = parseNonNegativeInt(params.get('year'));
  if (yearMin === 0 && yearMax === 0 && exactYear > 0) {
    yearMin = exactYear;
    yearMax = exactYear;
  }
  // Инвертированный диапазон из ручного URL меняем местами: backend
  // отклоняет yearMin > yearMax с 400.
  if (yearMin > 0 && yearMax > 0 && yearMin > yearMax) {
    [yearMin, yearMax] = [yearMax, yearMin];
  }

  return {
    q,
    libraryIds: parseList(params, 'libraryId'),
    formats: parseList(params, 'format').filter((format) => format === 'fb2' || format === 'epub'),
    availability: availability === 'available' || availability === 'missing' ? availability : '',
    languages: parseList(params, 'language'),
    authors: parseList(params, 'author'),
    series: parseList(params, 'series'),
    genres: parseList(params, 'genre'),
    keywords: parseList(params, 'keyword'),
    isbns: parseList(params, 'isbn'),
    yearMin,
    yearMax,
    ratingMin: parseRatingMin(params.get('ratingMin')),
    sort: effectiveSort,
    // Релевантность всегда по убыванию скора — другого направления у неё нет.
    order: effectiveSort === 'relevance' ? 'desc' : order === 'desc' ? 'desc' : 'asc',
    page: Number.isInteger(page) && page > 1 ? page : 1,
    hideDuplicates: params.get('hideDuplicates') === 'true',
    hideRead: params.get('hideRead') === 'true',
    readingStatuses: parseList(params, 'readingStatus')
      .map((value) => value.toLowerCase())
      .filter((value) =>
        value === 'notstarted' || value === 'want' || value === 'reading' || value === 'done',
      ),
  };
}

/**
 * Обратная сериализация CatalogQuery в query-параметры URL (для сохранения
 * состояния и восстановления после возврата в каталог). Пишем только
 * непустые/не дефолтные значения, чтобы ссылки оставались компактными.
 */
export function catalogQueryToParams(query: CatalogQuery): Record<string, string | string[]> {
  const params: Record<string, string | string[]> = {};
  if (query.q) {
    params['q'] = query.q;
  }
  if (query.libraryIds.length) {
    params['libraryId'] = [...query.libraryIds];
  }
  if (query.formats.length) {
    params['format'] = [...query.formats];
  }
  if (query.availability) {
    params['availability'] = query.availability;
  }
  if (query.languages.length) {
    params['language'] = [...query.languages];
  }
  if (query.authors.length) {
    params['author'] = [...query.authors];
  }
  if (query.series.length) {
    params['series'] = [...query.series];
  }
  if (query.genres.length) {
    params['genre'] = [...query.genres];
  }
  if (query.keywords.length) {
    params['keyword'] = [...query.keywords];
  }
  if (query.isbns.length) {
    params['isbn'] = [...query.isbns];
  }
  if (query.yearMin > 0) {
    params['yearMin'] = String(query.yearMin);
  }
  if (query.yearMax > 0) {
    params['yearMax'] = String(query.yearMax);
  }
  if (query.ratingMin > 0) {
    params['ratingMin'] = String(query.ratingMin);
  }
  const defaultSort = query.q ? 'relevance' : 'title';
  if (query.sort !== defaultSort || (query.sort !== 'relevance' && query.order !== 'asc')) {
    params['sort'] = query.sort;
    params['order'] = query.order;
  }
  if (query.page > 1) {
    params['page'] = String(query.page);
  }
  if (query.hideDuplicates) {
    params['hideDuplicates'] = 'true';
  }
  if (query.hideRead) {
    params['hideRead'] = 'true';
  }
  if (query.readingStatuses.length) {
    params['readingStatus'] = [...query.readingStatuses];
  }
  return params;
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

export type FilterChipKey =
  | 'library'
  | 'format'
  | 'availability'
  | 'hideDuplicates'
  | 'hideRead'
  | 'readingStatus'
  | 'author'
  | 'series'
  | 'genre'
  | 'language'
  | 'keyword'
  | 'isbn'
  | 'year'
  | 'yearMin'
  | 'yearMax'
  | 'ratingMin';

export interface FilterChip {
  /** Уникальный id чипса: для значений списочных фильтров — «ключ:значение». */
  id: string;
  key: FilterChipKey;
  value: string;
}

/**
 * Активные фильтры, отображаемые чипсами над результатами. Подписи — ключи
 * `filter.<key>`; каждый списочный фильтр даёт чипс на каждое значение.
 */
export function activeFilterChips(query: CatalogQuery): FilterChip[] {
  const chips: FilterChip[] = [];
  const list = (key: FilterChipKey, values: string[]): void => {
    for (const value of values) {
      chips.push({ id: `${key}:${value}`, key, value });
    }
  };
  // Библиотека/формат/доступность/дубликаты живут в дровере фильтров —
  // без чипсов их активное состояние было бы не видно вовсе.
  list('library', query.libraryIds);
  list('format', query.formats);
  if (query.availability) {
    chips.push({ id: 'availability', key: 'availability', value: query.availability });
  }
  if (query.hideDuplicates) {
    chips.push({ id: 'hideDuplicates', key: 'hideDuplicates', value: '' });
  }
  if (query.hideRead) {
    chips.push({ id: 'hideRead', key: 'hideRead', value: '' });
  }
  list('readingStatus', query.readingStatuses);
  list('author', query.authors);
  list('series', query.series);
  list('genre', query.genres);
  list('language', query.languages);
  list('keyword', query.keywords);
  list('isbn', query.isbns);
  // Совпавшие границы — точный год, один чип вместо пары.
  if (query.yearMin > 0 && query.yearMin === query.yearMax) {
    chips.push({ id: 'year', key: 'year', value: String(query.yearMin) });
  } else {
    if (query.yearMin > 0) {
      chips.push({ id: 'yearMin', key: 'yearMin', value: String(query.yearMin) });
    }
    if (query.yearMax > 0) {
      chips.push({ id: 'yearMax', key: 'yearMax', value: String(query.yearMax) });
    }
  }
  if (query.ratingMin > 0) {
    chips.push({ id: 'ratingMin', key: 'ratingMin', value: String(query.ratingMin) });
  }
  return chips;
}

/** Patch query-параметров, которым обмениваются компоненты каталога и страница. */
export type CatalogParamsPatch = Record<string, string | number | boolean | string[] | null>;

/** Общий сброс фильтров: поиск и сортировка фильтрами не являются. */
export const RESET_CATALOG_FILTERS_PATCH: CatalogParamsPatch = {
  libraryId: null,
  format: null,
  availability: null,
  language: null,
  author: null,
  series: null,
  genre: null,
  keyword: null,
  isbn: null,
  yearMin: null,
  yearMax: null,
  ratingMin: null,
  hideDuplicates: null,
  hideRead: null,
  readingStatus: null,
  page: null,
};

/** Patch для снятия одного чипса активного фильтра. */
export function removeCatalogFilterChip(query: CatalogQuery, id: string): CatalogParamsPatch {
  // Точный год — чипс без значения, но снимает обе границы диапазона.
  if (id === 'year') {
    return { yearMin: null, yearMax: null, page: null };
  }
  // Чипсы значений списочных фильтров имеют id «ключ:значение» — снимаем
  // одно значение из списка; остальные чипсы очищают свой параметр целиком.
  const separator = id.indexOf(':');
  if (separator < 0) {
    return { [id]: null, page: null };
  }
  const key = id.slice(0, separator);
  const value = id.slice(separator + 1);
  const lists: Record<string, string[]> = {
    library: query.libraryIds,
    format: query.formats,
    author: query.authors,
    series: query.series,
    genre: query.genres,
    language: query.languages,
    keyword: query.keywords,
    isbn: query.isbns,
    readingStatus: query.readingStatuses,
  };
  const next = (lists[key] ?? []).filter((item) => item !== value);
  return { [key]: next.length ? next : null, page: null };
}
