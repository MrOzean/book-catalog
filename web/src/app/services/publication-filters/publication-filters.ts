/**
 * Общая модель фильтров поиска публикаций: одна и та же у каталога
 * (URL query-параметры) и у правил умных списков.
 */
export interface PublicationFilters {
  /** Текстовый запрос. */
  q: string;
  /** Библиотеки фильтра (OR); пустой список — все библиотеки. */
  libraryIds: string[];
  /** Форматы файлов (OR): fb2/epub/pdf. */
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
  hideDuplicates: boolean;
  /** Скрыть прочитанное текущим пользователем (статус done или fraction ≥ 0.98). */
  hideRead: boolean;
  /** Эффективный статус чтения (OR): notstarted/want/reading/done. */
  readingStatuses: string[];
}

export const DEFAULT_PUBLICATION_FILTERS: PublicationFilters = {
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
  hideDuplicates: false,
  hideRead: false,
  readingStatuses: [],
};

/** Ключи контролов фильтров (подмножество можно рендерить на форме/панели). */
export const PUBLICATION_FILTER_KEYS = [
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
  'readingStatus',
] as const;

export type PublicationFilterKey = (typeof PUBLICATION_FILTER_KEYS)[number];

/** Подпись языка для мультиселекта (код + человеческое название). */
export interface LanguageOption {
  code: string;
  label: string;
}

/**
 * Патч фильтров в ключах query-параметров каталога: каталог мёржит его
 * в URL, умный список накладывает на своё состояние через
 * applyPublicationFilterPatch. `null` — снять фильтр.
 */
export type PublicationFilterPatch = Record<
  string,
  string | number | boolean | string[] | null
> & {
  q?: string | null;
  libraryId?: string[] | null;
  format?: string[] | null;
  availability?: string | null;
  language?: string[] | null;
  author?: string[] | null;
  series?: string[] | null;
  genre?: string[] | null;
  keyword?: string[] | null;
  isbn?: string[] | null;
  yearMin?: number | null;
  yearMax?: number | null;
  ratingMin?: number | null;
  hideDuplicates?: boolean | null;
  hideRead?: boolean | null;
  readingStatus?: string[] | null;
};

const READING_STATUS_VALUES = ['notstarted', 'want', 'reading', 'done'] as const;

function cleanList(values: string[] | null | undefined): string[] {
  return (values ?? []).map((value) => value.trim()).filter((value) => value !== '');
}

function nonNegativeInt(value: number | null | undefined): number {
  return typeof value === 'number' && Number.isInteger(value) && value > 0 ? value : 0;
}

/**
 * Накладывает патч на модель фильтров. Ключи патча — как в URL каталога,
 * поэтому списки называются в единственном числе (libraryId → libraryIds).
 */
export function applyPublicationFilterPatch(
  filters: PublicationFilters,
  patch: PublicationFilterPatch,
): PublicationFilters {
  const next: PublicationFilters = { ...filters };
  if (patch['q'] !== undefined) {
    next.q = (patch['q'] ?? '').toString();
  }
  if (patch['libraryId'] !== undefined) {
    next.libraryIds = cleanList(Array.isArray(patch['libraryId']) ? patch['libraryId'] : null);
  }
  if (patch['format'] !== undefined) {
    next.formats = cleanList(Array.isArray(patch['format']) ? patch['format'] : null).filter(
      (format) => format === 'fb2' || format === 'epub' || format === 'pdf',
    );
  }
  if (patch['availability'] !== undefined) {
    const availability = patch['availability'];
    next.availability =
      availability === 'available' || availability === 'missing' ? availability : '';
  }
  if (patch['language'] !== undefined) {
    next.languages = cleanList(Array.isArray(patch['language']) ? patch['language'] : null);
  }
  if (patch['author'] !== undefined) {
    next.authors = cleanList(Array.isArray(patch['author']) ? patch['author'] : null);
  }
  if (patch['series'] !== undefined) {
    next.series = cleanList(Array.isArray(patch['series']) ? patch['series'] : null);
  }
  if (patch['genre'] !== undefined) {
    next.genres = cleanList(Array.isArray(patch['genre']) ? patch['genre'] : null);
  }
  if (patch['keyword'] !== undefined) {
    next.keywords = cleanList(Array.isArray(patch['keyword']) ? patch['keyword'] : null);
  }
  if (patch['isbn'] !== undefined) {
    next.isbns = cleanList(Array.isArray(patch['isbn']) ? patch['isbn'] : null);
  }
  if (patch['yearMin'] !== undefined) {
    next.yearMin = nonNegativeInt(patch['yearMin'] as number | null);
  }
  if (patch['yearMax'] !== undefined) {
    next.yearMax = nonNegativeInt(patch['yearMax'] as number | null);
  }
  if (patch['ratingMin'] !== undefined) {
    const rating = nonNegativeInt(patch['ratingMin'] as number | null);
    next.ratingMin = rating >= 1 && rating <= 10 ? rating : 0;
  }
  if (patch['hideDuplicates'] !== undefined) {
    next.hideDuplicates = patch['hideDuplicates'] === true;
  }
  if (patch['hideRead'] !== undefined) {
    next.hideRead = patch['hideRead'] === true;
  }
  if (patch['readingStatus'] !== undefined) {
    next.readingStatuses = cleanList(
      Array.isArray(patch['readingStatus']) ? patch['readingStatus'] : null,
    )
      .map((value) => value.toLowerCase())
      .filter((value) =>
        (READING_STATUS_VALUES as readonly string[]).includes(value),
      );
  }
  return next;
}
