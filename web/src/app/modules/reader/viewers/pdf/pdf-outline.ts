import type { ReaderSectionInfo, ReaderTocItem } from '../../reader-contract';
import type { PdfOutlineNodeLike } from './pdf-engine';
import type { PageTextInfo, PdfTextSpan } from './pdf-text';

/** Узел оглавления PDF с уже разрешённым нулевым индексом страницы. */
export interface PdfOutlineEntry {
  title: string;
  pageIndex: number;
  children: PdfOutlineEntry[];
}

/** Диапазон страниц [startPage, endPage) одной главы/раздела верхнего уровня. */
export interface PdfChapterRange {
  startPage: number;
  endPage: number;
  label: string;
}

export type PdfPageIndexResolver = (dest: unknown) => Promise<number | null>;

const MAX_OUTLINE_DEPTH = 24;
const MAX_OUTLINE_NODES = 20_000;

/**
 * Разрешает dest/outline targets PDF.js в индексы страниц (0-based).
 * Узел без собственного разрешимого dest, но с потомками, получает страницу
 * первого разрешённого потомка (частый случай: пункт-контейнер части книги).
 * Устойчив к циклическим ссылкам и битым dest.
 */
export async function resolvePdfOutline(
  raw: PdfOutlineNodeLike[] | null | undefined,
  resolvePageIndex: PdfPageIndexResolver,
  totalPages: number,
  signal?: AbortSignal
): Promise<PdfOutlineEntry[]> {
  let budget = MAX_OUTLINE_NODES;
  const visited = new Set<object>();

  async function walk(
    nodes: readonly PdfOutlineNodeLike[] | undefined,
    depth: number
  ): Promise<PdfOutlineEntry[]> {
    if (!nodes || depth > MAX_OUTLINE_DEPTH || signal?.aborted || budget <= 0) {
      return [];
    }
    const out: PdfOutlineEntry[] = [];
    for (const node of nodes) {
      if (!node || typeof node !== 'object' || signal?.aborted) {
        continue;
      }
      if (visited.has(node)) {
        continue;
      }
      visited.add(node);
      if (budget-- <= 0) {
        break;
      }
      const children = await walk(node.items, depth + 1);
      let pageIndex: number | null = null;
      if (node.dest != null) {
        try {
          const resolved = await resolvePageIndex(node.dest);
          if (
            resolved !== null &&
            Number.isInteger(resolved) &&
            resolved >= 0 &&
            resolved < totalPages
          ) {
            pageIndex = resolved;
          }
        } catch {
          pageIndex = null;
        }
      }
      if (pageIndex === null && children.length > 0) {
        pageIndex = children[0].pageIndex;
      }
      if (pageIndex !== null) {
        out.push({
          title: cleanTitle(node.title, ''),
          pageIndex,
          children
        });
      }
    }
    return out;
  }

  return walk(raw ?? undefined, 0);
}

function cleanTitle(value: unknown, fallback: string): string {
  if (typeof value !== 'string') {
    return fallback;
  }
  const cleaned = value.replace(/\s+/g, ' ').trim();
  return cleaned || fallback;
}

/** Преобразует разрешённое оглавление PDF в форматный TOC читалки (`page:N`). */
export function outlineToToc(entries: readonly PdfOutlineEntry[], untitledLabel = ''): ReaderTocItem[] {
  return entries.map((entry) => ({
    label: entry.title || untitledLabel || `Page ${entry.pageIndex + 1}`,
    href: `page:${entry.pageIndex}`,
    ...(entry.children.length ? { subitems: outlineToToc(entry.children, untitledLabel) } : {})
  }));
}

/**
 * Главы/разделы верхнего уровня для группировки закладок и области поиска
 * «текущая глава». Без оглавления — одна секция «вся книга» (index 0).
 */
export function buildPdfChapters(
  outline: readonly PdfOutlineEntry[],
  totalPages: number,
  untitledLabel: string
): PdfChapterRange[] {
  if (totalPages <= 0) {
    return [];
  }
  const points: Array<{ page: number; label: string }> = [];
  const seenPages = new Set<number>();
  for (const entry of outline) {
    if (entry.pageIndex < 0 || entry.pageIndex >= totalPages || seenPages.has(entry.pageIndex)) {
      continue;
    }
    seenPages.add(entry.pageIndex);
    points.push({
      page: entry.pageIndex,
      label: entry.title || untitledLabel
    });
  }
  points.sort((a, b) => a.page - b.page);
  if (points.length === 0) {
    return [{ startPage: 0, endPage: totalPages, label: untitledLabel }];
  }
  return points.map((point, index) => ({
    startPage: point.page,
    endPage: index + 1 < points.length ? points[index + 1].page : totalPages,
    label: point.label
  }));
}

export function chapterIndexOfPage(chapters: readonly PdfChapterRange[], page: number): number | null {
  if (chapters.length === 0 || page < 0) {
    return null;
  }
  let found = 0;
  for (let i = 0; i < chapters.length; i += 1) {
    if (chapters[i].startPage <= page) {
      found = i;
    } else {
      break;
    }
  }
  return found;
}

export function sectionMetasFromChapters(
  chapters: readonly PdfChapterRange[],
  totalPages: number
): ReaderSectionInfo[] {
  return chapters.map((chapter, index) => ({
    index,
    total: chapters.length,
    fraction: totalPages > 0 ? chapter.startPage / totalPages : 0,
    label: chapter.label
  }));
}

/** Строка страницы с объединёнными по baseline span'ами и максимальным кеглем. */
export interface PdfTextLine {
  y: number;
  text: string;
  maxHeight: number;
  fontNames: string[];
}

/** Собирает визуальные строки страницы из span'ов (группировка по y с допуском). */
export function linesFromPageText(pageInfo: PageTextInfo): PdfTextLine[] {
  const sorted = [...pageInfo.spans]
    .filter((span) => span.str.trim().length > 0)
    .sort((a, b) => (Math.abs(b.y - a.y) > 3 ? b.y - a.y : a.x - b.x));
  const groups: PdfTextSpan[][] = [];
  for (const span of sorted) {
    const lastGroup = groups[groups.length - 1];
    const lastY = lastGroup ? lastGroup[0].y : NaN;
    if (lastGroup && Math.abs(span.y - lastY) <= 3) {
      lastGroup.push(span);
    } else {
      groups.push([span]);
    }
  }
  return groups.map((group) => {
    const ordered = [...group].sort((a, b) => a.x - b.x);
    let text = '';
    for (const span of ordered) {
      if (text && !/\s$/.test(text) && !/^\s/.test(span.str)) {
        text += ' ';
      }
      text += span.str;
    }
    text = text.replace(/\s+/g, ' ').trim();
    const maxHeight = group.reduce((m, s) => Math.max(m, s.height), 0);
    return {
      y: group[0].y,
      text,
      maxHeight,
      fontNames: group.map((s) => s.fontName).filter(Boolean)
    };
  });
}

function characterWeightedMedian(values: readonly number[], weights: readonly number[]): number {
  if (values.length === 0) {
    return 0;
  }
  const entries = values.map((v, i) => ({ v, w: Math.max(1, weights[i]) })).sort((a, b) => a.v - b.v);
  const totalWeight = entries.reduce((s, e) => s + e.w, 0);
  let acc = 0;
  for (const entry of entries) {
    acc += entry.w;
    if (acc >= totalWeight / 2) {
      return entry.v;
    }
  }
  return entries[entries.length - 1].v;
}

const CHAPTER_WORD_RE =
  /^(?:chapter|глава|part|часть|book|книга|section|раздел|appendix|приложение)\s+(?:\d{1,4}|[ivxlcdm]{1,10})(?:[.):—–\s]|$)/i;
const NUMBERED_HEADING_RE = /^\d+(?:\.\d+){0,3}[.)]?\s+\p{L}/u;
const TOC_DOTS_RE = /\.{4,}\s*\d+\s*$/;

export interface PdfHeadingSuggestionOptions {
  /** Множитель кегля к телу страницы для выделения заголовка (по умолчанию 1.3). */
  sizeRatio?: number;
  /** Максимум предложенных заголовков (по умолчанию 500). */
  maxItems?: number;
}

/**
 * Предлагаемое оглавление по заголовкам для PDF без встроенного outline.
 * Вход — порядково отсортированные страницы с их PageTextInfo. Кегль тела
 * считается медианой, взвешенной по числу символов, чтобы один крупный титул
 * не маскировал типичный размер текста. Строки содержания с точками-отбивками
 * (`... 12`) пропускаются, дубликаты на одной странице схлопываются.
 */
export function suggestHeadingsFromPages(
  pages: ReadonlyArray<{ pageIndex: number; info: PageTextInfo }>,
  options: PdfHeadingSuggestionOptions = {}
): PdfOutlineEntry[] {
  const ratio = options.sizeRatio ?? 1.3;
  const maxItems = options.maxItems ?? 500;
  const heights: number[] = [];
  const weights: number[] = [];
  const pageLines = pages.map(({ pageIndex, info }) => {
    const lines = linesFromPageText(info);
    for (const span of info.spans) {
      if (span.str.trim().length >= 3 && span.height > 0) {
        heights.push(span.height);
        weights.push(Math.min(span.str.trim().length, 300));
      }
    }
    return { pageIndex, lines };
  });
  const bodyHeight = characterWeightedMedian(heights, weights);
  if (bodyHeight <= 0) {
    return [];
  }

  const out: PdfOutlineEntry[] = [];
  for (const { pageIndex, lines } of pageLines) {
    const seenOnPage = new Set<string>();
    for (const line of lines) {
      const text = line.text;
      if (text.length < 3 || text.length > 140 || TOC_DOTS_RE.test(text)) {
        continue;
      }
      const key = text.toLowerCase();
      if (seenOnPage.has(key)) {
        continue;
      }
      const isBig = line.maxHeight >= bodyHeight * ratio && line.maxHeight <= bodyHeight * 4.5;
      const bold = line.fontNames.some((name) => /bold|black|semibold|demi/i.test(name));
      const isNumberedHeading = NUMBERED_HEADING_RE.test(text) && line.maxHeight >= bodyHeight * 1.05;
      const isChapterWord = CHAPTER_WORD_RE.test(text);
      if (!(isBig || isNumberedHeading || (isChapterWord && (bold || line.maxHeight >= bodyHeight)))) {
        continue;
      }
      seenOnPage.add(key);
      out.push({ title: text, pageIndex, children: [] });
      if (out.length >= maxItems) {
        return out;
      }
    }
  }
  return out;
}
