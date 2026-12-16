import { ReaderSearchError, ReaderSearchRequest } from '../../reader-contract';
import { createDocumentMatcher, excerptForRange, safeSearchLocale } from './foliate-search';

function makeDoc(html: string): Document {
  const doc = document.implementation.createHTMLDocument('section');
  doc.body.innerHTML = html;
  return doc;
}

function request(patch: Partial<ReaderSearchRequest> = {}): ReaderSearchRequest {
  return {
    query: 'мир',
    mode: 'text',
    scope: 'book',
    matchCase: false,
    matchWholeWords: false,
    matchDiacritics: false,
    locale: 'ru',
    ...patch
  };
}

function matches(doc: Document, req: ReaderSearchRequest) {
  const signal = new AbortController().signal;
  return [...createDocumentMatcher(req)(doc, signal)];
}

describe('foliate-search', () => {
  it('finds substring matches across text nodes', () => {
    const doc = makeDoc('<p>Привет <b>большой</b> мир</p><p>Мирный день</p>');

    const found = matches(doc, request({ query: 'большой мир' }));

    expect(found).toHaveLength(1);
    expect(found[0].range.toString()).toBe('большой мир');
    expect(found[0].excerpt.match).toBe('большой мир');
    expect(found[0].excerpt.pre).toBe('');
    expect(found[0].excerpt.post).toBe('');
  });

  it('gives surrounding context inside the same text node and clips a huge match', () => {
    const doc = makeDoc(
      '<p>Очень длинное предложение, в котором встречается нужное слово и продолжается дальше.</p>'
    );

    const found = matches(doc, request({ query: 'нужное слово' }));

    expect(found).toHaveLength(1);
    expect(found[0].excerpt.pre).toContain('встречается');
    expect(found[0].excerpt.match).toBe('нужное слово');
    expect(found[0].excerpt.post).toContain('и продолжается');

    const huge = excerptForRange(['x'.repeat(500)], {
      startIndex: 0,
      startOffset: 0,
      endIndex: 0,
      endOffset: 500
    });
    expect(huge.match.length).toBe(200);
    expect(huge.match.endsWith('…')).toBe(true);
  });

  it('finds several matches in document order', () => {
    const doc = makeDoc('<p>мир и ещё один мир</p><p>третий мир</p>');

    const found = matches(doc, request({ query: 'мир' }));

    expect(found).toHaveLength(3);
    expect(found.map((item) => item.range.toString())).toEqual(['мир', 'мир', 'мир']);
  });

  it('respects case, whole words and diacritics options', () => {
    const doc = makeDoc('<p>Привет, приветствие. Ёлка и елка. Café и cafe</p>');

    expect(matches(doc, request({ query: 'ПРИВЕТ' }))).toHaveLength(2);
    expect(matches(doc, request({ query: 'ПРИВЕТ', matchCase: true }))).toHaveLength(0);
    expect(matches(doc, request({ query: 'привет', matchWholeWords: true }))).toHaveLength(1);
    expect(matches(doc, request({ query: 'ёлка' }))).toHaveLength(2);
    expect(matches(doc, request({ query: 'ёлка', matchDiacritics: true }))).toHaveLength(1);
    expect(matches(doc, request({ query: 'cafe' }))).toHaveLength(2);
    expect(matches(doc, request({ query: 'cafe', matchDiacritics: true }))).toHaveLength(1);
  });

  it('supports regex mode and maps a match spanning several nodes to a Range', () => {
    const doc = makeDoc('<p id="p">foo <b>bar</b> baz</p>');

    const found = matches(doc, request({ query: 'foo\\s+bar', mode: 'regex' }));

    expect(found).toHaveLength(1);
    expect(found[0].range.toString()).toBe('foo bar');
    expect(found[0].excerpt.match).toBe('foo bar');
    expect(found[0].excerpt.pre).toBe('');
    expect(found[0].excerpt.post).toBe('');

    expect(matches(doc, request({ query: 'FOO', mode: 'regex' }))).toHaveLength(1);
    expect(matches(doc, request({ query: 'FOO', mode: 'regex', matchCase: true }))).toHaveLength(0);
  });

  it('throws invalid-regex for a broken pattern', () => {
    expect(() => createDocumentMatcher(request({ query: '(', mode: 'regex' }))).toThrow(ReaderSearchError);
    try {
      createDocumentMatcher(request({ query: '[', mode: 'regex' }));
    } catch (error) {
      expect((error as ReaderSearchError).code).toBe('invalid-regex');
    }
  });

  it('skips zero-length regex matches without looping forever', () => {
    const doc = makeDoc('<p>bbb</p>');

    expect(matches(doc, request({ query: 'a*', mode: 'regex' }))).toHaveLength(0);
    expect(matches(doc, request({ query: 'b*', mode: 'regex' })).length).toBeGreaterThan(0);
  });

  it('normalizes whitespace in excerpts across text nodes', () => {
    const excerpt = excerptForRange(['  один\n  два ', '  три\tчетыре  '], {
      startIndex: 0,
      startOffset: 8,
      endIndex: 1,
      endOffset: 5
    });

    expect(excerpt.match).toBe(' два три');
    expect(excerpt.pre).toBe('один ');
    expect(excerpt.post).toBe(' четыре');
  });

  it('falls back to en for an invalid locale', () => {
    expect(safeSearchLocale('not a locale!')).toBe('en');
    expect(safeSearchLocale('ru-RU')).toBe('ru-RU');
    expect(safeSearchLocale(undefined)).toBe('en');
  });
});
