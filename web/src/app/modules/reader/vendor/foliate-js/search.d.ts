/**
 * Декларация типов для вендоренного search.js (апстрим типов не поставляет).
 * Описано только используемое Book Catalog подмножество API;
 * при обновлении вендора сверить с search.js (см. VENDORED.md).
 */

export interface SearchTextRange {
    startIndex: number
    startOffset: number
    endIndex: number
    endOffset: number
}

export interface SearchExcerpt {
    pre: string
    match: string
    post: string
}

export interface SearchResult {
    range: SearchTextRange
    excerpt: SearchExcerpt
}

export function search(
    strs: readonly string[],
    query: string,
    options?: { locales?: string; granularity?: string; sensitivity?: string }
): Generator<SearchResult>
