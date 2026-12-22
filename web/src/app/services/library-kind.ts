import type { catalog_LibraryKind } from '@app/api/generated/models/catalog_LibraryKind';

/**
 * Тип содержимого библиотеки (книги / комиксы). Значения совпадают с
 * сгенерированным catalog_LibraryKind — массив привязан к нему через
 * satisfies, при добавлении вида на backend константу допишут сюда же.
 * Сравнения kind в UI идут только через эти константы, не строковыми
 * литералами.
 */
export const LIBRARY_KIND_BOOKS = 'books';
export const LIBRARY_KIND_COMICS = 'comics';

export const LIBRARY_KINDS = [LIBRARY_KIND_BOOKS, LIBRARY_KIND_COMICS] as const satisfies readonly catalog_LibraryKind[];

export type LibraryKind = (typeof LIBRARY_KINDS)[number];
