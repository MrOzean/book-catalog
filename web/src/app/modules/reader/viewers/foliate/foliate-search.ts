import { ReaderSearchError } from '../../reader-contract';
import type { ReaderSearchExcerpt, ReaderSearchRequest } from '../../reader-contract';
import { search } from '../../vendor/foliate-js/search.js';
import { textWalker } from '../../vendor/foliate-js/text-walker.js';

/** Длина контекста сниппета вокруг совпадения (как в foliate-js). */
const CONTEXT_LENGTH = 50;
/** Предел длины самого совпадения в сниппете (regex может совпасть с главой). */
const MATCH_MAX_LENGTH = 200;

interface TextRange {
  startIndex: number;
  startOffset: number;
  endIndex: number;
  endOffset: number;
}

/** Совпадение в документе раздела до преобразования в CFI/локатор. */
export interface FoliateTextMatch {
  range: Range;
  excerpt: ReaderSearchExcerpt;
}

/** Преобразование найденных совпадений раздела в события контракта. */
export type FoliateDocumentMatcher = (
  doc: Document,
  signal: AbortSignal
) => Generator<FoliateTextMatch>;

const normalizeWhitespace = (value: string): string => value.replace(/\s+/g, ' ');

/**
 * Сниппет вокруг диапазона в склеенном тексте текстовых узлов.
 * В отличие от апстримной makeExcerpt корректно берёт промежуточные узлы
 * (slice(startIndex + 1, endIndex)) и нормализует пробелы в совпадении.
 */
export function excerptForRange(strs: readonly string[], range: TextRange): ReaderSearchExcerpt {
  const start = strs[range.startIndex] ?? '';
  const end = strs[range.endIndex] ?? '';
  const match =
    range.startIndex === range.endIndex
      ? start.slice(range.startOffset, range.endOffset)
      : start.slice(range.startOffset) +
        strs.slice(range.startIndex + 1, range.endIndex).join('') +
        end.slice(0, range.endOffset);
  const trimmedStart = normalizeWhitespace(start.slice(0, range.startOffset)).trimStart();
  const trimmedEnd = normalizeWhitespace(end.slice(range.endOffset)).trimEnd();
  const ellipsisPre = trimmedStart.length < CONTEXT_LENGTH ? '' : '…';
  const ellipsisPost = trimmedEnd.length < CONTEXT_LENGTH ? '' : '…';
  const pre = `${ellipsisPre}${trimmedStart.slice(-CONTEXT_LENGTH)}`;
  const post = `${trimmedEnd.slice(0, CONTEXT_LENGTH)}${ellipsisPost}`;
  const normalizedMatch = normalizeWhitespace(match);
  const clippedMatch =
    normalizedMatch.length > MATCH_MAX_LENGTH
      ? `${normalizedMatch.slice(0, MATCH_MAX_LENGTH - 1)}…`
      : normalizedMatch;
  return { pre, match: clippedMatch, post };
}

/** Безопасная каноническая локаль для Intl/toLocaleLowerCase. */
export function safeSearchLocale(locale?: string): string {
  if (!locale) {
    return 'en';
  }
  try {
    return Intl.getCanonicalLocales(locale)[0] ?? 'en';
  } catch {
    return 'en';
  }
}

/** Начальная позиция диапазона в склеенном тексте: на границе узлов — начало следующего. */
function locateStart(strs: readonly string[], offset: number): { index: number; offset: number } {
  let acc = 0;
  let previousEnd: { index: number; offset: number } | null = null;
  for (let index = 0; index < strs.length; index += 1) {
    const length = strs[index].length;
    if (length === 0) {
      continue;
    }
    if (offset < acc + length) {
      return { index, offset: offset - acc };
    }
    if (offset === acc + length) {
      previousEnd = { index, offset: length };
    }
    acc += length;
  }
  return previousEnd ?? { index: 0, offset: 0 };
}

/** Конечная позиция диапазона: на границе узлов — конец предыдущего. */
function locateEnd(strs: readonly string[], offset: number): { index: number; offset: number } {
  let acc = 0;
  let previousEnd: { index: number; offset: number } | null = null;
  for (let index = 0; index < strs.length; index += 1) {
    const length = strs[index].length;
    if (length === 0) {
      continue;
    }
    if (offset <= acc + length) {
      return { index, offset: Math.max(0, offset - acc) };
    }
    acc += length;
    previousEnd = { index, offset: length };
  }
  return previousEnd ?? { index: 0, offset: 0 };
}

function lastNonEmptyIndex(strs: readonly string[]): number {
  for (let index = strs.length - 1; index >= 0; index -= 1) {
    if (strs[index].length > 0) {
      return index;
    }
  }
  return -1;
}

function compileRegex(query: string, matchCase: boolean): RegExp {
  try {
    return new RegExp(query, matchCase ? 'gu' : 'giu');
  } catch {
    throw new ReaderSearchError('invalid-regex');
  }
}

function* regexDocumentMatches(
  doc: Document,
  regex: RegExp,
  signal: AbortSignal
): Generator<FoliateTextMatch> {
  yield* textWalker(doc, function* (strs, makeRange) {
    const haystack = strs.join('');
    regex.lastIndex = 0;
    let match: RegExpExecArray | null;
    while ((match = regex.exec(haystack)) !== null) {
      if (signal.aborted) {
        return;
      }
      const start = match.index;
      const length = match[0].length;
      if (length === 0) {
        // Пустые совпадения не рисуем; сдвигаем lastIndex, чтобы не зациклиться.
        if (regex.lastIndex >= haystack.length) {
          break;
        }
        regex.lastIndex += 1;
        continue;
      }
      const end = start + length;
      const startPosition = locateStart(strs, start);
      const endPosition = locateEnd(strs, end);
      const range: TextRange = {
        startIndex: startPosition.index,
        startOffset: startPosition.offset,
        endIndex: endPosition.index,
        endOffset: endPosition.offset
      };
      yield {
        range: makeRange(range.startIndex, range.startOffset, range.endIndex, range.endOffset),
        excerpt: excerptForRange(strs, range)
      };
      if (regex.lastIndex === match.index) {
        regex.lastIndex += 1;
      }
    }
  });
}

function* textDocumentMatches(
  doc: Document,
  request: ReaderSearchRequest,
  locale: string,
  signal: AbortSignal
): Generator<FoliateTextMatch> {
  const granularity = request.matchWholeWords ? 'word' : 'grapheme';
  const sensitivity = request.matchDiacritics
    ? request.matchCase
      ? 'variant'
      : 'accent'
    : request.matchCase
      ? 'case'
      : 'base';
  yield* textWalker(doc, function* (strs, makeRange) {
    // Апстримный simpleSearch (ветка matchDiacritics) читает strs[++strIndex]
    // без проверки границы, если совпадение заканчивается в самом конце текста.
    // Сентинел в конце склеенной строки закрывает этот выход за пределы массива;
    // диапазоны реальных совпадений не затрагиваются.
    const searchStrs = [...strs, '\u0000'];
    for (const result of search(searchStrs, request.query, { locales: locale, granularity, sensitivity })) {
      if (signal.aborted) {
        return;
      }
      let range: TextRange = result.range;
      if (range.startIndex >= strs.length) {
        continue;
      }
      if (range.endIndex >= strs.length) {
        // simpleSearch закрыл совпадение на сентинеле — переносим конец на
        // последний реальный текстовый узел.
        const last = lastNonEmptyIndex(strs);
        if (last < 0) {
          continue;
        }
        range = { ...range, endIndex: last, endOffset: strs[last].length };
      }
      yield {
        range: makeRange(range.startIndex, range.startOffset, range.endIndex, range.endOffset),
        excerpt: excerptForRange(strs, range)
      };
    }
  });
}

/**
 * Собирает матчер документа под запрос. Некорректный regex падает
 * ReaderSearchError('invalid-regex') сразу, до сканирования глав.
 */
export function createDocumentMatcher(
  request: ReaderSearchRequest,
  locale: string = request.locale ?? 'en'
): FoliateDocumentMatcher {
  if (request.mode === 'regex') {
    const regex = compileRegex(request.query, request.matchCase);
    return (doc, signal) => regexDocumentMatches(doc, regex, signal);
  }
  const safeLocale = safeSearchLocale(locale);
  return (doc, signal) => textDocumentMatches(doc, request, safeLocale, signal);
}
