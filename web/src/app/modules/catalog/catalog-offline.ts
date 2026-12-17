import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { DownloadDoc } from '@app/services/books/download-manager.service';
import type { CatalogQuery } from './catalog-query';

/**
 * Фильтры каталога, которые невозможно корректно применить к локальным
 * манифестам скачанных книг: библиотеки и их список живут на сервере,
 * доступность относится к серверному диску, статусы чтения и дубликаты
 * считает backend, а серии/ключевые слова/ISBN/год/рейтинг в манифестах
 * загрузок не сохраняются. В офлайне они сбрасываются из URL и блокируются.
 */
export const OFFLINE_UNSUPPORTED_PARAMS = [
  'libraryId',
  'availability',
  'hideDuplicates',
  'hideRead',
  'readingStatus',
  'series',
  'keyword',
  'isbn',
  'year',
  'yearMin',
  'yearMax',
  'ratingMin'
] as const;

export type OfflineUnsupportedParam = (typeof OFFLINE_UNSUPPORTED_PARAMS)[number];

/**
 * Возвращает patch query-параметров для сброса неподдерживаемых офлайн
 * фильтров (или null, если сбрасывать нечего).
 */
export function offlineFilterResetPatch(query: CatalogQuery): Record<string, null> | null {
  const patch: Record<string, null> = {};
  if (query.libraryIds.length) {
    patch['libraryId'] = null;
  }
  if (query.availability) {
    patch['availability'] = null;
  }
  if (query.hideDuplicates) {
    patch['hideDuplicates'] = null;
  }
  if (query.hideRead) {
    patch['hideRead'] = null;
  }
  if (query.readingStatuses.length) {
    patch['readingStatus'] = null;
  }
  if (query.series.length) {
    patch['series'] = null;
  }
  if (query.keywords.length) {
    patch['keyword'] = null;
  }
  if (query.isbns.length) {
    patch['isbn'] = null;
  }
  if (query.yearMin > 0) {
    patch['yearMin'] = null;
  }
  if (query.yearMax > 0) {
    patch['yearMax'] = null;
  }
  if (query.ratingMin > 0) {
    patch['ratingMin'] = null;
  }
  return Object.keys(patch).length ? patch : null;
}

/** Нормализация текста для локального поиска (как в панели «На устройстве»). */
export function normalizeOfflineText(value: string): string {
  return value.toLowerCase().replaceAll('ё', 'е');
}

/** Маппинг готового манифеста загрузки в модель карточки каталога. */
export function downloadToPublication(doc: DownloadDoc): catalog_Publication {
  return {
    id: doc.publicationId,
    title: doc.title,
    authors: doc.authors.map((name) => ({ name })),
    language: doc.language,
    genres: doc.genres,
    annotation: doc.annotation,
    createdAt: doc.createdAt,
    file: {
      id: doc.fileId,
      format: doc.format,
      size: doc.bytesTotal,
      availability: 'available'
    }
  };
}

export interface OfflineSearchResult {
  items: catalog_Publication[];
  hasMore: boolean;
}

/**
 * Локальный поиск и фильтрация по готовым (state === 'ready') загрузкам.
 * Фильтры внутри группы объединяются по OR, между группами — по AND (как в API).
 */
export function searchOfflineCatalog(
  docs: readonly DownloadDoc[],
  query: CatalogQuery,
  options: { page: number; pageSize: number }
): OfflineSearchResult {
  const needle = normalizeOfflineText(query.q.trim());
  const formats = query.formats.map((format) => format.toLowerCase());
  const languages = query.languages;
  const authors = query.authors.map(normalizeOfflineText);
  const genres = query.genres;

  const matched = docs
    .filter((doc) => doc.state === 'ready')
    .filter((doc) => {
      if (needle) {
        const haystack = normalizeOfflineText(
          [doc.title, doc.authors.join(' '), doc.genres.join(' '), doc.annotation].join(' ')
        );
        if (!haystack.includes(needle)) {
          return false;
        }
      }
      if (formats.length && !formats.includes(doc.format.toLowerCase())) {
        return false;
      }
      if (languages.length && !languages.includes(doc.language)) {
        return false;
      }
      if (
        authors.length &&
        !authors.some((author) => doc.authors.some((name) => normalizeOfflineText(name).includes(author)))
      ) {
        return false;
      }
      if (genres.length && !genres.some((genre) => doc.genres.includes(genre))) {
        return false;
      }
      return true;
    });

  const direction = query.order === 'desc' ? -1 : 1;
  const sorted = [...matched].sort((a, b) => {
    if (query.sort === 'createdAt') {
      const cmp = a.createdAt.localeCompare(b.createdAt) || a.title.localeCompare(b.title);
      return cmp * direction;
    }
    if (query.sort === 'relevance' && needle) {
      const score = (doc: DownloadDoc): number => {
        const title = normalizeOfflineText(doc.title);
        if (title.startsWith(needle)) {
          return 3;
        }
        if (title.includes(needle)) {
          return 2;
        }
        return 1;
      };
      const diff = score(b) - score(a);
      if (diff !== 0) {
        return diff;
      }
    }
    return a.title.localeCompare(b.title, undefined, { sensitivity: 'base' }) * (query.sort === 'relevance' ? 1 : direction);
  });

  const page = Math.max(1, options.page);
  const start = (page - 1) * options.pageSize;
  return {
    items: sorted.slice(start, start + options.pageSize).map(downloadToPublication),
    hasMore: start + options.pageSize < sorted.length
  };
}

/** Коды языков, встречающиеся среди скачанных книг (в алфавите названий — на стороне UI). */
export function offlineLanguageCodes(docs: readonly DownloadDoc[]): string[] {
  const codes = new Set<string>();
  for (const doc of docs) {
    if (doc.state === 'ready' && doc.language) {
      codes.add(doc.language);
    }
  }
  return [...codes].sort();
}

/** Коды жанров скачанных книг для обрезки дерева жанров офлайн. */
export function offlineGenreCodes(docs: readonly DownloadDoc[]): Set<string> {
  const codes = new Set<string>();
  for (const doc of docs) {
    if (doc.state !== 'ready') {
      continue;
    }
    for (const genre of doc.genres) {
      if (genre) {
        codes.add(genre);
      }
    }
  }
  return codes;
}

/** Уникальные имена авторов скачанных книг для локальных подсказок фильтра. */
export function offlineAuthorNames(docs: readonly DownloadDoc[]): string[] {
  const names = new Set<string>();
  for (const doc of docs) {
    if (doc.state !== 'ready') {
      continue;
    }
    for (const author of doc.authors) {
      const name = author.trim();
      if (name) {
        names.add(name);
      }
    }
  }
  return [...names].sort((a, b) => a.localeCompare(b));
}
