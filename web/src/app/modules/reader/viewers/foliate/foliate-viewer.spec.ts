import { toLocator } from '@app/services/reading/reader-locator';
import type { ReaderOpenCallbacks, ReaderSource } from '../../reader-contract';
import { FoliateEngine } from './foliate-engine';
import { FoliateViewer } from './foliate-viewer';

describe('FoliateViewer', () => {
  it('maps vendor callbacks and annotations to opaque locators', async () => {
    type VendorCallbacks = {
      onRelocate: (location: object) => void;
      onAnnotationHit: (hit: object) => void;
    };
    const captured: { callbacks?: VendorCallbacks } = {};
    const engine = {
      open: vi.fn(async (_host: HTMLElement, _file: File, registered: VendorCallbacks) => {
        captured.callbacks = registered;
        return {
          metadata: { title: 'Книга' },
          toc: [{ label: 'Глава', href: 'part1', subitems: null }]
        };
      }),
      init: vi.fn(async () => undefined),
      setStyles: vi.fn(),
      setFlow: vi.fn(),
      setColumns: vi.fn(),
      setMargin: vi.fn(),
      setMaxInlineSize: vi.fn(),
      next: vi.fn(),
      prev: vi.fn(),
      goLeft: vi.fn(),
      goRight: vi.fn(),
      scrollBy: vi.fn(),
      goTo: vi.fn(),
      goToTextFraction: vi.fn(async () => undefined),
      historyBack: vi.fn(),
      historyForward: vi.fn(),
      goToFraction: vi.fn(),
      cfiForRange: vi.fn(() => '/6/2!/4'),
      sectionIndexOf: vi.fn(() => 1),
      sectionMetas: vi.fn(() => []),
      fractionOfCFI: vi.fn(async () => 0.5),
      addAnnotation: vi.fn(),
      removeAnnotation: vi.fn(),
      search: vi.fn(async function* () {
        yield { type: 'done' as const };
      }),
      setActiveSearchMatch: vi.fn(),
      clearSearchHighlights: vi.fn(),
      destroy: vi.fn()
    } as unknown as FoliateEngine;
    const viewer = new FoliateViewer(engine);
    const relocated = vi.fn();
    const hit = vi.fn();
    const openCallbacks: ReaderOpenCallbacks = { onRelocate: relocated, onAnnotationHit: hit };
    const source = {
      fileId: 'file-1',
      publicationId: 'pub-1',
      sourceFormat: 'epub',
      localFormat: 'epub',
      blob: new Blob(['epub']),
      file: new File(['epub'], 'book.epub')
    } satisfies ReaderSource;

    const manifest = await viewer.open(document.createElement('div'), source, openCallbacks, new AbortController().signal);
    expect(manifest).toEqual({ title: 'Книга', toc: [{ label: 'Глава', href: 'part1', subitems: undefined }] });

    captured.callbacks?.onRelocate({ cfi: '/6/2', fraction: 0.25, tocItem: { href: 'part1', label: 'Глава' } });
    expect(relocated).toHaveBeenCalledWith({
      locator: toLocator('/6/2'),
      fraction: 0.25,
      tocHref: 'part1',
      tocLabel: 'Глава'
    });

    await viewer.init(toLocator('/6/2'));
    expect(engine.init).toHaveBeenCalledWith('/6/2');

    // Мост KOSync: локатор по доле без CFI позиционирует по текстовой доле.
    await viewer.init({ type: 'fraction', fraction: 0.37, source: 'kosync' });
    expect(engine.init).toHaveBeenLastCalledWith(null);
    expect(engine.goToTextFraction).toHaveBeenCalledWith(0.37);
    viewer.goToLocator({ type: 'fraction', fraction: 0.62 });
    expect(engine.goToTextFraction).toHaveBeenLastCalledWith(0.62);

    const range = {} as Range;
    const doc = document.implementation.createHTMLDocument('section');
    captured.callbacks?.onAnnotationHit({ value: '/6/2!/4', range, doc });
    expect(hit).toHaveBeenCalledWith({ locator: toLocator('/6/2!/4'), range, doc });

    const annotations = viewer.textAnnotations;
    expect(annotations).toBeDefined();
    expect(annotations?.locatorForRange(doc, range)).toEqual(toLocator('/6/2!/4'));
    expect(annotations?.sectionIndexOf(toLocator('/6/2'))).toBe(1);
    expect(await annotations?.fractionOf(toLocator('/6/2'))).toBe(0.5);
    annotations?.addAnnotation({ locator: toLocator('/6/2!/4'), kind: 'highlight', color: '#ffcc00' });
    expect(engine.addAnnotation).toHaveBeenCalledWith({
      value: '/6/2!/4',
      kind: 'highlight',
      color: '#ffcc00'
    });

    expect(viewer.capabilities.search).toBe(true);
    const search = viewer.search;
    expect(search).toBeDefined();
    const request = {
      query: 'мир',
      mode: 'text' as const,
      scope: 'book' as const,
      matchCase: false,
      matchWholeWords: false,
      matchDiacritics: false
    };
    const signal = new AbortController().signal;
    const events = [];
    for await (const event of search!.search(request, signal)) {
      events.push(event);
    }
    expect(events).toEqual([{ type: 'done' }]);
    expect(engine.search).toHaveBeenCalledWith(request, signal);
    search!.setActiveMatch(toLocator('/6/2!/4'));
    expect(engine.setActiveSearchMatch).toHaveBeenCalledWith(toLocator('/6/2!/4'));
    search!.clearHighlights();
    expect(engine.clearSearchHighlights).toHaveBeenCalled();
  });

  it('preserves page locator for the shared session but ignores it in Foliate init', async () => {
    const engine = {
      open: vi.fn(),
      init: vi.fn(async () => undefined),
      destroy: vi.fn()
    } as unknown as FoliateEngine;
    const viewer = new FoliateViewer(engine);

    await viewer.init({ type: 'page', page: 12 });
    expect(engine.init).toHaveBeenCalledWith(null);
  });
});
