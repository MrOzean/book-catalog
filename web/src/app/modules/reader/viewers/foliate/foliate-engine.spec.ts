import { toLocator } from '@app/services/reading/reader-locator';
import { ReaderSearchError } from '../../reader-contract';
import type { ReaderSearchEvent, ReaderSearchRequest } from '../../reader-contract';
import { FoliateEngine } from './foliate-engine';

function makeDoc(html: string): Document {
  const doc = document.implementation.createHTMLDocument('section');
  doc.body.innerHTML = html;
  return doc;
}

interface FakeOverlayer {
  add: ReturnType<typeof vi.fn>;
  remove: ReturnType<typeof vi.fn>;
}

function searchRequest(patch: Partial<ReaderSearchRequest> = {}): ReaderSearchRequest {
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

/** Минимальный view для проверки поиска без импорта вендоренного custom element. */
function attachFakeView(engine: FoliateEngine) {
  const docs = [
    makeDoc('<p>Первый мир и ещё один мир.</p>'),
    makeDoc('<p>Второй раздел без совпадений.</p>'),
    makeDoc('<p>Третий мир.</p>')
  ];
  const ranges = new Map<string, { index: number; range: Range }>();
  let counter = 0;
  const overlayers: FakeOverlayer[] = docs.map(() => ({ add: vi.fn(), remove: vi.fn() }));
  const contents = docs.map((doc, index) => ({ index, doc, overlayer: overlayers[index] }));
  const view = {
    book: {
      toc: [
        { label: 'Глава 1', href: 'c1' },
        { label: 'Глава 2', href: 'c2' },
        { label: 'Глава 3', href: 'c3' }
      ],
      sections: docs.map((doc, index) => ({
        createDocument: vi.fn(async () => doc),
        index,
        size: doc.documentElement.textContent?.length ?? 1
      }))
    },
    resolveNavigation: vi.fn((target: unknown) => {
      if (target === 'c1') return { index: 0 };
      if (target === 'c2') return { index: 1 };
      if (target === 'c3') return { index: 2 };
      if (typeof target === 'string' && ranges.has(target)) {
        return { index: ranges.get(target)!.index };
      }
      return undefined;
    }),
    getCFI: vi.fn((index: number, range: Range) => {
      counter += 1;
      // jsdom не реализует Range.getClientRects — движку достаточно наличия метода.
      if (typeof range.getClientRects !== 'function') {
        Object.defineProperty(range, 'getClientRects', { value: () => [] });
      }
      const cfi = `/6/${index}!/4/${counter}`;
      ranges.set(cfi, { index, range });
      return cfi;
    }),
    resolveCFI: vi.fn((cfi: string) => {
      const entry = ranges.get(cfi);
      if (!entry) return undefined;
      return {
        index: entry.index,
        anchor: () => entry.range
      };
    }),
    renderer: {
      getContents: vi.fn(() => contents)
    }
  };
  (engine as unknown as { view: unknown }).view = view;
  return { view, docs, overlayers };
}

async function collect(iterable: AsyncIterable<ReaderSearchEvent>): Promise<ReaderSearchEvent[]> {
  const events: ReaderSearchEvent[] = [];
  for await (const event of iterable) {
    events.push(event);
  }
  return events;
}

describe('FoliateEngine.goToTextFraction', () => {
  it('jumps to a character range by text weight, not scrollable pixels', async () => {
    const doc = makeDoc('<p>' + 'а'.repeat(300) + '</p>');
    const totalChars = doc.documentElement.textContent!.length;
    const charOffsetOf = (range: Range): number => {
      const before = doc.createRange();
      before.selectNodeContents(doc.documentElement);
      before.setEnd(range.startContainer, range.startOffset);
      return before.toString().length;
    };
    const goTo = vi.fn();
    const view = {
      book: {
        sections: [{ size: 100 }, { size: 300 }, { size: 500, linear: 'no' }]
      },
      goToFraction: vi.fn(async () => undefined),
      renderer: { goTo }
    };
    const engine = new FoliateEngine();
    (engine as unknown as { view: unknown }).view = view;

    // fraction=0.5 от веса 400 = 200: раздел 0 (вес 100) пройден целиком,
    // в разделе 1 остаёмся на доле 100/300 от текста (100-й символ из 300).
    await engine.goToTextFraction(0.5);
    expect(goTo).toHaveBeenCalledTimes(1);
    const call0 = goTo.mock.calls[0]![0] as { index: number; anchor: (d: Document) => Range };
    expect(call0.index).toBe(1);
    const expectedOffset = Math.floor((100 / 300) * totalChars);
    expect(charOffsetOf(call0.anchor(doc))).toBe(expectedOffset);

    // Границы 0 и 1 не падают и ведут на границы разделов с весом (без linear=no).
    await engine.goToTextFraction(0);
    const callStart = goTo.mock.calls[1]![0] as { index: number; anchor: (d: Document) => Range };
    expect(callStart.index).toBe(0);
    expect(charOffsetOf(callStart.anchor(doc))).toBe(0);

    await engine.goToTextFraction(1);
    const callEnd = goTo.mock.calls[2]![0] as { index: number; anchor: (d: Document) => Range };
    expect(callEnd.index).toBe(1);
    expect(charOffsetOf(callEnd.anchor(doc))).toBe(totalChars);
  });
});

describe('FoliateEngine search', () => {
  it('searches all sections progressively and yields locators with snippets', async () => {
    const engine = new FoliateEngine();
    const { view, docs } = attachFakeView(engine);

    const events = await collect(engine.search(searchRequest(), new AbortController().signal));

    const sections = events.filter((event) => event.type === 'matches');
    expect(sections).toHaveLength(2);
    expect(sections[0]).toMatchObject({
      type: 'matches',
      sectionIndex: 0,
      label: 'Глава 1'
    });
    if (sections[0].type === 'matches') {
      expect(sections[0].items).toHaveLength(2);
      expect(sections[0].items[0].locator).toEqual(toLocator('/6/0!/4/1'));
      expect(sections[0].items[0].excerpt.match).toBe('мир');
      expect(sections[0].items[0].fraction).toBeGreaterThan(0);
      expect(sections[0].items[0].fraction).toBeLessThan(sections[0].items[1].fraction);
      expect(sections[0].items[1].fraction).toBeLessThan(1);
    }
    if (sections[1].type === 'matches') {
      expect(sections[1].sectionIndex).toBe(2);
      expect(sections[1].items).toHaveLength(1);
      if (sections[0].type === 'matches') {
        expect(sections[1].items[0].fraction).toBeGreaterThan(sections[0].items[1].fraction);
      }
    }
    expect(events.filter((event) => event.type === 'progress')).toEqual([
      { type: 'progress', scanned: 1, total: 3 },
      { type: 'progress', scanned: 2, total: 3 },
      { type: 'progress', scanned: 3, total: 3 }
    ]);
    expect(events.at(-1)).toEqual({ type: 'done' });
    expect(docs).toHaveLength(3);
    expect(view.getCFI).toHaveBeenCalledTimes(3);
  });

  it('limits the search to the current chapter when sectionIndex is set', async () => {
    const engine = new FoliateEngine();
    attachFakeView(engine);

    const events = await collect(
      engine.search(searchRequest({ scope: 'section', sectionIndex: 2 }), new AbortController().signal)
    );

    const sections = events.filter((event) => event.type === 'matches');
    expect(sections).toHaveLength(1);
    expect(sections[0]).toMatchObject({ sectionIndex: 2, label: 'Глава 3' });
    expect(events.filter((event) => event.type === 'progress')).toEqual([
      { type: 'progress', scanned: 1, total: 1 }
    ]);
  });

  it('rejects an invalid regex before scanning sections', async () => {
    const engine = new FoliateEngine();
    const { docs } = attachFakeView(engine);

    await expect(
      collect(engine.search(searchRequest({ query: '(', mode: 'regex' }), new AbortController().signal))
    ).rejects.toBeInstanceOf(ReaderSearchError);
    expect(docs[0].body.innerHTML).not.toBe('');
  });

  it('stops on an aborted signal without yielding results', async () => {
    const engine = new FoliateEngine();
    attachFakeView(engine);
    const abort = new AbortController();
    abort.abort();

    const events = await collect(engine.search(searchRequest(), abort.signal));

    expect(events).toEqual([]);
  });

  it('draws soft and current highlights, cleans them up and ignores non-search CFI', async () => {
    const engine = new FoliateEngine();
    const { overlayers } = attachFakeView(engine);

    await collect(engine.search(searchRequest(), new AbortController().signal));
    const firstSection = overlayers[0];
    expect(firstSection.add).toHaveBeenCalledTimes(2);
    const matchKey = firstSection.add.mock.calls[0][0] as string;
    expect(matchKey.startsWith('foliate-search:')).toBe(true);

    const drawMatch = firstSection.add.mock.calls[0][2] as (rects: DOMRect[]) => SVGElement;
    expect(drawMatch([]).style.opacity).toBe('0.32');

    firstSection.add.mockClear();
    engine.setActiveSearchMatch(toLocator('/6/0!/4/1'));
    expect(firstSection.remove).toHaveBeenCalledWith(matchKey);
    const currentCall = firstSection.add.mock.calls.find((call) => call[0] === matchKey);
    expect(currentCall).toBeDefined();
    const drawCurrent = currentCall?.[2] as (rects: DOMRect[]) => SVGElement;
    const currentElement = drawCurrent([]);
    const currentFill = currentElement.firstElementChild ?? currentElement;
    expect(currentFill instanceof SVGElement ? currentFill.style.opacity : '').toBe('0.55');

    firstSection.remove.mockClear();
    engine.clearSearchHighlights();
    expect(firstSection.remove).toHaveBeenCalledWith(matchKey);
    expect(firstSection.add).toHaveBeenCalledTimes(1);

    firstSection.add.mockClear();
    engine.setActiveSearchMatch(toLocator('/6/0!/4/999'));
    expect(firstSection.add).not.toHaveBeenCalled();
  });

  it('defers highlight redraw after create-overlay until the overlayer is attached', async () => {
    const engine = new FoliateEngine();
    const { overlayers } = attachFakeView(engine);
    await collect(engine.search(searchRequest(), new AbortController().signal));
    overlayers[0].add.mockClear();

    (engine as unknown as { scheduleSearchSectionRender: (index: number) => void })
      .scheduleSearchSectionRender(0);
    expect(overlayers[0].add).not.toHaveBeenCalled();

    await Promise.resolve();
    expect(overlayers[0].add).toHaveBeenCalledTimes(2);
  });

  it('clears previous highlights when a new search starts', async () => {
    const engine = new FoliateEngine();
    const { overlayers } = attachFakeView(engine);
    await collect(engine.search(searchRequest(), new AbortController().signal));
    overlayers[0].remove.mockClear();
    overlayers[0].add.mockClear();
    overlayers[2].add.mockClear();

    const events = await collect(engine.search(searchRequest({ query: 'третий' }), new AbortController().signal));

    expect(overlayers[0].remove).toHaveBeenCalled();
    expect(overlayers[0].add).not.toHaveBeenCalled();
    expect(overlayers[2].add).toHaveBeenCalledTimes(1);
    const sections = events.filter((event) => event.type === 'matches');
    expect(sections).toHaveLength(1);
    expect(sections[0]).toMatchObject({ sectionIndex: 2 });
  });
});
