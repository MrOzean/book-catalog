import { cfiSectionFraction, rangeAtCharFraction } from './cfi-progress';
import { fromRange } from '../../vendor/foliate-js/epubcfi.js';

function docWithParagraphs(): Document {
  return new DOMParser().parseFromString(
    '<html><body><p>первый абзац текста</p><p>второй абзац текста</p><p>третий абзац текста</p></body></html>',
    'text/html'
  );
}

describe('cfiSectionFraction', () => {
  it('returns the text fraction at the range start, not 100%', () => {
    const doc = docWithParagraphs();
    const secondP = doc.querySelectorAll('p')[1].firstChild!;
    const range = doc.createRange();
    range.setStart(secondP, 0);
    range.setEnd(secondP, 6);
    // Имитируем книжный CFI: индексация секции `/6/4` + внутренний путь через `!`.
    const cfi = `epubcfi(/6/4!${fromRange(range)}`;

    const fraction = cfiSectionFraction(doc, cfi);
    expect(fraction).not.toBeNull();
    // 19 символов первого абзаца из ~59 — примерно 0.32, а не 0 и не 1.
    expect(fraction!).toBeGreaterThan(0.25);
    expect(fraction!).toBeLessThan(0.45);
  });

  it('returns ~0 at the start of the first paragraph', () => {
    const doc = docWithParagraphs();
    const firstP = doc.querySelector('p')!.firstChild!;
    const range = doc.createRange();
    range.setStart(firstP, 0);
    range.setEnd(firstP, 5);
    expect(cfiSectionFraction(doc, `epubcfi(/6/2!${fromRange(range)}`)).toBe(0);
  });

  it('returns null instead of 100% when the range falls back to the document node', () => {
    const doc = docWithParagraphs();
    // Несуществующий индекс ребёнка — не должен выдавать 100%.
    expect(cfiSectionFraction(doc, 'epubcfi(/6/4!/99/99)')).toBeNull();
  });
});

describe('rangeAtCharFraction', () => {
  it('places the collapsed range at the exact character offset matching the fraction', () => {
    const doc = docWithParagraphs();
    const total = doc.documentElement.textContent!.length;
    for (const fraction of [0, 0.25, 0.5, 0.75, 1]) {
      const range = rangeAtCharFraction(doc, fraction);
      const before = doc.createRange();
      before.selectNodeContents(doc.documentElement);
      before.setEnd(range.startContainer, range.startOffset);
      const offset = before.toString().length;
      expect(offset).toBe(Math.min(total, Math.floor(fraction * total)));
      // Совместимость с прямой долей текста: вернули в ту же точку (±1 символ от floor).
      const back = doc.createRange();
      back.selectNodeContents(doc.documentElement);
      back.setEnd(range.startContainer, range.startOffset);
      expect(back.toString().length / total).toBeCloseTo(fraction, 1);
    }
  });

  it('handles empty text documents and out-of-range fractions', () => {
    const doc = new DOMParser().parseFromString('<html><body><img src="a.png"/></body></html>', 'text/html');
    expect(() => rangeAtCharFraction(doc, 0.5).toString()).not.toThrow();
    const pDoc = docWithParagraphs();
    expect(rangeAtCharFraction(pDoc, -1).startOffset).toBe(0);
  });
});
