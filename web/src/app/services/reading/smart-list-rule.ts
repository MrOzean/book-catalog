import {
  DEFAULT_PUBLICATION_FILTERS,
  PublicationFilters,
} from '@app/services/publication-filters/publication-filters';

/** Фильтр выпусков комиксов внутри правила умного списка (зеркало catalog.ComicIssueFilter). */
export interface SmartListComicFilter {
  mediums?: string[];
  publishers?: string[];
  imprints?: string[];
  ageRatings?: string[];
  formats?: string[];
  storyArcs?: string[];
  characters?: string[];
  teams?: string[];
  locations?: string[];
  writers?: string[];
  artists?: string[];
  inkers?: string[];
  colorists?: string[];
  letterers?: string[];
  editors?: string[];
  translators?: string[];
  issueKinds?: string[];
  readingDirections?: string[];
  specialOnly?: boolean;
}

/** Динамическое правило умного списка: те же параметры, что у поиска каталога. */
export interface SmartListRule {
  query?: string;
  libraryId?: string[];
  format?: string[];
  language?: string[];
  author?: string[];
  series?: string[];
  genre?: string[];
  keyword?: string[];
  isbn?: string[];
  authorOperation?: string;
  seriesOperation?: string;
  genreOperation?: string;
  keywordOperation?: string;
  availability?: string;
  year?: number;
  yearMin?: number;
  yearMax?: number;
  rating?: number;
  ratingMin?: number;
  hideDuplicates?: boolean;
  hideRead?: boolean;
  readingStatus?: string[];
  sort?: string;
  order?: string;
  /** Вид выборки: книги (по умолчанию) или выпуски комиксов. */
  kind?: 'books' | 'comics';
  /** Фильтры выпусков комиксов (ComicInfo). */
  comic?: SmartListComicFilter;
}

/** Значения эффективного статуса чтения в фильтре каталога и умных списков. */
export const READING_STATUS_VALUES = ['notstarted', 'want', 'reading', 'done'] as const;

/** Нормализует правило: убирает пустые значения (для ключей состояния). */
export function normalizeSmartListRule(rule: SmartListRule): SmartListRule {
  const result: SmartListRule = {};
  const assignList = (key: 'libraryId' | 'format' | 'language' | 'author' | 'series' | 'genre' | 'keyword' | 'isbn' | 'readingStatus') => {
    const values = (rule[key] ?? []).map((value) => value.trim()).filter((value) => value !== '');
    if (values.length > 0) {
      result[key] = values;
    }
  };
  if (rule.query?.trim()) {
    result.query = rule.query.trim();
  }
  assignList('libraryId');
  assignList('format');
  assignList('language');
  assignList('author');
  assignList('series');
  assignList('genre');
  assignList('keyword');
  assignList('isbn');
  assignList('readingStatus');
  if (rule.authorOperation) result.authorOperation = rule.authorOperation;
  if (rule.seriesOperation) result.seriesOperation = rule.seriesOperation;
  if (rule.genreOperation) result.genreOperation = rule.genreOperation;
  if (rule.keywordOperation) result.keywordOperation = rule.keywordOperation;
  if (rule.availability) result.availability = rule.availability;
  if (rule.year) result.year = rule.year;
  if (rule.yearMin) result.yearMin = rule.yearMin;
  if (rule.yearMax) result.yearMax = rule.yearMax;
  if (rule.rating) result.rating = rule.rating;
  if (rule.ratingMin) result.ratingMin = rule.ratingMin;
  if (rule.hideDuplicates) result.hideDuplicates = true;
  if (rule.hideRead) result.hideRead = true;
  if (rule.sort) result.sort = rule.sort;
  if (rule.order) result.order = rule.order;
  if (rule.kind === 'books' || rule.kind === 'comics') {
    result.kind = rule.kind;
  }
  if (rule.comic) {
    const comic: SmartListComicFilter = {};
    const cleanList = (values?: string[]): string[] | undefined => {
      const items = (values ?? []).map((value) => value.trim()).filter(Boolean);
      const unique = [...new Set(items)];
      return unique.length > 0 ? unique : undefined;
    };
    const comicLists: Array<[keyof SmartListComicFilter, string[] | undefined]> = [
      ['mediums', cleanList(rule.comic.mediums)],
      ['publishers', cleanList(rule.comic.publishers)],
      ['imprints', cleanList(rule.comic.imprints)],
      ['ageRatings', cleanList(rule.comic.ageRatings)],
      ['formats', cleanList(rule.comic.formats)],
      ['storyArcs', cleanList(rule.comic.storyArcs)],
      ['characters', cleanList(rule.comic.characters)],
      ['teams', cleanList(rule.comic.teams)],
      ['locations', cleanList(rule.comic.locations)],
      ['writers', cleanList(rule.comic.writers)],
      ['artists', cleanList(rule.comic.artists)],
      ['inkers', cleanList(rule.comic.inkers)],
      ['colorists', cleanList(rule.comic.colorists)],
      ['letterers', cleanList(rule.comic.letterers)],
      ['editors', cleanList(rule.comic.editors)],
      ['translators', cleanList(rule.comic.translators)],
      ['issueKinds', cleanList(rule.comic.issueKinds)],
      ['readingDirections', cleanList(rule.comic.readingDirections)],
    ];
    for (const [key, values] of comicLists) {
      if (values) {
        (comic as Record<string, string[]>)[key] = values;
      }
    }
    if (rule.comic.specialOnly) {
      comic.specialOnly = true;
    }
    if (Object.keys(comic).length > 0) {
      result.comic = comic;
    }
  }
  return result;
}

/** Стабильный ключ правила (для сравнения/подписей). */
export function smartListRuleKey(rule: SmartListRule): string {
  return JSON.stringify(normalizeSmartListRule(rule));
}

/** Собирает правило умного списка из общих фильтров публикаций. */
export function ruleFromPublicationFilters(
  filters: PublicationFilters,
  base?: SmartListRule,
): SmartListRule {
  // Поля правила, которых нет в форме фильтров (операции/сортировка),
  // при редактировании сохраняем как были.
  const preserved: SmartListRule = base
    ? {
        ...(base.authorOperation ? { authorOperation: base.authorOperation } : {}),
        ...(base.seriesOperation ? { seriesOperation: base.seriesOperation } : {}),
        ...(base.genreOperation ? { genreOperation: base.genreOperation } : {}),
        ...(base.keywordOperation ? { keywordOperation: base.keywordOperation } : {}),
        ...(base.sort ? { sort: base.sort } : {}),
        ...(base.order ? { order: base.order } : {}),
        ...(base.kind === 'books' || base.kind === 'comics' ? { kind: base.kind } : {}),
        ...(base.comic ? { comic: base.comic } : {}),
      }
    : {};
  return normalizeSmartListRule({
    ...preserved,
    ...(filters.q.trim() ? { query: filters.q.trim() } : {}),
    ...(filters.libraryIds.length ? { libraryId: filters.libraryIds } : {}),
    ...(filters.formats.length ? { format: filters.formats } : {}),
    ...(filters.availability ? { availability: filters.availability } : {}),
    ...(filters.languages.length ? { language: filters.languages } : {}),
    ...(filters.authors.length ? { author: filters.authors } : {}),
    ...(filters.series.length ? { series: filters.series } : {}),
    ...(filters.genres.length ? { genre: filters.genres } : {}),
    ...(filters.keywords.length ? { keyword: filters.keywords } : {}),
    ...(filters.isbns.length ? { isbn: filters.isbns } : {}),
    ...(filters.yearMin ? { yearMin: filters.yearMin } : {}),
    ...(filters.yearMax ? { yearMax: filters.yearMax } : {}),
    ...(filters.ratingMin ? { ratingMin: filters.ratingMin } : {}),
    ...(filters.hideDuplicates ? { hideDuplicates: true } : {}),
    ...(filters.hideRead ? { hideRead: true } : {}),
    ...(filters.readingStatuses.length ? { readingStatus: filters.readingStatuses } : {}),
  });
}

/** Собирает правило умного списка из состояния фильтров каталога. */
export function ruleFromCatalogQuery(
  query: PublicationFilters & { sort: string; order: string },
): SmartListRule {
  return normalizeSmartListRule({
    ...ruleFromPublicationFilters(query),
    sort: query.sort,
    order: query.order,
  });
}

/** Обратное преобразование правила в общие фильтры (форма умного списка). */
export function publicationFiltersFromRule(rule: SmartListRule): PublicationFilters {
  const normalized = normalizeSmartListRule(rule);
  const legacyYear = normalized.year ?? 0;
  const yearMin = normalized.yearMin || (legacyYear > 0 ? legacyYear : 0);
  const yearMax = normalized.yearMax || (legacyYear > 0 ? legacyYear : 0);
  const availability =
    normalized.availability === 'available' || normalized.availability === 'missing'
      ? normalized.availability
      : '';
  return {
    ...DEFAULT_PUBLICATION_FILTERS,
    q: normalized.query ?? '',
    libraryIds: [...(normalized.libraryId ?? [])],
    formats: [...(normalized.format ?? [])],
    availability,
    languages: [...(normalized.language ?? [])],
    authors: [...(normalized.author ?? [])],
    series: [...(normalized.series ?? [])],
    genres: [...(normalized.genre ?? [])],
    keywords: [...(normalized.keyword ?? [])],
    isbns: [...(normalized.isbn ?? [])],
    yearMin,
    yearMax,
    ratingMin: normalized.ratingMin ?? 0,
    hideDuplicates: normalized.hideDuplicates ?? false,
    hideRead: normalized.hideRead ?? false,
    readingStatuses: [...(normalized.readingStatus ?? [])],
  };
}

/** Обратное преобразование правила в состояние фильтров каталога (редактор списка). */
export function catalogQueryFromRule(rule: SmartListRule) {
  const normalized = normalizeSmartListRule(rule);
  return {
    ...publicationFiltersFromRule(rule),
    sort: (normalized.sort ?? (normalized.query ? 'relevance' : 'title')) as
      | 'title'
      | 'createdAt'
      | 'relevance',
    order: (normalized.order ?? (normalized.query ? 'desc' : 'asc')) as 'asc' | 'desc',
    page: 1,
  };
}

/** Query-параметры каталога для правила (ссылка «Открыть в каталоге»). */
export function ruleToCatalogParams(rule: SmartListRule): Record<string, string | string[]> {
  const normalized = normalizeSmartListRule(rule);
  const params: Record<string, string | string[]> = {};
  if (normalized.query) params['q'] = normalized.query;
  if (normalized.libraryId?.length) params['libraryId'] = normalized.libraryId;
  if (normalized.format?.length) params['format'] = normalized.format;
  if (normalized.availability) params['availability'] = normalized.availability;
  if (normalized.language?.length) params['language'] = normalized.language;
  if (normalized.author?.length) params['author'] = normalized.author;
  if (normalized.series?.length) params['series'] = normalized.series;
  if (normalized.genre?.length) params['genre'] = normalized.genre;
  if (normalized.keyword?.length) params['keyword'] = normalized.keyword;
  if (normalized.isbn?.length) params['isbn'] = normalized.isbn;
  if (normalized.yearMin) params['yearMin'] = String(normalized.yearMin);
  if (normalized.yearMax) params['yearMax'] = String(normalized.yearMax);
  if (normalized.ratingMin) params['ratingMin'] = String(normalized.ratingMin);
  if (normalized.hideDuplicates) params['hideDuplicates'] = 'true';
  if (normalized.hideRead) params['hideRead'] = 'true';
  if (normalized.readingStatus?.length) params['readingStatus'] = normalized.readingStatus;
  if (normalized.sort) params['sort'] = normalized.sort;
  if (normalized.order) params['order'] = normalized.order;
  if (normalized.authorOperation) params['authorOperation'] = normalized.authorOperation;
  if (normalized.seriesOperation) params['seriesOperation'] = normalized.seriesOperation;
  if (normalized.genreOperation) params['genreOperation'] = normalized.genreOperation;
  if (normalized.keywordOperation) params['keywordOperation'] = normalized.keywordOperation;
  return params;
}

/** Это правило выбирает выпуски комиксов, а не книги. */
export function isComicSmartListRule(rule: SmartListRule | null | undefined): boolean {
  return rule?.kind === 'comics';
}

// Локальный маппинг comic-фильтра ↔ query-параметры /comics/issues
// (без импорта comics-query.ts, чтобы не создавать цикл зависимостей).
const COMIC_RULE_TO_URL_PARAM: ReadonlyArray<readonly [keyof SmartListComicFilter, string]> = [
  ['publishers', 'publisher'],
  ['imprints', 'imprint'],
  ['ageRatings', 'ageRating'],
  ['formats', 'comicFormat'],
  ['storyArcs', 'storyArc'],
  ['characters', 'character'],
  ['teams', 'team'],
  ['locations', 'location'],
  ['writers', 'writer'],
  ['artists', 'artist'],
  ['inkers', 'inker'],
  ['colorists', 'colorist'],
  ['letterers', 'letterer'],
  ['editors', 'editor'],
  ['translators', 'translator'],
  ['issueKinds', 'issueKind'],
  ['readingDirections', 'readingDirection'],
];

const COMICS_ISSUE_SORTS: readonly string[] = ['id', 'title', 'createdAt', 'relevance'];

/** Query-параметры маршрута /comics/issues для правила умного списка комиксов. */
export function ruleToComicsParams(rule: SmartListRule): Record<string, string | string[]> {
  const normalized = normalizeSmartListRule(rule);
  const params: Record<string, string | string[]> = {};
  if (normalized.query) {
    params['search'] = normalized.query;
  }
  if (normalized.libraryId?.length) {
    params['libraryId'] = normalized.libraryId[0];
  }
  const medium = normalized.comic?.mediums?.[0];
  if (medium === 'comic' || medium === 'manga') {
    params['medium'] = medium;
  }
  if (normalized.comic) {
    for (const [key, param] of COMIC_RULE_TO_URL_PARAM) {
      const values = normalized.comic[key];
      if (Array.isArray(values) && values.length > 0) {
        params[param] = values;
      }
    }
    if (normalized.comic.specialOnly) {
      params['specialOnly'] = 'true';
    }
  }
  if (normalized.yearMin) {
    params['yearMin'] = String(normalized.yearMin);
  }
  if (normalized.yearMax) {
    params['yearMax'] = String(normalized.yearMax);
  }
  if (normalized.hideRead) {
    params['hideRead'] = 'true';
  }
  if (normalized.readingStatus?.length) {
    params['readingStatus'] = normalized.readingStatus;
  }
  const sort =
    normalized.sort && COMICS_ISSUE_SORTS.includes(normalized.sort) ? normalized.sort : 'title';
  params['sort'] = sort;
  params['order'] = sort === 'relevance' ? 'desc' : (normalized.order ?? 'asc');
  return params;
}

/** Краткая человекочитаемая сводка условий списка (значения — через перевод). */
export function ruleSummaryParts(rule: SmartListRule): Array<{ key: string; value: string }> {
  const normalized = normalizeSmartListRule(rule);
  const parts: Array<{ key: string; value: string }> = [];
  if (normalized.query) parts.push({ key: 'query', value: normalized.query });
  if (normalized.libraryId?.length) {
    parts.push({ key: 'library', value: normalized.libraryId.join(', ') });
  }
  if (normalized.genre?.length) parts.push({ key: 'genre', value: normalized.genre.join(', ') });
  if (normalized.author?.length) parts.push({ key: 'author', value: normalized.author.join(', ') });
  if (normalized.series?.length) parts.push({ key: 'series', value: normalized.series.join(', ') });
  if (normalized.readingStatus?.length) {
    parts.push({ key: 'readingStatus', value: normalized.readingStatus.join(', ') });
  }
  if (normalized.format?.length) parts.push({ key: 'format', value: normalized.format.join(', ') });
  if (normalized.language?.length) parts.push({ key: 'language', value: normalized.language.join(', ') });
  if (normalized.keyword?.length) parts.push({ key: 'keyword', value: normalized.keyword.join(', ') });
  if (normalized.isbn?.length) parts.push({ key: 'isbn', value: normalized.isbn.join(', ') });
  if (normalized.availability) {
    parts.push({ key: 'availability', value: normalized.availability });
  }
  const legacyYear = normalized.year ?? 0;
  const yearMin = normalized.yearMin || (legacyYear > 0 ? legacyYear : 0);
  const yearMax = normalized.yearMax || (legacyYear > 0 ? legacyYear : 0);
  if (yearMin > 0 && yearMin === yearMax) {
    parts.push({ key: 'year', value: String(yearMin) });
  } else {
    if (yearMin > 0) parts.push({ key: 'yearMin', value: String(yearMin) });
    if (yearMax > 0) parts.push({ key: 'yearMax', value: String(yearMax) });
  }
  if (normalized.ratingMin) {
    parts.push({ key: 'ratingMin', value: String(normalized.ratingMin) });
  }
  if (normalized.hideDuplicates) parts.push({ key: 'hideDuplicates', value: '' });
  if (normalized.hideRead) parts.push({ key: 'hideRead', value: '' });
  if (normalized.comic?.mediums?.length) {
    parts.push({ key: 'medium', value: normalized.comic.mediums.join(', ') });
  }
  if (normalized.comic?.publishers?.length) {
    parts.push({ key: 'publisher', value: normalized.comic.publishers.join(', ') });
  }
  if (normalized.comic?.writers?.length) {
    parts.push({ key: 'writer', value: normalized.comic.writers.join(', ') });
  }
  if (normalized.comic?.specialOnly) {
    parts.push({ key: 'specialOnly', value: '' });
  }
  return parts;
}
