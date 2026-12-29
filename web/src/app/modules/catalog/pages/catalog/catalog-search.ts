import type { SearchService } from '@app/api/generated/services/SearchService';
import { LIBRARY_KIND_BOOKS } from '@app/services/library-kind';
import { CatalogQuery } from '../../catalog-query';

export const CATALOG_PAGE_SIZE = 24;
/** Крупная порция для восстановления глубоко пролистанной ленты (бэкенд принимает до 200). */
export const CATALOG_RESTORE_PAGE_SIZE = 100;

type CatalogSearchParams = Parameters<SearchService['getApiV1SearchPublications']>[0];

/** Параметры поискового API из состояния URL и позиции листания. */
export function catalogSearchParams(
  query: CatalogQuery,
  pageNumber: number,
  cursor = '',
  pageSize = CATALOG_PAGE_SIZE,
): CatalogSearchParams {
  const list = (values: string[]): string[] | undefined => (values.length ? values : undefined);
  return {
    // Только книжные библиотеки: иначе выпуски комиксов из общей таблицы
    // publications (в т.ч. чанки во время импорта) попадают в каталог книг.
    kind: LIBRARY_KIND_BOOKS,
    libraryId: list(query.libraryIds),
    // page и cursor несовместимы: с известным курсором номер страницы не отправляем.
    page: cursor ? undefined : pageNumber,
    cursor: cursor || undefined,
    pageSize,
    format: list(query.formats),
    availability: query.availability || undefined,
    language: list(query.languages),
    author: list(query.authors),
    series: list(query.series),
    genre: list(query.genres),
    keyword: list(query.keywords),
    isbn: list(query.isbns),
    yearMin: query.yearMin > 0 ? query.yearMin : undefined,
    yearMax: query.yearMax > 0 ? query.yearMax : undefined,
    ratingMin: query.ratingMin > 0 ? query.ratingMin : undefined,
    sort: query.sort,
    order: query.order,
    query: query.q || undefined,
    hideDuplicates: query.hideDuplicates || undefined,
    hideRead: query.hideRead || undefined,
    readingStatus: list(query.readingStatuses),
  };
}

/**
 * Сообщение бэкенда из тела ошибки (формат {error: "..."} у 400-х валидации
 * фильтров). Сгенерированный клиент отдаёт тело то строкой, то объектом —
 * пробуем оба.
 */
export function backendErrorMessage(err: unknown): string | null {
  const body = (err as { error?: unknown } | null)?.error;
  if (typeof body === 'string') {
    try {
      return (JSON.parse(body) as { error?: string }).error ?? body;
    } catch {
      return body;
    }
  }
  if (body && typeof body === 'object') {
    return (body as { error?: string }).error ?? null;
  }
  return null;
}
