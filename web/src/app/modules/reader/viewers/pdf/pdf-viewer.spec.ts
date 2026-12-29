import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest';

import { DEFAULT_READER_PREFS, parseReaderPrefs, type ReaderPrefs } from '../../reader-prefs';
import type { ReaderSearchRequest } from '../../reader-contract';
import type { ReaderLocation, ReaderSource, ReaderTocItem } from '../../reader-contract';
import { ReaderSearchError } from '../../reader-contract';
import {
  computePdfFitScale,
  PdfViewer,
  safeHttpUrl
} from './pdf-viewer';
import type {
  PdfDocumentLike,
  PdfDocumentLoadingTaskLike,
  PdfPageLike,
  PdfRenderTaskLike
} from './pdf-engine';

interface FakePageText {
  items: Array<{ str: string; transform: number[]; width: number; height: number; hasEOL?: boolean; fontName?: string }>;
}

interface FakeDocController {
  numPages: number;
  outline: unknown[] | null;
  pageLabels: string[] | null;
  textForPage: (index: number) => FakePageText['items'];
  annotationsForPage: (index: number) => Array<Record<string, unknown>>;
  // Ручное управление отложенными рендерами.
  manualRender: boolean;
  cancelRejects: boolean;
  pendingRenders: Array<{
    pageIndex: number;
    resolve: () => void;
    reject: (e: unknown) => void;
    task: { promise: Promise<void>; cancel: ReturnType<typeof vi.fn> };
    cancelled: boolean;
  }>;
  renderCount: number;
  destroyed: Mock<() => Promise<void>>;
  renderedCanvases: HTMLCanvasElement[];
}

function makeFakeDoc(ctrl: FakeDocController): PdfDocumentLike {
  const refToPage = new Map<unknown, number>();
  for (let i = 0; i < ctrl.numPages; i += 1) {
    refToPage.set(`ref-${i}`, i);
  }

  const makePage = (index: number): PdfPageLike => ({
    pageNumber: index + 1,
    rotate: 0,
    getViewport: ({ scale }) => ({
      width: 600 * scale,
      height: 800 * scale,
      transform: [scale, 0, 0, -scale, 0, 800 * scale]
    }),
    render: ({ canvas, viewport }) => {
      ctrl.renderCount += 1;
      canvas.width = Math.round(viewport.width);
      canvas.height = Math.round(viewport.height);
      if (!ctrl.manualRender) {
        ctrl.renderedCanvases.push(canvas);
        const task: PdfRenderTaskLike = {
          promise: Promise.resolve(),
          cancel: vi.fn()
        };
        return task;
      }
      let resolveFn!: () => void;
      let rejectFn!: (e: unknown) => void;
      const promise = new Promise<void>((res, rej) => {
        resolveFn = res;
        rejectFn = rej;
      });
      const taskObj = {
        promise,
        cancel: vi.fn(() => {
          entry.cancelled = true;
          if (!ctrl.cancelRejects) {
            return;
          }
          rejectFn(new DOMException('cancelled', 'AbortError'));
        })
      };
      const entry = {
        pageIndex: index,
        resolve: () => {
          ctrl.renderedCanvases.push(canvas);
          resolveFn();
        },
        reject: rejectFn,
        task: taskObj,
        cancelled: false
      };
      ctrl.pendingRenders.push(entry);
      return taskObj;
    },
    getTextContent: async () => ({ items: ctrl.textForPage(index) }),
    getAnnotations: async () => (ctrl.annotationsForPage(index) ?? []) as never
  });

  return {
    numPages: ctrl.numPages,
    getPage: async (n: number) => makePage(n - 1),
    getOutline: async () => ctrl.outline as never,
    getPageLabels: async () => ctrl.pageLabels,
    getDestination: async (id: string) => [`ref-${id === 'ch3' ? 3 : 0}`, { num: 1 }],
    getPageIndex: async (ref: unknown) => refToPage.get(ref) ?? 0,
    getMetadata: async () => ({ info: { Title: 'PDF Тестовая книга' } }),
    destroy: ctrl.destroyed
  };
}

function textItem(str: string, x: number, y: number, size = 12, fontName = 'Regular', eol = false) {
  return {
    str,
    transform: [size, 0, 0, size, x, y],
    width: str.length * size * 0.5,
    height: size,
    fontName,
    hasEOL: eol
  };
}

function makeController(overrides: Partial<FakeDocController> = {}): FakeDocController {
  const base: FakeDocController = {
    numPages: 6,
    outline: [
      { title: 'Глава 1. Начало', dest: 'ch1', items: [{ title: 'Подпункт', dest: ['ref-1'] }] },
      { title: 'Глава 3. Продолжение', dest: 'ch3', items: [] }
    ],
    pageLabels: ['Обложка', 'i', 'ii', '1', '2', '3'],
    textForPage: (i) => [
      textItem(
        i === 0 ? 'Введение в системное программирование' : `Страница ${i + 1} про сборку ядра Linux и модули`,
        50,
        720
      )
    ],
    annotationsForPage: (i) =>
      i === 0
        ? [
            { subtype: 'Link', dest: ['ref-3'], rect: [50, 650, 250, 680] },
            { subtype: 'Link', url: 'https://example.com/manual', rect: [50, 600, 250, 630] },
            { subtype: 'Link', url: 'javascript:alert(1)', rect: [50, 550, 250, 580] }
          ]
        : [],
    manualRender: false,
    cancelRejects: true,
    pendingRenders: [],
    renderCount: 0,
    destroyed: vi.fn(() => Promise.resolve()),
    renderedCanvases: [],
    ...overrides
  };
  // Устраним несоответствие ref в getDestination: ch1 → ref-0, ch3 → ref-3.
  return base;
}

function makeSource(): ReaderSource {
  const bytes = new TextEncoder().encode('%PDF-1.7\n%test\n');
  const file = new File([bytes], 'book.pdf', { type: 'application/pdf' });
  return {
    fileId: 'file-pdf',
    publicationId: 'pub-pdf',
    sourceFormat: 'pdf',
    localFormat: 'pdf',
    blob: file,
    file
  };
}

const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms));
const flushMicro = async (rounds = 12): Promise<void> => {
  for (let i = 0; i < rounds; i += 1) {
    await Promise.resolve();
  }
  await sleep(0);
};

const searchReq = (over: Partial<ReaderSearchRequest> = {}): ReaderSearchRequest => ({
  query: 'системное',
  mode: 'text',
  scope: 'book',
  matchCase: false,
  matchWholeWords: false,
  matchDiacritics: true,
  ...over
});

describe('PdfViewer', () => {
  let host: HTMLElement;
  let locations: ReaderLocation[];
  let viewers: PdfViewer[];
  let originalScrollTo: PropertyDescriptor | undefined;

  beforeEach(() => {
    host = document.createElement('div');
    document.body.append(host);
    locations = [];
    viewers = [];
    originalScrollTo = Object.getOwnPropertyDescriptor(Element.prototype, 'scrollTo');
    Object.defineProperty(Element.prototype, 'scrollTo', {
      configurable: true,
      writable: true,
      value: function (this: Element, arg?: ScrollToOptions | number): void {
        if (arg && typeof arg === 'object' && typeof arg.top === 'number') {
          (this as HTMLElement).scrollTop = arg.top;
        }
      }
    });
  });

  afterEach(() => {
    for (const v of viewers) {
      v.destroy();
    }
    vi.restoreAllMocks();
    host.remove();
    if (originalScrollTo) {
      Object.defineProperty(Element.prototype, 'scrollTo', originalScrollTo);
    } else {
      delete (Element.prototype as { scrollTo?: unknown }).scrollTo;
    }
  });

  async function setup(
    ctrlOverrides: Partial<FakeDocController> = {},
    prefs: Partial<ReaderPrefs> = {},
    initial: Parameters<PdfViewer['init']>[0] = null,
    autoInit = true
  ) {
    const ctrl = makeController(ctrlOverrides);
    const doc = makeFakeDoc(ctrl);
    const viewer = new PdfViewer({
      translate: (key, params) => {
        if (key === 'reader.pdf.pagePosition') return `Стр. ${params?.['page']} / ${params?.['total']}`;
        if (key === 'reader.pdf.pagePositionLabel') return `Стр. ${params?.['page']} / ${params?.['total']} · ${params?.['label']}`;
        if (key === 'reader.pdf.wholeDocument') return 'Весь документ';
        return key;
      },
      openDocument: async () => {
        const task: PdfDocumentLoadingTaskLike = { promise: Promise.resolve(doc), destroy: ctrl.destroyed };
        return task;
      }
    });
    viewers.push(viewer);
    const zooms: number[] = [];
    const historyStates: Array<[boolean, boolean]> = [];
    const tocChanges: Array<{ toc: ReaderTocItem[]; sections?: number }> = [];
    const manifest = await viewer.open(
      host,
      makeSource(),
      {
        onRelocate: (loc) => locations.push(loc),
        onZoomChange: (z) => zooms.push(z),
        onHistoryChange: (back, fwd) => historyStates.push([back, fwd]),
        onTocChange: (toc, sections) => tocChanges.push({ toc, sections: sections?.length })
      },
      new AbortController().signal
    );
    viewer.setPreferences({ ...DEFAULT_READER_PREFS, ...prefs });
    if (autoInit) {
      await viewer.init(initial);
    }
    return { viewer, ctrl, manifest, zooms, historyStates, tocChanges };
  }

  it('открывает PDF, показывает outline, печатные номера страниц и первый рендер canvas', async () => {
    const { viewer, manifest } = await setup();
    expect(manifest.title).toBe('PDF Тестовая книга');
    expect(manifest.toc[0].href).toBe('page:0');
    expect(manifest.toc[1].href).toBe('page:3');
    expect(manifest.toc[0].subitems?.[0].href).toBe('page:1');

    expect(locations.at(-1)).toMatchObject({
      locator: { type: 'page', page: 0, total: 6 },
      fraction: 1 / 6,
      tocHref: 'page:0'
    });
    // Печатная метка «Обложка» отличается от 1 → positionLabel включает её.
    expect(locations.at(-1)?.positionLabel).toBe('Стр. 1 / 6 · Обложка');
    expect(host.querySelectorAll('canvas.pdf-viewer__canvas').length).toBeGreaterThanOrEqual(1);
    expect(viewer.capabilities).toMatchObject({ pdfLayout: true, comicLayout: false, typography: false, seek: true, search: true });
  });

  it('восстанавливает локатор page и fraction, а goToFraction пересчитывает страницу', async () => {
    const { viewer } = await setup({}, {}, { type: 'page', page: 4, total: 6 });
    expect(locations.at(-1)?.locator).toEqual({ type: 'page', page: 4, total: 6 });
    expect(locations.at(-1)?.positionLabel).toBe('Стр. 5 / 6 · 2');

    viewer.goToFraction(0.5);
    expect(locations.at(-1)?.locator).toEqual({ type: 'page', page: 3, total: 6 });
  });

  it('ведёт историю переходов при goTo и кликах по внутренним ссылкам', async () => {
    const { viewer, historyStates } = await setup();
    viewer.goTo('page:3');
    await flushMicro();
    expect(locations.at(-1)?.locator).toMatchObject({ page: 3 });
    expect(historyStates.at(-1)).toEqual([true, false]);

    viewer.historyBack();
    expect(locations.at(-1)?.locator).toMatchObject({ page: 0 });
    expect(historyStates.at(-1)).toEqual([false, true]);

    viewer.historyForward();
    expect(locations.at(-1)?.locator).toMatchObject({ page: 3 });
    expect(historyStates.at(-1)).toEqual([true, false]);

    // На стр. 0 — внутренняя ссылка (dest ref-3 → страница 3) и внешняя https, javascript: отфильтрован.
    viewer.goTo('page:0');
    await flushMicro();
    await sleep(5);
    const links = Array.from(host.querySelectorAll<HTMLAnchorElement>('a.pdf-viewer__link'));
    const hrefs = links.map((a) => a.getAttribute('href'));
    expect(hrefs.some((h) => h?.startsWith('javascript:'))).toBe(false);
    const ext = links.find((a) => a.getAttribute('href')?.startsWith('https://example.com'));
    expect(ext?.target).toBe('_blank');
    const internal = links.find((a) => !a.target);
    expect(internal).toBeTruthy();
    internal!.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true }));
    await sleep(5);
    expect(locations.at(-1)?.locator).toMatchObject({ page: 3 });
    expect(viewer.textAnnotations?.sectionIndexOf({ type: 'page', page: 4, total: 6 })).toBe(1);
  });

  it('зум и настройки: keepZoomOnTurn, инверсия без перерисовки и переключение режима ленты/разворота', async () => {
    const { viewer, ctrl, zooms } = await setup();
    viewer.zoom?.zoomIn();
    expect(zooms.at(-1)).toBe(1.25);

    viewer.setPreferences({
      ...DEFAULT_READER_PREFS,
      pdf: { ...DEFAULT_READER_PREFS.pdf, keepZoomOnTurn: true }
    });
    viewer.next();
    expect(viewer.zoom).toBeDefined();
    expect(locations.at(-1)?.locator).toMatchObject({ page: 1 });
    expect(zooms.at(-1)).toBe(1.25);

    viewer.setPreferences({
      ...DEFAULT_READER_PREFS,
      pdf: { ...DEFAULT_READER_PREFS.pdf, keepZoomOnTurn: false }
    });
    viewer.next();
    expect(zooms.at(-1)).toBe(1);

    // Инверсия — чисто CSS-фильтр, повторной растеризации страницы не вызывает.
    await flushMicro();
    const rendersBeforeInvert = ctrl.renderCount;
    viewer.setPreferences({
      ...DEFAULT_READER_PREFS,
      pdf: { ...DEFAULT_READER_PREFS.pdf, invert: true }
    });
    const root = host.querySelector<HTMLElement>('.pdf-viewer')!;
    expect(root.dataset['invert']).toBe('true');
    expect(ctrl.renderCount).toBe(rendersBeforeInvert);

    // Разворот из 2 страниц.
    viewer.setPreferences({
      ...DEFAULT_READER_PREFS,
      pdf: { ...DEFAULT_READER_PREFS.pdf, columns: 2 }
    });
    viewer.goTo('page:0');
    await flushMicro();
    expect(host.querySelectorAll('.pdf-viewer__slot')).toHaveLength(2);
    viewer.next();
    expect(locations.at(-1)?.locator).toMatchObject({ page: 2 });

    // Непрерывная лента создаёт слоты всех страниц.
    viewer.setPreferences({
      ...DEFAULT_READER_PREFS,
      pdf: { ...DEFAULT_READER_PREFS.pdf, flow: 'scrolled' }
    });
    expect(host.querySelectorAll('.pdf-viewer__slot')).toHaveLength(6);
  });

  it('закладки страниц работают через textAnnotations-контракт без CFI', async () => {
    const { viewer } = await setup();
    viewer.goTo('page:4');
    const loc = locations.at(-1)!.locator!;
    expect(loc.type).toBe('page');
    expect(loc).toEqual({ type: 'page', page: 4, total: 6 });
    expect(viewer.textAnnotations?.compare({ type: 'page', page: 1 }, { type: 'page', page: 4 })).toBeLessThan(0);
    await expect(viewer.textAnnotations?.fractionOf(loc)).resolves.toBeCloseTo(5 / 6, 5);
    expect(viewer.textAnnotations?.locatorForRange(document, new Range())).toBeNull();
    const metas = viewer.textAnnotations?.sectionMetas() ?? [];
    expect(metas.length).toBe(2);
  });

  it('ищет по текстовому слою всю книгу и главу, подсвечивает совпадения и валидирует regex', async () => {
    const { viewer } = await setup({
      textForPage: (i) =>
        [
          i === 0
            ? 'Введение в системное программирование'
            : i === 1
              ? 'Системное мышление и архитектура ядра'
              : 'Глава про сборку программного обеспечения'
        ].map((s) => textItem(s, 50, 700, 12, 'Regular', true))
    });

    const collect = async (req: ReaderSearchRequest, signal = new AbortController().signal) => {
      const events = [];
      for await (const ev of viewer.search!.search(req, signal)) {
        events.push(ev);
      }
      return events;
    };

    const events = await collect(searchReq({ query: 'системн' }));
    const matchEvents = events.filter((e) => e.type === 'matches');
    expect(matchEvents).toHaveLength(2); // страница 0 и страница 1
    const first = matchEvents[0];
    if (first.type !== 'matches') throw new Error('expected matches');
    expect(first.items[0].locator.type).toBe('page');
    expect(first.items[0].excerpt.match.toLowerCase()).toContain('системн');
    expect(events.at(-1)).toEqual({ type: 'done' });
    expect(events.some((e) => e.type === 'progress')).toBe(true);

    // Область «текущая глава» — только страницы главы 0 (страницы 0..2, где глава 1 на page:3).
    const chapterOnly = await collect(searchReq({ query: 'программирование', scope: 'section', sectionIndex: 0 }));
    expect(chapterOnly.some((e) => e.type === 'matches')).toBe(true);
    const chapter1 = await collect(searchReq({ query: 'программирование', scope: 'section', sectionIndex: 1 }));
    expect(chapter1.filter((e) => e.type === 'matches')).toHaveLength(0); // «программирование» есть только на стр. 0

    // Переход к совпадению с start/end → активная подсветка на открытой странице.
    const page0Text = 'Введение в системное программирование';
    const start = page0Text.indexOf('программирование');
    viewer.search!.setActiveMatch({ type: 'page', page: 0, total: 6, start, end: start + 'программирование'.length });
    viewer.goToLocator({ type: 'page', page: 0, total: 6, start, end: start + 'программирование'.length });
    await sleep(10);
    await flushMicro();
    const activeHighlights = host.querySelectorAll('.pdf-viewer__highlight--active');
    expect(activeHighlights.length).toBeGreaterThanOrEqual(1);
    viewer.search!.clearHighlights();
    expect(host.querySelectorAll('.pdf-viewer__highlight')).toHaveLength(0);

    // Невалидный regex — ошибка при первом шаге итерации с кодом invalid-regex.
    const iterator = viewer.search!.search(searchReq({ mode: 'regex', query: '(' }), new AbortController().signal)[Symbol.asyncIterator]();
    await expect(iterator.next()).rejects.toSatisfy((err) => err instanceof ReaderSearchError && err.code === 'invalid-regex');

    // Отмена signal прерывает выдачу без события done.
    const ac = new AbortController();
    ac.abort();
    const aborted = await collect(searchReq({ query: 'программирование' }), ac.signal);
    expect(aborted).toEqual([]);
  });

  it('при смене страницы отменяет рендер старой и монтирует только актуальную', async () => {
    const { viewer, ctrl } = await setup({ numPages: 50, manualRender: true }, {}, null, false);
    const initPromise = viewer.init(null);
    await flushMicro();
    expect(ctrl.pendingRenders.length).toBeGreaterThanOrEqual(1);

    viewer.goTo('page:5');
    await flushMicro();

    // Завершаем все неотменённые задачи (страницы 5 и её соседи из предзагрузки).
    for (let round = 0; round < 5; round += 1) {
      for (const entry of ctrl.pendingRenders) {
        if (!entry.cancelled) {
          entry.resolve();
        }
      }
      await flushMicro();
    }
    await initPromise.catch(() => undefined);
    await flushMicro();
    await sleep(5);
    for (const entry of ctrl.pendingRenders) {
      if (!entry.cancelled) entry.resolve();
    }
    await flushMicro();

    expect(locations.at(-1)?.locator).toMatchObject({ page: 5 });
    const pageFiveSlot = host.querySelector('.pdf-viewer__slot[data-page="5"]')!;
    expect(pageFiveSlot.querySelector('canvas.pdf-viewer__canvas')).not.toBeNull();
    expect(ctrl.destroyed).not.toHaveBeenCalled();
    viewer.destroy();
  });

  it('позднее завершение рендера после destroy не монтирует canvas и освобождает документ', async () => {
    // cancel() НЕ отклоняет промис — моделируем pdf.js, который резолвится поздно.
    const { viewer, ctrl } = await setup(
      { numPages: 10, manualRender: true, cancelRejects: false },
      {},
      null,
      false
    );
    const initPromise = viewer.init(null);
    await flushMicro();
    expect(ctrl.pendingRenders.length).toBeGreaterThanOrEqual(1);

    viewer.destroy();
    expect(ctrl.destroyed).toHaveBeenCalled();
    for (const entry of ctrl.pendingRenders) {
      entry.resolve();
    }
    await initPromise.catch(() => undefined);
    await flushMicro();

    expect(host.querySelector('canvas')).toBeNull();
    expect(host.querySelector('.pdf-viewer')).toBeNull();
  });

  it('ограничивает кэши страниц и offscreen-холсты даже после предзагрузки соседей', async () => {
    const { viewer } = await setup({ numPages: 300 });
    for (const page of [10, 20, 30, 40, 50, 100, 150, 200]) {
      viewer.goTo(`page:${page}`);
      await flushMicro();
      await sleep(210); // даём сработать отложенной предзагрузке в offscreen-кэш
      await flushMicro();
    }

    const internals = viewer as unknown as {
      readyCache: Map<string, unknown>;
      readyCachePixels: number;
      pageProxies: Map<number, unknown>;
      slotRenders: Map<number, unknown>;
      textInfos: Map<number, unknown>;
    };
    expect(internals.readyCache.size).toBeLessThanOrEqual(6);
    expect(internals.readyCachePixels).toBeLessThanOrEqual(32_000_000);
    expect(internals.pageProxies.size).toBeLessThanOrEqual(24);
    expect(internals.slotRenders.size).toBeLessThanOrEqual(2);
    expect(internals.textInfos.size).toBeLessThanOrEqual(48);
    // В постраничном режиме из одной страницы в DOM один canvas.
    expect(host.querySelectorAll('canvas.pdf-viewer__canvas').length).toBe(1);
  });

  it('при пустом outline строит предложенное оглавление по заголовкам в фоне и обновляет секции', async () => {
    const bodyLines = (y0: number): ReturnType<typeof textItem>[] =>
      Array.from({ length: 8 }, (_, i) =>
        textItem('Обычный основной текст книги с формулами и примерами программного кода для медианы кегля.', 50, y0 - i * 30, 12, 'Regular', true)
      );
    const { tocChanges } = await setup({
      outline: null,
      numPages: 12,
      textForPage: (i) => {
        if (i === 1) {
          return [textItem('Глава 1. Системное программирование', 50, 740, 22, 'Bold', true), ...bodyLines(700)];
        }
        if (i === 5) {
          return [textItem('Глава 2. Модули ядра', 50, 740, 22, 'Bold', true), ...bodyLines(700)];
        }
        return bodyLines(720);
      }
    });

    await vi.waitFor(
      () => {
        expect(tocChanges.length).toBeGreaterThanOrEqual(1);
      },
      { timeout: 2000, interval: 20 }
    );
    const last = tocChanges.at(-1)!;
    const hrefs = last.toc.map((t) => t.href);
    expect(hrefs).toContain('page:1');
    expect(hrefs).toContain('page:5');
    expect(last.sections).toBe(2);
  });

  it('включение cropMargins на уже отрисованной странице пересчитывает рамку и геометрию слота', async () => {
    // Мини-рендер в getContext получает тёмный контент в центральной части страницы.
    const ctxSpy = vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockImplementation(function (this: HTMLCanvasElement) {
      const w = this.width || 1;
      const h = this.height || 1;
      const data = new Uint8ClampedArray(w * h * 4);
      for (let i = 0; i < data.length; i += 4) {
        data[i] = data[i + 1] = data[i + 2] = 255;
        data[i + 3] = 255;
      }
      for (let y = Math.floor(h * 0.15); y < Math.floor(h * 0.7); y += 1) {
        for (let x = Math.floor(w * 0.2); x < Math.floor(w * 0.8); x += 1) {
          const idx = (y * w + x) * 4;
          data[idx] = data[idx + 1] = data[idx + 2] = 10;
        }
      }
      return { getImageData: () => ({ data, width: w, height: h }) } as unknown as CanvasRenderingContext2D;
    });

    const { viewer } = await setup();
    const slot = host.querySelector<HTMLElement>('.pdf-viewer__slot[data-page="0"]')!;
    const beforeW = Number.parseFloat(slot.style.width);
    const beforeH = Number.parseFloat(slot.style.height);
    const ratioBefore = beforeW / beforeH;

    viewer.setPreferences({
      ...DEFAULT_READER_PREFS,
      pdf: { ...DEFAULT_READER_PREFS.pdf, cropMargins: true }
    });

    await vi.waitFor(
      () => {
        const s = host.querySelector<HTMLElement>('.pdf-viewer__slot[data-page="0"]')!;
        const ratio = Number.parseFloat(s.style.width) / Number.parseFloat(s.style.height);
        // Рамка содержимого 0.63×0.58 (с pad) шире листа по пропорции: ratio ≈ 0.817 > 0.75.
        expect(ratio).toBeGreaterThan(ratioBefore + 0.04);
      },
      { timeout: 2000, interval: 25 }
    );
    expect(ctxSpy).toHaveBeenCalled();
  });

  it('якорь прокрутки ленты удерживает позицию при уточнении высот страниц выше вьюпорта', async () => {
    const { viewer } = await setup(
      { numPages: 10 },
      { pdf: { ...DEFAULT_READER_PREFS.pdf, flow: 'scrolled' } }
    );
    const pagesEl = host.querySelector<HTMLElement>('.pdf-viewer__pages')!;
    const scroller = host.querySelector<HTMLElement>('.pdf-viewer__viewport')!;
    Object.defineProperty(scroller, 'clientHeight', { get: () => 600, configurable: true });
    for (const slot of Array.from(pagesEl.children) as HTMLElement[]) {
      Object.defineProperty(slot, 'offsetHeight', {
        get(this: HTMLElement) {
          return Number.parseFloat(this.style.height) || 800;
        },
        configurable: true
      });
      Object.defineProperty(slot, 'offsetTop', {
        get(this: HTMLElement) {
          let top = 12;
          let prev = this.previousElementSibling as HTMLElement | null;
          while (prev) {
            top += (Number.parseFloat(prev.style.height) || 800) + 8;
            prev = prev.previousElementSibling as HTMLElement | null;
          }
          return top;
        },
        configurable: true
      });
    }
    const slot3 = pagesEl.children[3] as HTMLElement;
    scroller.scrollTop = slot3.offsetTop + 20;
    const anchorOffsetBefore = slot3.offsetTop - scroller.scrollTop;
    expect(anchorOffsetBefore).toBeCloseTo(-20, 3);

    // Страницы 0..2 оказались горизонтальными — стали намного ниже по высоте.
    const internals = viewer as unknown as { pageDims: Map<number, { width: number; height: number }> };
    internals.pageDims.set(0, { width: 1200, height: 600 });
    internals.pageDims.set(1, { width: 1200, height: 600 });
    internals.pageDims.set(2, { width: 1200, height: 600 });
    (viewer as unknown as { layoutAllSlots(): void }).layoutAllSlots();

    expect(slot3.offsetTop - scroller.scrollTop).toBeCloseTo(anchorOffsetBefore, 1);
  });

  it('computePdfFitScale и safeHttpUrl: режимы вписывания и белый список схем URL', () => {
    const base = { customScale: 150, availWidth: 600, availHeight: 800, pageWidth: 600, pageHeight: 800 };
    expect(computePdfFitScale({ ...base, fit: 'width' })).toBeCloseTo(1, 5);
    expect(computePdfFitScale({ ...base, fit: 'height' })).toBeCloseTo(1, 5);
    expect(computePdfFitScale({ ...base, fit: 'screen' })).toBeCloseTo(1, 5);
    expect(computePdfFitScale({ ...base, fit: 'original' })).toBeCloseTo(96 / 72, 5);
    expect(computePdfFitScale({ ...base, fit: 'custom' })).toBeCloseTo(1.5, 5);
    expect(safeHttpUrl('https://example.com/x')).toBe('https://example.com/x');
    expect(safeHttpUrl('javascript:alert(1)')).toBeNull();
    expect(safeHttpUrl('data:text/html,<script>alert(1)</script>')).toBeNull();
    expect(safeHttpUrl('not a url')).toBeNull();
  });

  it('parseReaderPrefs сохраняет и валидирует секцию pdf', () => {
    const parsed = parseReaderPrefs(
      JSON.stringify({ pdf: { flow: 'scrolled', columns: 2, fit: 'height', customScale: 999, cropMargins: true, invert: true, keepZoomOnTurn: true } })
    );
    expect(parsed.pdf).toEqual({
      flow: 'scrolled',
      columns: 2,
      fit: 'height',
      customScale: 400, // кламп до PDF_CUSTOM_SCALE_MAX
      cropMargins: true,
      invert: true,
      keepZoomOnTurn: true
    });
    expect(parseReaderPrefs('{"pdf":{"fit":"broken"}}').pdf.fit).toBe('width');
  });
});
