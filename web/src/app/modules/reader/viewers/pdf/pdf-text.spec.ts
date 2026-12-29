import { describe, expect, it } from 'vitest';
import { ReaderSearchError } from '../../reader-contract';
import type { ReaderSearchRequest } from '../../reader-contract';
import { buildPageText, findPageTextMatches, highlightRectsForRange } from './pdf-text';
import type { PdfTextItemLike } from './pdf-engine';

function item(str: string, x: number, y: number, width = str.length * 6, height = 12, hasEOL = false): PdfTextItemLike {
  return { str, transform: [height, 0, 0, height, x, y], width, height, hasEOL };
}

const baseReq: ReaderSearchRequest = {
  query: '',
  mode: 'text',
  scope: 'book',
  matchCase: false,
  matchWholeWords: false,
  matchDiacritics: true,
  locale: 'ru'
};

describe('buildPageText и findPageTextMatches', () => {
  it('вставляет пробелы по горизонтальному зазору и переводы строк по baseline/hasEOL', () => {
    const info = buildPageText([
      item('Системное', 50, 700, 60),
      item('программирование', 125, 700, 110, 12, true),
      item('Глава', 50, 660, 30, 12, true),
      item('1', 100, 660, 7, 12)
    ]);
    expect(info.text).toBe('Системное программирование\nГлава\n1');
  });

  it('находит фразу, склеенную из разных text items, с точными смещениями', () => {
    const info = buildPageText([item('Введение в ', 50, 700, 60), item('системное', 115, 700, 55), item('программирование', 175, 700, 110)]);
    const matches = findPageTextMatches(info.text, { ...baseReq, query: 'системное программирование' });
    expect(matches).toHaveLength(1);
    expect(info.text.slice(matches[0].start, matches[0].end)).toBe('системное программирование');
    expect(matches[0].excerpt.pre).toContain('Введение');
  });

  it('учитывает регистр, целые слова и диакритику, а regex валидирует синтаксис', () => {
    const text = 'Мама мыла раму. Мамамыла — разные слова. Кафе café CAFÉ.';
    const mCase = findPageTextMatches(text, { ...baseReq, query: 'Мама', matchCase: true });
    expect(mCase).toHaveLength(2); // «Мама» в начале предложения и в начале «Мамамыла» (не целое слово)
    const whole = findPageTextMatches(text, { ...baseReq, query: 'мама', matchWholeWords: true });
    expect(whole).toHaveLength(1);
    const accent = findPageTextMatches(text, { ...baseReq, query: 'café', matchDiacritics: true });
    expect(accent).toHaveLength(2); // «café» и «CAFÉ» (регистр не важен), но не «Кафе»

    const rx = findPageTextMatches(text, { ...baseReq, query: 'мам\\p{L}+', mode: 'regex', matchCase: false });
    expect(rx.length).toBeGreaterThanOrEqual(2);

    expect(() => findPageTextMatches(text, { ...baseReq, query: '(', mode: 'regex' })).toThrow(ReaderSearchError);
    try {
      findPageTextMatches(text, { ...baseReq, query: '[z-a]', mode: 'regex' });
      throw new Error('expected invalid-regex');
    } catch (err) {
      expect((err as ReaderSearchError).code).toBe('invalid-regex');
    }

    // Пустые совпадения regex (a*) не зацикливают сканирование.
    const zero = findPageTextMatches('bbb', { ...baseReq, query: 'a*', mode: 'regex' });
    expect(zero).toEqual([]);
  });

  it('highlightRectsForRange переводит координаты PDF user space в координаты viewport', () => {
    const info = buildPageText([item('Hello', 100, 700, 50, 10)]);
    // Viewport: PDF y=700 → screen y = 800 - 700 = 100.
    const rects = highlightRectsForRange(info, 0, 5, [1, 0, 0, -1, 0, 800], 600, 800);
    expect(rects).toHaveLength(1);
    expect(rects[0].left).toBeCloseTo(100, 1);
    expect(rects[0].width).toBeCloseTo(50, 1);
    // top ≈ 800 - (700 + 9) = 91, bottom ≈ 800 - (700 - 2) = 102 → height ≈ 11
    expect(rects[0].top).toBeCloseTo(91, 1);
    expect(rects[0].height).toBeCloseTo(11, 1);
  });
});
