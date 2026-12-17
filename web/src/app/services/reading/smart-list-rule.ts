import {
  DEFAULT_PUBLICATION_FILTERS,
  PublicationFilters,
} from '@app/services/publication-filters/publication-filters';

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
  return parts;
}
