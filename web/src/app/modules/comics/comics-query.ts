import type { ParamMap } from '@angular/router';

import {
  normalizeSmartListRule,
  type SmartListComicFilter,
  type SmartListRule,
} from '@app/services/reading/smart-list-rule';
import type { FilterChipItem } from '@app/ui/filter-chips/filter-chips';
import type { ComicSuggestField } from '@app/ui/suggest-input/suggest-input';

export const COMICS_PAGE_SIZE = 36;
/** Крупная порция для восстановления глубоко пролистанной ленты (бэкенд принимает до 200). */
export const COMICS_RESTORE_PAGE_SIZE = 100;

export type ComicsView = 'series' | 'issues';
export type ComicsGroup = 'none' | 'folder' | 'publisher';
export type ComicMedium = '' | 'comic' | 'manga';
export type ComicReadingStatus = 'notstarted' | 'want' | 'reading' | 'done';
export type ComicSeriesStatus = '' | 'want' | 'reading' | 'done';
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

/** Ключ фильтра → поле автодополнения /api/v1/comics/filters (кроме фиксированных enum-списков). */
export const COMIC_SUGGEST_FIELD_MAP: Partial<Record<ComicListParamKey, ComicSuggestField>> = {
  publisher: 'comicPublishers',
  imprint: 'comicImprints',
  ageRating: 'comicAgeRatings',
  comicFormat: 'comicFormats',
  storyArc: 'comicStoryArcs',
  character: 'comicCharacters',
  team: 'comicTeams',
  location: 'comicLocations',
  writer: 'comicWriters',
  artist: 'comicArtists',
  inker: 'comicInkers',
  colorist: 'comicColorists',
  letterer: 'comicLetterers',
  editor: 'comicEditors',
  translator: 'comicTranslators',
};

/** Состояние списка комиксов (/comics) в query-параметрах URL. */
export interface ComicsQuery {
  view: ComicsView;
  search: string;
  libraryId: string;
  medium: ComicMedium;
  /** Режим группировки серий: плоский список, дерево папок или издатели. */
  group: ComicsGroup;
  /** Относительный путь текущей папки в режиме group=folder ("" — корень). */
  folder: string;
  /** Показывать серии всего поддерева текущей папки. */
  includeSubfolders: boolean;
  /** Серии без указанного издателя (карточка «Без издателя» в group=publisher). */
  emptyPublisher: boolean;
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
  /** Явный статус чтения серии — только в режиме view === 'series'. */
  seriesStatus: ComicSeriesStatus;
  sort: string;
  order: ComicsSortOrder;
  page: number;
}

export const EMPTY_COMICS_QUERY: ComicsQuery = {
  view: 'series',
  search: '',
  libraryId: '',
  medium: '',
  group: 'none',
  folder: '',
  includeSubfolders: false,
  emptyPublisher: false,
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
  seriesStatus: '',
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

/** Нормализация пути папки из URL: без ведущих/завершающих слэшей и сегментов «.»/«..». */
export function normalizeComicFolderParam(raw: string | null): string {
  if (!raw) {
    return '';
  }
  return raw
    .trim()
    .replace(/\\/g, '/')
    .split('/')
    .filter((segment) => segment && segment !== '.' && segment !== '..')
    .join('/');
}

/** Сегменты хлебных крошек папки: "DC/Batman" → [{name:'DC',path:'DC'},{name:'Batman',path:'DC/Batman'}]. */
export function comicFolderBreadcrumbs(folder: string): { name: string; path: string }[] {
  const segments = folder ? folder.split('/') : [];
  return segments.map((name, index) => ({ name, path: segments.slice(0, index + 1).join('/') }));
}

/** Разбор query-параметров URL; режим (серии/выпуски) задаётся маршрутом, а не параметром view. */
export function parseComicsQuery(params: ParamMap, view: ComicsView = 'series'): ComicsQuery {
  const rawMedium = params.get('medium')?.trim().toLowerCase();
  const medium: ComicMedium = rawMedium === 'comic' || rawMedium === 'manga' ? rawMedium : '';
  const rawGroup = view === 'series' ? params.get('group')?.trim().toLowerCase() : '';
  const group: ComicsGroup = rawGroup === 'folder' || rawGroup === 'publisher' ? rawGroup : 'none';
  const readingStatuses = parseList(params, 'readingStatus')
    .map((status) => status.toLowerCase())
    .filter((status): status is ComicReadingStatus =>
      (COMIC_READING_STATUSES as readonly string[]).includes(status)
    );
  const rawOrder = params.get('order')?.trim().toLowerCase();
  const rawSeriesStatus = view === 'series' ? params.get('seriesStatus')?.trim().toLowerCase() : '';
  const seriesStatus: ComicSeriesStatus =
    rawSeriesStatus === 'want' || rawSeriesStatus === 'reading' || rawSeriesStatus === 'done'
      ? rawSeriesStatus
      : '';
  const search = params.get('search')?.trim() ?? '';
  const sort = params.get('sort')?.trim() ?? '';

  // Точный год из старых ссылок (year=2006) — частный случай диапазона.
  let yearMin = parsePositiveInt(params.get('yearMin'));
  let yearMax = parsePositiveInt(params.get('yearMax'));
  const exactYear = parsePositiveInt(params.get('year'));
  if (yearMin === 0 && yearMax === 0 && exactYear > 0) {
    yearMin = exactYear;
    yearMax = exactYear;
  }
  // Инвертированный диапазон из ручного URL меняем местами: backend
  // отклоняет yearMin > yearMax с 400.
  if (yearMin > 0 && yearMax > 0 && yearMin > yearMax) {
    [yearMin, yearMax] = [yearMax, yearMin];
  }

  const query: ComicsQuery = {
    ...EMPTY_COMICS_QUERY,
    view,
    search,
    libraryId: params.get('libraryId')?.trim() ?? '',
    medium,
    group,
    folder: group === 'folder' ? normalizeComicFolderParam(params.get('folder')) : '',
    includeSubfolders: group === 'folder' && params.get('includeSubfolders') === 'true',
    emptyPublisher: group === 'publisher' && params.get('emptyPublisher') === 'true',
    readingStatuses,
    seriesStatus,
    specialOnly: params.get('specialOnly') === 'true',
    yearMin,
    yearMax,
    hideRead: params.get('hideRead') === 'true',
    sort,
    // Релевантность всегда по убыванию скора — другого направления у неё нет.
    order: sort === 'relevance' || rawOrder === 'desc' ? 'desc' : 'asc',
    page: parsePositiveInt(params.get('page')) || 1
  };
  for (const paramKey of COMIC_LIST_PARAM_KEYS) {
    query[COMIC_LIST_FILTER_MAP[paramKey]] = parseList(params, paramKey);
  }
  return query;
}

export function comicsQueryToParams(query: ComicsQuery): Record<string, string | string[]> {
  const params: Record<string, string | string[]> = {};
  if (query.search) {
    params['search'] = query.search;
  }
  if (query.libraryId) {
    params['libraryId'] = query.libraryId;
  }
  if (query.medium) {
    params['medium'] = query.medium;
  }
  if (query.view === 'series' && query.group !== 'none') {
    params['group'] = query.group;
    if (query.group === 'folder') {
      if (query.folder) {
        params['folder'] = query.folder;
      }
      if (query.includeSubfolders) {
        params['includeSubfolders'] = 'true';
      }
    } else if (query.group === 'publisher' && query.emptyPublisher) {
      params['emptyPublisher'] = 'true';
    }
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
  if (query.view === 'series' && query.seriesStatus) {
    params['seriesStatus'] = query.seriesStatus;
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

/** Патч сброса фильтров (режим, medium, поиск и сортировка сохраняются, как в книжном каталоге). */
export function resetComicsFiltersPatch(): Partial<ComicsQuery> {
  const patch: Partial<ComicsQuery> = {
    libraryId: '',
    emptyPublisher: false,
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
    seriesStatus: '',
    page: 1
  };
  return patch;
}

export function activeComicFilterChips(query: ComicsQuery): FilterChipItem[] {
  const chips: FilterChipItem[] = [];
  if (query.libraryId) {
    chips.push({ id: 'libraryId', labelKey: 'filter.library', value: query.libraryId });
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
    chips.push({ id: 'specialOnly', labelKey: 'comics.filter.specialOnly', value: '' });
  }
  if (query.emptyPublisher) {
    chips.push({ id: 'emptyPublisher', labelKey: 'comics.group.emptyPublisher', value: '' });
  }
  // Совпавшие границы — точный год, один чип вместо пары.
  if (query.yearMin > 0 && query.yearMin === query.yearMax) {
    chips.push({ id: 'year', labelKey: 'filter.year', value: String(query.yearMin) });
  } else {
    if (query.yearMin > 0) {
      chips.push({ id: 'yearMin', labelKey: 'filter.yearMin', value: String(query.yearMin) });
    }
    if (query.yearMax > 0) {
      chips.push({ id: 'yearMax', labelKey: 'filter.yearMax', value: String(query.yearMax) });
    }
  }
  if (query.hideRead) {
    chips.push({ id: 'hideRead', labelKey: 'filter.hideRead', value: '' });
  }
  for (const status of query.readingStatuses) {
    const valueKey =
      status === 'notstarted' ? 'reading.filterStatus.notstarted' : `reading.status.${status}`;
    chips.push({ id: `readingStatus:${status}`, labelKey: 'filter.readingStatus', value: status, valueKey });
  }
  if (query.view === 'series' && query.seriesStatus) {
    chips.push({
      id: 'seriesStatus',
      labelKey: 'comics.filter.seriesStatus',
      value: query.seriesStatus,
      valueKey: `reading.status.${query.seriesStatus}`,
    });
  }
  return chips;
}

export function removeComicFilterChip(query: ComicsQuery, id: string): Partial<ComicsQuery> {
  const separator = id.indexOf(':');
  if (separator < 0) {
    switch (id) {
      case 'libraryId':
        return { libraryId: '', page: 1 };
      case 'specialOnly':
        return { specialOnly: false, page: 1 };
      case 'emptyPublisher':
        return { emptyPublisher: false, page: 1 };
      case 'year':
        return { yearMin: 0, yearMax: 0, page: 1 };
      case 'yearMin':
        return { yearMin: 0, page: 1 };
      case 'yearMax':
        return { yearMax: 0, page: 1 };
      case 'hideRead':
        return { hideRead: false, page: 1 };
      case 'seriesStatus':
        return { seriesStatus: '', page: 1 };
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

/** Точный фильтр издателя при переходе из карточки секции издателей. */
function exactPublisherParams(query: ComicsQuery): {
  publisher?: string[];
  publisherExact?: string;
  emptyPublisher?: boolean;
} {
  if (query.group === 'publisher' && query.emptyPublisher) {
    return { emptyPublisher: true };
  }
  if (query.group === 'publisher' && query.publishers.length === 1) {
    return { publisherExact: query.publishers[0] };
  }
  return { publisher: listParam(query.publishers) };
}

/** Параметры GET /api/v1/comics/series для текущего состояния URL. */
export function seriesRequestParams(query: ComicsQuery) {
  return {
    libraryId: listParam(query.libraryId ? [query.libraryId] : []),
    search: query.search || undefined,
    ...exactPublisherParams(query),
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
    seriesStatus: query.view === 'series' && query.seriesStatus ? [query.seriesStatus] : undefined,
    sort: (query.sort || defaultComicsSort('series', query.search)) as 'relevance' | 'name' | 'startingYear' | 'updatedAt',
    order: query.order,
    page: query.page,
    pageSize: COMICS_PAGE_SIZE
  };
}

/** Параметры GET /api/v1/comics/folders для режима навигации по дереву папок. */
export function foldersRequestParams(query: ComicsQuery) {
  const base = seriesRequestParams(query);
  return {
    ...base,
    libraryId: query.libraryId || undefined,
    parent: query.folder || undefined,
    includeSubfolders: query.includeSubfolders || undefined,
    publisher: listParam(query.publishers),
    publisherExact: undefined,
    emptyPublisher: undefined,
    // /comics/folders фильтрует по issue-статусам, явный статус серий сюда не передаём.
    seriesStatus: undefined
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

const COMIC_ISSUE_FILTER_KEYS: Record<ComicListParamKey, keyof SmartListComicFilter> = {
  publisher: 'publishers',
  imprint: 'imprints',
  ageRating: 'ageRatings',
  comicFormat: 'formats',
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
};

const ISSUE_SMART_SORTS: readonly string[] = ['id', 'title', 'createdAt', 'relevance'];

/**
 * Собирает правило умного списка комиксов из состояния фильтров URL.
 *
 * Умный список матчит ВЫПУСКИ (релизы — выдача PublicationPage бэкенда), а не
 * сущности серий: поэтому правило всегда имеет kind='comics' и объект `comic`
 * с фильтрами ComicIssueFilter. Контекст только режима серий
 * (`group`/`folder`/`includeSubfolders`/`emptyPublisher`/`seriesStatus` — явный
 * статус серий, а не выпусков) в правило не входит,
 * а серийные сортировки переводятся в допустимые для выпусков (`name` → `title`,
 * `startingYear`/`updatedAt` → `createdAt`).
 */
export function ruleFromComicsQuery(query: ComicsQuery): SmartListRule {
  let sort = query.sort;
  if (!ISSUE_SMART_SORTS.includes(sort)) {
    if (sort === 'name') {
      sort = 'title';
    } else if (sort === 'startingYear' || sort === 'updatedAt') {
      sort = 'createdAt';
    } else {
      sort = defaultComicsSort('issues', query.search);
    }
  }
  const comic: SmartListComicFilter = {};
  if (query.medium) {
    comic.mediums = [query.medium];
  }
  for (const paramKey of COMIC_LIST_PARAM_KEYS) {
    const values = query[COMIC_LIST_FILTER_MAP[paramKey]];
    if (values.length > 0) {
      (comic as Record<string, string[]>)[COMIC_ISSUE_FILTER_KEYS[paramKey]] = [...values];
    }
  }
  if (query.specialOnly) {
    comic.specialOnly = true;
  }
  return normalizeSmartListRule({
    kind: 'comics',
    comic,
    ...(query.search.trim() ? { query: query.search.trim() } : {}),
    ...(query.libraryId ? { libraryId: [query.libraryId] } : {}),
    ...(query.yearMin > 0 ? { yearMin: query.yearMin } : {}),
    ...(query.yearMax > 0 ? { yearMax: query.yearMax } : {}),
    ...(query.hideRead ? { hideRead: true } : {}),
    ...(query.readingStatuses.length ? { readingStatus: [...query.readingStatuses] } : {}),
    sort,
    order: sort === 'relevance' ? 'desc' : query.order
  });
}
