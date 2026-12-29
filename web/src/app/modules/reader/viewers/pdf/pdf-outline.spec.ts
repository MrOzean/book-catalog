import { describe, expect, it } from 'vitest';
import { buildPageText } from './pdf-text';
import {
  buildPdfChapters,
  chapterIndexOfPage,
  linesFromPageText,
  outlineToToc,
  resolvePdfOutline,
  sectionMetasFromChapters,
  suggestHeadingsFromPages
} from './pdf-outline';
import type { PdfTextItemLike } from './pdf-engine';

describe('pdf-outline', () => {
  it('разрешает dest ссылки в индексы страниц, наследует страницу потомка и отбрасывает битые/циклические', async () => {
    const cycle: { title: string; dest: unknown; items?: unknown[] } = { title: 'Cycle', dest: ['x'] };
    cycle.items = [cycle];

    const raw = [
      { title: 'Часть I', dest: 'missing-own-dest', items: [{ title: 'Глава 1', dest: ['ref-ch1', 0, 'Fit'] }] },
      { title: 'Глава 2', dest: ['ref-ch2'], items: [] },
      { title: 'Broken', dest: 'nope' },
      cycle
    ];
    const entries = await resolvePdfOutline(
      raw as never,
      async (dest) => {
        if (Array.isArray(dest) && dest[0] === 'ref-ch1') return 4;
        if (Array.isArray(dest) && dest[0] === 'ref-ch2') return 40;
        if (Array.isArray(dest) && dest[0] === 'missing-own-dest') return null;
        return -1; // out of bounds
      },
      100
    );
    expect(entries).toHaveLength(2);
    expect(entries[0]).toMatchObject({ title: 'Часть I', pageIndex: 4 });
    expect(entries[0].children[0]).toMatchObject({ title: 'Глава 1', pageIndex: 4 });
    const toc = outlineToToc(entries);
    expect(toc[0].href).toBe('page:4');
    expect(toc[1].href).toBe('page:40');
  });

  it('строит диапазоны глав для группировки закладок и области поиска', () => {
    const chapters = buildPdfChapters(
      [
        { title: 'Вступление', pageIndex: 2, children: [] },
        { title: 'Глава 1', pageIndex: 10, children: [] },
        { title: 'Глава 2', pageIndex: 30, children: [] }
      ],
      50,
      'Без главы'
    );
    expect(chapters).toEqual([
      { startPage: 2, endPage: 10, label: 'Вступление' },
      { startPage: 10, endPage: 30, label: 'Глава 1' },
      { startPage: 30, endPage: 50, label: 'Глава 2' }
    ]);
    expect(chapterIndexOfPage(chapters, 0)).toBe(0);
    expect(chapterIndexOfPage(chapters, 10)).toBe(1);
    expect(chapterIndexOfPage(chapters, 49)).toBe(2);
    expect(sectionMetasFromChapters(chapters, 50)).toHaveLength(3);

    const fallback = buildPdfChapters([], 50, 'Вся книга');
    expect(fallback).toEqual([{ startPage: 0, endPage: 50, label: 'Вся книга' }]);
  });

  it('предлагает оглавление по крупным и нумерованным заголовкам, пропуская точки содержания', () => {
    const mk = (str: string, x: number, y: number, size: number, fontName = 'Regular', eol = true): PdfTextItemLike => ({
      str,
      transform: [size, 0, 0, size, x, y],
      width: str.length * size * 0.5,
      height: size,
      fontName,
      hasEOL: eol
    });
    const pages = [
      {
        pageIndex: 0,
        info: buildPageText([
          mk('Глава 1. Начало', 60, 720, 20, 'Bold'),
          mk('Обычный абзац текста размером двенадцать пунктов, в котором много букв для веса медианы. '.repeat(4), 60, 690, 12),
          mk('Оглавление с точками ...... 12', 60, 650, 16, 'Regular')
        ])
      },
      {
        pageIndex: 1,
        info: buildPageText([
          mk('1.2 Нумерованный раздел', 60, 700, 12.5, 'Bold'),
          mk('Текст дальше без заголовков '.repeat(6), 60, 670, 12)
        ])
      }
    ];
    // Повторяем body-текст побольше на страницах, чтобы медиана стала 12.
    const filler = buildPageText(
      Array.from({ length: 20 }, (_, i) => mk('Строка обычного текста для медианного кегля страницы '.repeat(3), 60, 600 - i * 18, 12))
    );
    pages.push({ pageIndex: 5, info: filler });
    pages.push({ pageIndex: 9, info: buildPageText([mk('Глава 2. Продолжение', 60, 720, 22, 'Bold'), ...Array.from({ length: 12 }, (_, i) => mk('Обычная строка текста с достаточным количеством символов', 60, 680 - i * 18, 12))]) });

    const suggested = suggestHeadingsFromPages(pages);
    const titles = suggested.map((s) => s.title);
    expect(titles).toContain('Глава 1. Начало');
    expect(titles).toContain('Глава 2. Продолжение');
    expect(titles.some((t) => t.includes('......'))).toBe(false);
    expect(linesFromPageText(pages[0].info)[0].text).toBe('Глава 1. Начало');
  });
});
