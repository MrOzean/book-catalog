import { search as foliateSearch } from '../../vendor/foliate-js/search.js';
import { ReaderSearchError } from '../../reader-contract';
import type { ReaderSearchExcerpt, ReaderSearchRequest } from '../../reader-contract';
import { safeSearchLocale } from '../foliate/foliate-search';
import type { PdfTextItemLike } from './pdf-engine';

const CONTEXT_LENGTH = 50;
const MATCH_MAX_LENGTH = 200;

/** Элемент текста страницы с привязкой к диапазону символов в склеенном тексте. */
export interface PdfTextSpan {
  str: string;
  /** Индексы символов [start, end) в PageTextInfo.text. */
  start: number;
  end: number;
  /** Координаты PDF user space (baseline origin, ширина/высота в pt). */
  x: number;
  y: number;
  width: number;
  height: number;
  fontName: string;
}

export interface PageTextInfo {
  text: string;
  spans: PdfTextSpan[];
}

export interface PdfTextMatch {
  start: number;
  end: number;
  excerpt: ReaderSearchExcerpt;
}

export interface PdfRect {
  left: number;
  top: number;
  width: number;
  height: number;
}

/** Локальный экстракт сниппета (делит константы с foliate-search, но не экспортирует их). */
function excerptOf(text: string, start: number, end: number): ReaderSearchExcerpt {
  const normalize = (value: string): string => value.replace(/\s+/g, ' ');
  const leftRaw = text.slice(Math.max(0, start - CONTEXT_LENGTH * 2), start);
  const rightRaw = text.slice(end, end + CONTEXT_LENGTH * 2);
  const preClean = normalize(leftRaw).trimStart();
  const postClean = normalize(rightRaw).trimEnd();
  const matchClean = normalize(text.slice(start, end)).trim();
  return {
    pre: `${preClean.length > CONTEXT_LENGTH ? '…' : ''}${preClean.slice(-CONTEXT_LENGTH)}`,
    match:
      matchClean.length > MATCH_MAX_LENGTH
        ? `${matchClean.slice(0, MATCH_MAX_LENGTH - 1)}…`
        : matchClean,
    post: `${postClean.slice(0, CONTEXT_LENGTH)}${postClean.length > CONTEXT_LENGTH ? '…' : ''}`
  };
}

/**
 * Склеивает textContent items PDF в текст страницы с пробелами между словами
 * и переносами строк по геометрии baseline/gap и флагу hasEOL. Пробелы между
 * словами обязательны: без них поиск фразы вида «системное программирование»
 * не найдёт совпадение, склеенное в «системноепрограммирование».
 */
export function buildPageText(items: readonly PdfTextItemLike[]): PageTextInfo {
  const spans: PdfTextSpan[] = [];
  let text = '';
  let lastEndX: number | null = null;
  let lastY: number | null = null;
  let lastFontHeight = 10;
  let lastHasEOL = false;
  let lastEndedWithSpace = true;

  for (const item of items) {
    const raw = typeof item?.str === 'string' ? item.str : '';
    if (!raw) {
      if (item?.hasEOL) {
        if (text.length > 0 && !text.endsWith('\n')) {
          text += '\n';
          lastHasEOL = true;
          lastEndedWithSpace = true;
        }
      }
      continue;
    }
    const t = Array.isArray(item.transform) ? item.transform : null;
    const hasGeom = !!t && t.length >= 6 && t.every((n) => Number.isFinite(n));
    const x = hasGeom ? t[4] : 0;
    const y = hasGeom ? t[5] : 0;
    const fontHeight =
      (hasGeom ? Math.hypot(t[0], t[1]) || Math.hypot(t[2], t[3]) : 0) ||
      (typeof item.height === 'number' && item.height > 0 ? Math.abs(item.height) : 10);
    const width =
      typeof item.width === 'number' && item.width > 0
        ? item.width
        : raw.length * fontHeight * 0.5;

    let separator = '';
    if (text.length > 0) {
      if (lastHasEOL) {
        separator = '\n';
      } else if (lastY !== null && hasGeom && Math.abs(y - lastY) > Math.max(lastFontHeight, fontHeight) * 0.75) {
        separator = '\n';
      } else if (!lastEndedWithSpace && !isSpaceStart(raw)) {
        if (lastEndX !== null && hasGeom) {
          const gap = x - lastEndX;
          if (gap < -fontHeight * 1.5) {
            // Возврат в начало колонки/строки без hasEOL.
            separator = '\n';
          } else if (gap > fontHeight * 0.18) {
            separator = ' ';
          }
        } else {
          // Без геометрии безопаснее разделить смежные куски пробелом.
          separator = ' ';
        }
      }
    }
    if (separator) {
      text += separator;
    }
    const start = text.length;
    text += raw;
    spans.push({
      str: raw,
      start,
      end: text.length,
      x,
      y,
      width,
      height: fontHeight,
      fontName: typeof item.fontName === 'string' ? item.fontName : ''
    });

    lastEndX = x + width;
    lastY = y;
    lastFontHeight = fontHeight;
    lastHasEOL = !!item.hasEOL;
    lastEndedWithSpace = isSpaceEnd(raw);
  }
  return { text, spans };
}

function isSpaceStart(s: string): boolean {
  return s.length > 0 && /\s/u.test(s[0]);
}

function isSpaceEnd(s: string): boolean {
  return s.length > 0 && /\s/u.test(s[s.length - 1]);
}

/**
 * Находит все совпадения на странице в координатах смещения символов текста.
 * Текстовый режим использует вендоренный search.js с сентинелом (защита от бага
 * simpleSearch в конце массива), regex — собственный RegExp с защитой от пустых
 * совпадений. Некорректный regex бросает ReaderSearchError('invalid-regex')
 * синхронно до начала сканирования страниц.
 */
export function findPageTextMatches(
  text: string,
  request: ReaderSearchRequest,
  locale = safeSearchLocale(request.locale)
): PdfTextMatch[] {
  if (!text || !request.query) {
    return [];
  }
  const out: PdfTextMatch[] = [];
  if (request.mode === 'regex') {
    let regex: RegExp;
    try {
      regex = new RegExp(request.query, request.matchCase ? 'gu' : 'giu');
    } catch {
      throw new ReaderSearchError('invalid-regex');
    }
    let match: RegExpExecArray | null;
    while ((match = regex.exec(text)) !== null) {
      const start = match.index;
      const end = start + match[0].length;
      if (end > start) {
        out.push({ start, end, excerpt: excerptOf(text, start, end) });
      }
      if (regex.lastIndex === start) {
        regex.lastIndex += 1;
      }
    }
    return out;
  }

  const granularity = request.matchWholeWords ? 'word' : 'grapheme';
  const sensitivity = request.matchDiacritics
    ? request.matchCase
      ? 'variant'
      : 'accent'
    : request.matchCase
      ? 'case'
      : 'base';
  const strs = [text, '\u0000'];
  for (const result of foliateSearch(strs, request.query, { locales: locale, granularity, sensitivity })) {
    const r = result.range;
    if (r.startIndex !== 0 || r.startOffset >= text.length) {
      continue;
    }
    const start = r.startOffset;
    // Совпадение могло закрыться на сентинеле — ограничиваем концом текста страницы.
    const end = Math.min(text.length, r.endIndex === 0 ? r.endOffset : text.length);
    if (end <= start) {
      continue;
    }
    out.push({ start, end, excerpt: excerptOf(text, start, end) });
  }
  return out;
}

function transformPoint(matrix: readonly number[], x: number, y: number): { x: number; y: number } {
  const [a = 1, b = 0, c = 0, d = 1, e = 0, f = 0] = matrix;
  return { x: a * x + c * y + e, y: b * x + d * y + f };
}

/**
 * Прямоугольники подсветки для диапазона символов [start, end) страницы в
 * CSS-координатах canvas страницы (без crop-офсета — его вычитает вызывающий).
 * Частичное попадание внутрь item аппроксимирует позицию долей длины строки.
 */
export function highlightRectsForRange(
  pageInfo: PageTextInfo,
  start: number,
  end: number,
  viewportTransform: readonly number[],
  fullWidth: number,
  fullHeight: number
): PdfRect[] {
  const rects: PdfRect[] = [];
  if (end <= start) {
    return rects;
  }
  for (const span of pageInfo.spans) {
    const ovStart = Math.max(start, span.start);
    const ovEnd = Math.min(end, span.end);
    if (ovEnd <= ovStart || span.end <= span.start) {
      continue;
    }
    const f0 = (ovStart - span.start) / (span.end - span.start);
    const f1 = (ovEnd - span.start) / (span.end - span.start);
    const x0 = span.x + span.width * f0;
    const x1 = span.x + span.width * f1;
    // PDF baseline y растёт вверх: верх глифов выше baseline на высоту шрифта.
    const yBottom = span.y - span.height * 0.2;
    const yTop = span.y + span.height * 0.9;
    const p1 = transformPoint(viewportTransform, x0, yTop);
    const p2 = transformPoint(viewportTransform, x1, yBottom);
    const left = Math.max(0, Math.min(p1.x, p2.x));
    const top = Math.max(0, Math.min(p1.y, p2.y));
    const width = Math.min(fullWidth - left, Math.max(1, Math.abs(p2.x - p1.x)));
    const height = Math.min(fullHeight - top, Math.max(2, Math.abs(p2.y - p1.y)));
    if (left >= fullWidth || top >= fullHeight) {
      continue;
    }
    rects.push({ left, top, width, height });
  }
  return rects;
}
