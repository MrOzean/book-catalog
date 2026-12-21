import type { ParamMap } from '@angular/router';

import type { FilterChipItem } from '@app/ui/filter-chips/filter-chips';

export const COMICS_PAGE_SIZE = 36;

export type ComicsView = 'series' | 'issues';
export type ComicMedium = '' | 'comic' | 'manga';
export type ComicReadingStatus = 'notstarted' | 'want' | 'reading' | 'done';
export type ComicsSortOrder = 'asc' | 'desc';

export const COMIC_READING_STATUSES: readonly ComicReadingStatus[] = ['notstarted', 'want', 'reading', 'done'];

/** Многозначные фильтры ComicInfo: ключ query-параметра ↔ поле состояния. */
export const COMIC_LIST_FILTER_MAP = {
  publisher: 'publishers',
  imprint: 'imprints',
  ageRating: 'ageRatings',
  comicFormat: 'comicFormats',
  storyArc: 'storyArcs',
  character: 'characters',
  team: 'teams',
  location: 'locations',
  writer: 'writers',
  artist: 'artists',
  inker: 'inkers',
  colorist: 'colorists',
  letterer: 'letterers',
  editor: 'editors',
  translator: 'translators',
  issueKind: 'issueKinds',
  readingDirection: 'readingDirections'
} as const;

export type ComicListParamKey = keyof typeof COMIC_LIST_FILTER_MAP;
export type ComicListFilterKey = (typeof COMIC_LIST_FILTER_MAP)[ComicListParamKey];

export const COMIC_LIST_PARAM_KEYS = Object.keys(COMIC_LIST_FILTER_MAP) as ComicListParamKey[];

/** Состояние списка комиксов (/comics) в query-параметрах URL. */
export interface ComicsQuery {
  view: ComicsView;
  search: string;
  libraryId: string;
  medium: ComicMedium;
  publishers: string[];
  imprints: string[];
  ageRatings: string[];
  comicFormats: string[];
  storyArcs: string[];
  characters: string[];
  teams: string[];
  locations: string[];
  writers: string[];
  artists: string[];
  inkers: string[];
  colorists: string[];
  letterers: string[];
  editors: string[];
  translators: string[];
  issueKinds: string[];
  readingDirections: string[];
  specialOnly: boolean;
  yearMin: number;
  yearMax: number;
  hideRead: boolean;
  readingStatuses: ComicReadingStatus[];
  sort: string;
  order: ComicsSortOrder;
  page: number;
}

export const EMPTY_COMICS_QUERY: ComicsQuery = {
  view: 'series',
  search: '',
  libraryId: '',
  medium: '',
  publishers: [],
  imprints: [],
  ageRatings: [],
  comicFormats: [],
  storyArcs: [],
  characters: [],
  teams: [],
  locations: [],
  writers: [],
  artists: [],
  inkers: [],
  colorists: [],
  letterers: [],
  editors: [],
  translators: [],
  issueKinds: [],
  readingDirections: [],
  specialOnly: false,
  yearMin: 0,
  yearMax: 0,
  hideRead: false,
  readingStatuses: [],
  sort: '',
  order: 'asc',
  page: 1
};

export function defaultComicsSort(view: ComicsView, search: string): string {
  if (search.trim()) {
    return 'relevance';
  }
  return view === 'series' ? 'name' : 'title';
}

function parsePositiveInt(raw: string | null): number {
  const value = Number(raw);
  return Number.isInteger(value) && value > 0 ? value : 0;
}

function parseList(params: ParamMap, key: string): string[] {
  const seen = new Set<string>();
  const result: string[] = [];
  for (const item of params.getAll(key)) {
    const value = item.trim();
    if (value && !seen.has(value)) {
      seen.add(value);
      result.push(value);
    }
  }
  return result;
}

export function parseComicsQuery(params: ParamMap): ComicsQuery {
  const rawMedium = params.get('medium')?.trim().toLowerCase();
  const medium: ComicMedium = rawMedium === 'comic' || rawMedium === 'manga' ? rawMedium : '';
  const readingStatuses = parseList(params, 'readingStatus')
    .map((status) => status.toLowerCase())
    .filter((status): status is ComicReadingStatus =>
      (COMIC_READING_STATUSES as readonly string[]).includes(status)
    );
  const rawOrder = params.get('order')?.trim().toLowerCase();
  const query: ComicsQuery = {
    ...EMPTY_COMICS_QUERY,
    view: params.get('view') === 'issues' ? 'issues' : 'series',
    search: params.get('search')?.trim() ?? '',
    libraryId: params.get('libraryId')?.trim() ?? '',
    medium,
    readingStatuses,
    specialOnly: params.get('specialOnly') === 'true',
    yearMin: parsePositiveInt(params.get('yearMin')),
    yearMax: parsePositiveInt(params.get('yearMax')),
    hideRead: params.get('hideRead') === 'true',
    sort: params.get('sort')?.trim() ?? '',
    order: rawOrder === 'desc' ? 'desc' : 'asc',
    page: parsePositiveInt(params.get('page')) || 1
  };
  for (const paramKey of COMIC_LIST_PARAM_KEYS) {
    query[COMIC_LIST_FILTER_MAP[paramKey]] = parseList(params, paramKey);
  }
  return query;
}

export function comicsQueryToParams(query: ComicsQuery): Record<string, string | string[]> {
  const params: Record<string, string | string[]> = {};
  if (query.view !== 'series') {
    params['view'] = query.view;
  }
  if (query.search) {
    params['search'] = query.search;
  }
  if (query.libraryId) {
    params['libraryId'] = query.libraryId;
  }
  if (query.medium) {
    params['medium'] = query.medium;
  }
  for (const paramKey of COMIC_LIST_PARAM_KEYS) {
    const values = query[COMIC_LIST_FILTER_MAP[paramKey]];
    if (values.length > 0) {
      params[paramKey] = values;
    }
  }
  if (query.specialOnly) {
    params['specialOnly'] = 'true';
  }
  if (query.yearMin > 0) {
    params['yearMin'] = String(query.yearMin);
  }
  if (query.yearMax > 0) {
    params['yearMax'] = String(query.yearMax);
  }
  if (query.hideRead) {
    params['hideRead'] = 'true';
  }
  if (query.readingStatuses.length > 0) {
    params['readingStatus'] = query.readingStatuses;
  }
  const defaultSort = defaultComicsSort(query.view, query.search);
  if (query.sort && query.sort !== defaultSort) {
    params['sort'] = query.sort;
  }
  if (query.order !== 'asc') {
    params['order'] = query.order;
  }
  if (query.page > 1) {
    params['page'] = String(query.page);
  }
  return params;
}

/** Патч сброса фильтров (режим, библиотека и переключатель medium сохраняются). */
export function resetComicsFiltersPatch(): Partial<ComicsQuery> {
  const patch: Partial<ComicsQuery> = {
    search: '',
    publishers: [],
    imprints: [],
    ageRatings: [],
    comicFormats: [],
    storyArcs: [],
    characters: [],
    teams: [],
    locations: [],
    writers: [],
    artists: [],
    inkers: [],
    colorists: [],
    letterers: [],
    editors: [],
    translators: [],
    issueKinds: [],
    readingDirections: [],
    specialOnly: false,
    yearMin: 0,
    yearMax: 0,
    hideRead: false,
    readingStatuses: [],
    sort: '',
    page: 1
  };
  return patch;
}

export function activeComicFilterChips(query: ComicsQuery): FilterChipItem[] {
  const chips: FilterChipItem[] = [];
  if (query.search) {
    chips.push({ id: 'search', labelKey: 'comics.filter.searchChip', value: query.search });
  }
  for (const paramKey of COMIC_LIST_PARAM_KEYS) {
    const values = query[COMIC_LIST_FILTER_MAP[paramKey]];
    for (const value of values) {
      const enumKey =
        paramKey === 'issueKind' || paramKey === 'readingDirection' ? `comics.enum.${paramKey}.${value}` : undefined;
      chips.push({ id: `${paramKey}:${value}`, labelKey: `comics.filter.${paramKey}`, value, valueKey: enumKey });
    }
  }
  if (query.specialOnly) {
    chips.push({ id: 'specialOnly', labelKey: 'comics.filter.specialOnly', value: 'true' });
  }
  if (query.yearMin > 0 && query.yearMin === query.yearMax) {
    chips.push({ id: 'year', labelKey: 'comics.filter.year', value: String(query.yearMin) });
  } else {
    if (query.yearMin > 0) {
      chips.push({ id: 'yearMin', labelKey: 'comics.filter.yearMin', value: String(query.yearMin) });
    }
    if (query.yearMax > 0) {
      chips.push({ id: 'yearMax', labelKey: 'comics.filter.yearMax', value: String(query.yearMax) });
    }
  }
  if (query.hideRead) {
    chips.push({ id: 'hideRead', labelKey: 'filter.hideRead', value: 'true' });
  }
  for (const status of query.readingStatuses) {
    chips.push({ id: `readingStatus:${status}`, labelKey: 'filter.readingStatus', value: status, valueKey: `reading.filterStatus.${status}` });
  }
  return chips;
}

export function removeComicFilterChip(query: ComicsQuery, id: string): Partial<ComicsQuery> {
  const separator = id.indexOf(':');
  if (separator < 0) {
    switch (id) {
      case 'search':
        return { search: '', page: 1 };
      case 'specialOnly':
        return { specialOnly: false, page: 1 };
      case 'year':
        return { yearMin: 0, yearMax: 0, page: 1 };
      case 'yearMin':
        return { yearMin: 0, page: 1 };
      case 'yearMax':
        return { yearMax: 0, page: 1 };
      case 'hideRead':
        return { hideRead: false, page: 1 };
      default:
        return { page: 1 };
    }
  }
  const key = id.slice(0, separator);
  const value = id.slice(separator + 1);
  if (key === 'readingStatus') {
    return { readingStatuses: query.readingStatuses.filter((status) => status !== value), page: 1 };
  }
  const listKey = COMIC_LIST_FILTER_MAP[key as ComicListParamKey];
  if (listKey) {
    return { [listKey]: query[listKey].filter((item) => item !== value), page: 1 } as Partial<ComicsQuery>;
  }
  return { page: 1 };
}

function listParam(values: string[]): string[] | undefined {
  return values.length > 0 ? values : undefined;
}

/** Параметры GET /api/v1/comics/series для текущего состояния URL. */
export function seriesRequestParams(query: ComicsQuery) {
  return {
    libraryId: listParam(query.libraryId ? [query.libraryId] : []),
    search: query.search || undefined,
    publisher: listParam(query.publishers),
    medium: listParam(query.medium ? [query.medium] : []),
    imprint: listParam(query.imprints),
    ageRating: listParam(query.ageRatings),
    comicFormat: listParam(query.comicFormats),
    storyArc: listParam(query.storyArcs),
    character: listParam(query.characters),
    team: listParam(query.teams),
    location: listParam(query.locations),
    writer: listParam(query.writers),
    artist: listParam(query.artists),
    inker: listParam(query.inkers),
    colorist: listParam(query.colorists),
    letterer: listParam(query.letterers),
    editor: listParam(query.editors),
    translator: listParam(query.translators),
    issueKind: listParam(query.issueKinds),
    readingDirection: listParam(query.readingDirections),
    yearMin: query.yearMin > 0 ? query.yearMin : undefined,
    yearMax: query.yearMax > 0 ? query.yearMax : undefined,
    hideRead: query.hideRead || undefined,
    readingStatus: listParam(query.readingStatuses),
    sort: (query.sort || defaultComicsSort('series', query.search)) as 'relevance' | 'name' | 'startingYear' | 'updatedAt',
    order: query.order,
    page: query.page,
    pageSize: COMICS_PAGE_SIZE
  };
}

/** Параметры GET /api/v1/comics/issues для текущего состояния URL. */
export function issuesRequestParams(query: ComicsQuery) {
  return {
    libraryId: listParam(query.libraryId ? [query.libraryId] : []),
    query: query.search || undefined,
    medium: listParam(query.medium ? [query.medium] : []),
    publisher: listParam(query.publishers),
    imprint: listParam(query.imprints),
    ageRating: listParam(query.ageRatings),
    comicFormat: listParam(query.comicFormats),
    storyArc: listParam(query.storyArcs),
    character: listParam(query.characters),
    team: listParam(query.teams),
    location: listParam(query.locations),
    writer: listParam(query.writers),
    artist: listParam(query.artists),
    inker: listParam(query.inkers),
    colorist: listParam(query.colorists),
    letterer: listParam(query.letterers),
    editor: listParam(query.editors),
    translator: listParam(query.translators),
    issueKind: listParam(query.issueKinds),
    readingDirection: listParam(query.readingDirections),
    specialOnly: query.specialOnly || undefined,
    yearMin: query.yearMin > 0 ? query.yearMin : undefined,
    yearMax: query.yearMax > 0 ? query.yearMax : undefined,
    hideRead: query.hideRead || undefined,
    readingStatus: listParam(query.readingStatuses),
    sort: (query.sort || defaultComicsSort('issues', query.search)) as 'id' | 'title' | 'createdAt' | 'relevance',
    order: query.order,
    page: query.page,
    pageSize: COMICS_PAGE_SIZE
  };
}
