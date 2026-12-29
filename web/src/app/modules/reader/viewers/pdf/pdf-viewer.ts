import { fractionFromLocator, type ReaderLocator } from '@app/services/reading/reader-locator';

import { DEFAULT_READER_PDF, type PdfFitMode, type ReaderPdfPrefs, type ReaderPrefs } from '../../reader-prefs';
import {
  ReaderSearchError,
  throwReaderIfAborted,
  type ReaderBookManifest,
  type ReaderCapabilities,
  type ReaderLocation,
  type ReaderOpenCallbacks,
  type ReaderSearchEngine,
  type ReaderSearchEvent,
  type ReaderSearchRequest,
  type ReaderSectionInfo,
  type ReaderSource,
  type ReaderTextAnnotationEngine,
  type ReaderTocItem,
  type ReaderViewer,
  type ReaderZoomEngine
} from '../../reader-contract';
import {
  openPdfLoadingTask,
  type PdfAnnotationLike,
  type PdfDocumentLike,
  type PdfDocumentLoadingTaskLike,
  type PdfPageLike,
  type PdfRenderTaskLike
} from './pdf-engine';
import { FULL_PAGE_BOUNDS, computeContentBounds, type PdfNormalizedBounds } from './pdf-crop';
import {
  buildPageText,
  findPageTextMatches,
  highlightRectsForRange,
  type PageTextInfo,
  type PdfRect
} from './pdf-text';
import {
  buildPdfChapters,
  chapterIndexOfPage,
  outlineToToc,
  resolvePdfOutline,
  sectionMetasFromChapters,
  suggestHeadingsFromPages,
  type PdfChapterRange
} from './pdf-outline';
import { PDF_VIEWER_CSS } from './pdf-styles';

/** Ограничения памяти: кэши страниц, текстов и готовых canvas строго ограничены. */
const PAGE_PROXY_CACHE_LIMIT = 24;
const TEXT_CACHE_LIMIT = 48;
const ANNOTATION_CACHE_LIMIT = 32;
const CROP_CACHE_LIMIT = 128;
/** Потолок пикселей одного canvas (~64 МБ RGBA) — защита от гигантских сканов на зуме. */
const MAX_CANVAS_PIXELS = 16_000_000;
/** Потолок пикселей суммарного offscreen-кэша готовых рендеров и число элементов в нём. */
const MAX_READY_CACHE_PIXELS = 32_000_000;
const MAX_READY_CACHE_ITEMS = 6;
/** Соседние страницы, удерживаемые с canvas в ленте вокруг окна просмотра. */
const SCROLLED_KEEP_WINDOW = 5;
const MAX_PAGE_HIGHLIGHT_RECTS = 1200;
/** Предел фонового сканирования для предложенного оглавления. */
const HEADING_SCAN_MAX_PAGES = 240;
const ZOOM_MIN = 0.25;
const ZOOM_MAX = 6;
const RENDER_CONCURRENCY = 3;

interface RenderPayload {
  canvas: HTMLCanvasElement;
  scale: number;
  crop: PdfNormalizedBounds;
  dims: { width: number; height: number };
}

interface SlotRenderInfo extends RenderPayload {
  linksHost: HTMLElement;
  highlightsHost: HTMLElement;
}

interface InFlightRender {
  key: string;
  promise: Promise<void>;
  taskRef: { current: PdfRenderTaskLike | null };
}

export interface PdfViewerDeps {
  translate: (key: string, params?: Record<string, unknown>) => string;
  /** Точка подмены загрузки документа в тестах без worker pdf.js. */
  openDocument?: (data: Uint8Array) => Promise<PdfDocumentLoadingTaskLike>;
}

export interface PdfFitInput {
  fit: PdfFitMode;
  customScale: number;
  availWidth: number;
  availHeight: number;
  /** Размеры ВИДИМОЙ (после кропа) области страницы в PDF pt. */
  pageWidth: number;
  pageHeight: number;
}

/** Чистый расчёт PDF-масштаба по fit до умножения на множитель зума. */
export function computePdfFitScale(input: PdfFitInput): number {
  const aw = Math.max(40, input.availWidth);
  const ah = Math.max(40, input.availHeight);
  const pw = Math.max(1, input.pageWidth);
  const ph = Math.max(1, input.pageHeight);
  switch (input.fit) {
    case 'screen':
      return Math.min(aw / pw, ah / ph);
    case 'width':
      return aw / pw;
    case 'height':
      return ah / ph;
    case 'original':
      return 96 / 72;
    case 'custom':
      return Math.min(10, Math.max(0.05, input.customScale / 100));
  }
}

function clampPage(page: number, total: number): number {
  if (total <= 0 || !Number.isFinite(page)) {
    return 0;
  }
  return Math.min(total - 1, Math.max(0, Math.round(page)));
}

function transformPoint(matrix: readonly number[], x: number, y: number): { x: number; y: number } {
  const [a = 1, b = 0, c = 0, d = 1, e = 0, f = 0] = matrix;
  return { x: a * x + c * y + e, y: b * x + d * y + f };
}

export function pdfRectToViewportRect(rect: number[], transform: readonly number[]): PdfRect {
  const p1 = transformPoint(transform, rect[0], rect[1]);
  const p2 = transformPoint(transform, rect[2], rect[3]);
  return {
    left: Math.min(p1.x, p2.x),
    top: Math.min(p1.y, p2.y),
    width: Math.abs(p2.x - p1.x),
    height: Math.abs(p2.y - p1.y)
  };
}

/** Внешние ссылки из PDF разрешены только http/https (никаких javascript:/data:). */
export function safeHttpUrl(url: string | undefined): string | null {
  if (!url || typeof url !== 'string') {
    return null;
  }
  try {
    const parsed = new URL(url);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:' ? parsed.href : null;
  } catch {
    return null;
  }
}

function cropW(crop: PdfNormalizedBounds): number {
  return Math.max(0.01, crop.x1 - crop.x0);
}

function cropH(crop: PdfNormalizedBounds): number {
  return Math.max(0.01, crop.y1 - crop.y0);
}

function frameRequest(cb: () => void): number {
  if (typeof requestAnimationFrame === 'function') {
    return requestAnimationFrame(() => cb());
  }
  return setTimeout(cb, 16) as unknown as number;
}

function frameCancel(id: number): void {
  if (typeof cancelAnimationFrame === 'function') {
    cancelAnimationFrame(id);
  } else {
    clearTimeout(id);
  }
}

/**
 * PDF-читалка на pdf.js: постраничный (1/2 страницы) и ленточный режимы, fit и зум
 * с фокальной точкой (Ctrl+wheel, щипок, кнопки, клавиши, двойной клик), автообрезка
 * белых полей по содержимому, инверсия цвета страниц, outline и печатные номера страниц
 * (при отсутствии outline — фоновое предложенное оглавление по заголовкам), поиск по
 * текстовому слою с подсветкой, внутренние/внешние ссылки с историей и закладки страниц.
 *
 * Локатор позиции/закладки — `{type:'page', page, total}` (0-based, как ComicViewer),
 * fraction = `(page+1)/total`. Каждый рендер идёт в НОВЫЙ отсоединённый canvas:
 * старый canvas остаётся на экране до готовности нового (без белой вспышки) и
 * никогда не попадает под запрет pdf.js на повторный render того же canvas.
 */
export class PdfViewer implements ReaderViewer {
  readonly capabilities: ReaderCapabilities = {
    history: true,
    seek: true,
    typography: false,
    textAnnotations: true,
    footnotes: false,
    search: true,
    comicLayout: false,
    pdfLayout: true,
    zoom: true
  };

  readonly textAnnotations: ReaderTextAnnotationEngine = {
    sectionMetas: () => this.sectionMetas,
    sectionIndexOf: (locator) => {
      const page = this.pageOfLocator(locator);
      return page === null ? null : chapterIndexOfPage(this.chapters, page);
    },
    fractionOf: async (locator) => {
      const page = this.pageOfLocator(locator);
      return page !== null && this.totalPages > 0 ? (page + 1) / this.totalPages : null;
    },
    compare: (a, b) => (this.pageOfLocator(a) ?? 0) - (this.pageOfLocator(b) ?? 0),
    locatorForRange: () => null,
    addAnnotation: () => undefined,
    removeAnnotation: () => undefined
  };

  readonly zoom: ReaderZoomEngine = {
    zoomIn: () => this.setZoom(this.zoomFactor * 1.25),
    zoomOut: () => this.setZoom(this.zoomFactor / 1.25),
    resetZoom: () => this.setZoom(1)
  };

  readonly search: ReaderSearchEngine = {
    search: (request, signal) => this.runSearch(request, signal),
    setActiveMatch: (locator) => this.setActiveMatch(locator),
    clearHighlights: () => this.clearHighlights()
  };

  private doc: PdfDocumentLike | null = null;
  private loadingTask: PdfDocumentLoadingTaskLike | null = null;
  private callbacks: ReaderOpenCallbacks | null = null;
  private host: HTMLElement | null = null;
  private root: HTMLElement | null = null;
  private scroller: HTMLElement | null = null;
  private pagesEl: HTMLElement | null = null;
  private resizeObserver: ResizeObserver | null = null;
  private prefs: ReaderPrefs | null = null;

  private totalPages = 0;
  private currentPage = 0;
  private pageLabels: string[] | null = null;
  private chapters: PdfChapterRange[] = [];
  private sectionMetas: ReaderSectionInfo[] = [];
  private tocItems: ReaderTocItem[] = [];
  private untitledLabel = '';

  private generation = 0;
  private layoutFrame = 0;
  private zoomRenderTimer: ReturnType<typeof setTimeout> | null = null;
  private prefetchTimer: ReturnType<typeof setTimeout> | null = null;
  private readonly timers = new Set<ReturnType<typeof setTimeout>>();

  private readonly pageProxies = new Map<number, Promise<PdfPageLike>>();
  private readonly pageDims = new Map<number, { width: number; height: number }>();
  private defaultDims = { width: 595, height: 842 };
  private readonly textInfos = new Map<number, Promise<PageTextInfo>>();
  private readonly linkAnnotations = new Map<number, Promise<PdfAnnotationLike[]>>();
  private readonly cropCache = new Map<number, PdfNormalizedBounds>();

  private readonly slots: HTMLElement[] = [];
  private readonly slotRenders = new Map<number, SlotRenderInfo>();
  private readonly readyCache = new Map<string, RenderPayload>();
  private readyCachePixels = 0;
  private readonly pageRenderTasks = new Map<number, InFlightRender>();
  private renderEpoch = 0;

  private zoomFactor = 1;
  private readonly backStack: number[] = [];
  private readonly forwardStack: number[] = [];

  private activeSearchRequest: ReaderSearchRequest | null = null;
  private activeMatch: { page: number; start: number; end: number } | null = null;
  private readonly linkActions = new WeakMap<HTMLElement, () => void>();

  private readonly pointers = new Map<number, { x: number; y: number }>();
  private pinchStart: { distance: number; zoom: number } | null = null;
  private suppressClickUntil = 0;

  constructor(private readonly deps: PdfViewerDeps) {}

  async open(
    host: HTMLElement,
    source: ReaderSource,
    callbacks: ReaderOpenCallbacks,
    signal: AbortSignal
  ): Promise<ReaderBookManifest> {
    this.destroy();
    this.host = host;
    this.callbacks = callbacks;
    const generation = this.generation;
    throwReaderIfAborted(signal);
    this.untitledLabel = this.deps.translate('reader.pdf.wholeDocument');

    const blob = source.file.size > 0 ? source.file : source.blob;
    if (!blob || blob.size === 0) {
      throw new Error('pdf: пустой файл');
    }
    const buffer = await blob.arrayBuffer();
    throwReaderIfAborted(signal);

    const openTask = this.deps.openDocument ?? ((data: Uint8Array) => openPdfLoadingTask(data));
    const loadingTask = await openTask(new Uint8Array(buffer));
    this.loadingTask = loadingTask;
    const onAbort = (): void => {
      void Promise.resolve(loadingTask.destroy()).catch(() => undefined);
    };
    signal.addEventListener('abort', onAbort, { once: true });
    try {
      const doc = await loadingTask.promise;
      this.throwIfStale(generation, signal);
      this.doc = doc;
      this.totalPages = doc.numPages;
      if (this.totalPages <= 0) {
        throw new Error('pdf: документ без страниц');
      }

      const [meta, rawOutline, labels] = await Promise.all([
        doc.getMetadata().catch(() => ({ info: null })),
        doc.getOutline().catch(() => null),
        doc.getPageLabels().catch(() => null)
      ]);
      this.throwIfStale(generation, signal);
      this.pageLabels =
        Array.isArray(labels) && labels.length === this.totalPages ? labels.map((l) => String(l ?? '')) : null;

      const outline = await resolvePdfOutline(
        rawOutline ?? null,
        (dest) => this.resolveDestPageIndex(dest),
        this.totalPages,
        signal
      );
      this.throwIfStale(generation, signal);
      this.chapters = buildPdfChapters(outline, this.totalPages, this.untitledLabel);
      this.sectionMetas = sectionMetasFromChapters(this.chapters, this.totalPages);
      this.tocItems = outlineToToc(outline, this.untitledLabel);

      try {
        const firstPage = await this.getPageProxy(0);
        this.throwIfStale(generation, signal);
        this.recordPageDims(0, firstPage);
      } catch {
        // Ошибка размеров первой страницы не мешает попробовать открыть другие.
      }

      this.buildDom();
      if (outline.length === 0) {
        this.runInBackground(this.buildSuggestedToc(generation, signal));
      }

      const infoTitle =
        meta.info && typeof meta.info['Title'] === 'string' ? meta.info['Title'].trim() : '';
      const fallbackName = (source.file.name || 'PDF').replace(/\.pdf$/i, '');
      return {
        title: infoTitle || (fallbackName !== 'book' ? fallbackName : 'PDF'),
        toc: this.tocItems
      };
    } catch (err) {
      if (generation !== this.generation || signal.aborted) {
        throw err;
      }
      void Promise.resolve(loadingTask.destroy()).catch(() => undefined);
      throw err;
    } finally {
      signal.removeEventListener('abort', onAbort);
    }
  }

  async init(initial: ReaderLocator | null): Promise<void> {
    if (!this.doc || this.totalPages <= 0) {
      return;
    }
    const saved = this.pageOfLocator(initial);
    let target = 0;
    if (saved !== null) {
      target = saved;
    } else {
      const fraction = fractionFromLocator(initial);
      if (fraction !== null) {
        target = Math.min(this.totalPages - 1, Math.floor(fraction * this.totalPages));
      }
    }
    this.currentPage = clampPage(target, this.totalPages);
    this.goToPage(this.currentPage, { resetZoom: false, recordHistory: false, startRender: false });
    await this.renderVisiblePass(this.renderEpoch, this.generation);
  }

  setPreferences(prefs: ReaderPrefs): void {
    const previous = this.prefs?.pdf;
    this.prefs = prefs;
    if (!this.doc || !this.root) {
      return;
    }
    this.root.dataset['invert'] = prefs.pdf.invert ? 'true' : 'false';
    if (!previous) {
      return;
    }
    const layoutChanged =
      previous.flow !== prefs.pdf.flow ||
      previous.columns !== prefs.pdf.columns ||
      previous.fit !== prefs.pdf.fit ||
      previous.customScale !== prefs.pdf.customScale;
    const cropChanged = previous.cropMargins !== prefs.pdf.cropMargins;
    if (layoutChanged || cropChanged) {
      this.applyRootDataAttrs();
      this.syncPagesDom();
      this.requestRenderPass();
    }
  }

  next(): void {
    if (this.totalPages <= 0) {
      return;
    }
    const step = this.flow === 'paginated' ? this.pdfPrefs.columns : 1;
    this.goToPage(this.currentPage + step);
  }

  prev(): void {
    if (this.totalPages <= 0) {
      return;
    }
    const step = this.flow === 'paginated' ? this.pdfPrefs.columns : 1;
    this.goToPage(this.currentPage - step);
  }

  goLeft(): void {
    this.prev();
  }

  goRight(): void {
    this.next();
  }

  goTo(target: string): void {
    const match = /^page:(\d+)$/.exec(target.trim());
    if (match) {
      this.goToPage(Number(match[1]), { recordHistory: true });
    }
  }

  goToLocator(locator: ReaderLocator): void {
    const page = this.pageOfLocator(locator);
    if (page !== null) {
      const start = locator['start'];
      const end = locator['end'];
      if (typeof start === 'number' && typeof end === 'number') {
        this.activeMatch = { page, start, end };
      }
      this.goToPage(page, { recordHistory: true });
      this.refreshHighlightsOfVisible();
      return;
    }
    const fraction = fractionFromLocator(locator);
    if (fraction !== null) {
      this.goToFraction(fraction);
    }
  }

  goToFraction(fraction: number): void {
    if (this.totalPages <= 0 || !Number.isFinite(fraction)) {
      return;
    }
    const clamped = Math.min(1, Math.max(0, fraction));
    this.goToPage(Math.min(this.totalPages - 1, Math.floor(clamped * this.totalPages)));
  }

  historyBack(): void {
    const target = this.backStack.pop();
    if (target === undefined) {
      return;
    }
    this.forwardStack.push(this.currentPage);
    this.goToPage(target, { recordHistory: false });
    this.emitHistoryChange();
  }

  historyForward(): void {
    const target = this.forwardStack.pop();
    if (target === undefined) {
      return;
    }
    this.backStack.push(this.currentPage);
    this.goToPage(target, { recordHistory: false });
    this.emitHistoryChange();
  }

  scrollBy(delta: number): void {
    this.scroller?.scrollBy({ top: delta });
  }

  destroy(): void {
    this.generation += 1;
    this.renderEpoch += 1;
    for (const entry of this.pageRenderTasks.values()) {
      try {
        entry.taskRef.current?.cancel();
      } catch {
        // Задача могла уже завершиться.
      }
    }
    this.pageRenderTasks.clear();
    if (this.layoutFrame) {
      frameCancel(this.layoutFrame);
      this.layoutFrame = 0;
    }
    for (const timer of this.timers) {
      clearTimeout(timer);
    }
    this.timers.clear();
    if (this.zoomRenderTimer !== null) {
      clearTimeout(this.zoomRenderTimer);
      this.zoomRenderTimer = null;
    }
    if (this.prefetchTimer !== null) {
      clearTimeout(this.prefetchTimer);
      this.prefetchTimer = null;
    }

    this.resizeObserver?.disconnect();
    this.resizeObserver = null;
    this.unbindDomEvents();

    for (const [, render] of this.slotRenders) {
      render.canvas.width = 0;
      render.canvas.height = 0;
    }
    this.slotRenders.clear();
    for (const entry of this.readyCache.values()) {
      entry.canvas.width = 0;
      entry.canvas.height = 0;
    }
    this.readyCache.clear();
    this.readyCachePixels = 0;
    this.slots.length = 0;
    for (const pending of this.pageProxies.values()) {
      void pending.then((p) => p.cleanup?.()).catch(() => undefined);
    }
    this.pageProxies.clear();
    this.pageDims.clear();
    this.cropTasks.clear();
    this.textInfos.clear();
    this.linkAnnotations.clear();
    this.cropCache.clear();

    const task = this.loadingTask;
    this.loadingTask = null;
    this.doc = null;
    if (task) {
      void Promise.resolve(task.destroy()).catch(() => undefined);
    }

    this.root?.remove();
    this.root = null;
    this.scroller = null;
    this.pagesEl = null;
    this.host = null;
    this.callbacks = null;
    this.totalPages = 0;
    this.chapters = [];
    this.sectionMetas = [];
    this.tocItems = [];
    this.pageLabels = null;
    this.backStack.length = 0;
    this.forwardStack.length = 0;
    this.pointers.clear();
    this.pinchStart = null;
    this.activeSearchRequest = null;
    this.activeMatch = null;
    this.zoomFactor = 1;
  }

  private get pdfPrefs(): ReaderPdfPrefs {
    return this.prefs?.pdf ?? DEFAULT_READER_PDF;
  }

  private get flow(): 'paginated' | 'scrolled' {
    return this.pdfPrefs.flow;
  }

  private runInBackground(promise: Promise<unknown>): void {
    void promise.catch(() => undefined);
  }

  private throwIfStale(generation: number, signal?: AbortSignal): void {
    if (generation !== this.generation || signal?.aborted) {
      if (signal) {
        throwReaderIfAborted(signal);
      }
      throw new Error('pdf: поколение закрыто');
    }
  }

  private later(ms: number, cb: () => void): ReturnType<typeof setTimeout> {
    const timer = setTimeout(() => {
      this.timers.delete(timer);
      cb();
    }, ms);
    this.timers.add(timer);
    return timer;
  }

  // ---- DOM и события ----

  private buildDom(): void {
    if (!this.host) {
      return;
    }
    const root = document.createElement('div');
    root.className = 'pdf-viewer';
    root.style.position = 'absolute';
    root.style.inset = '0';
    this.root = root;

    const style = document.createElement('style');
    style.textContent = PDF_VIEWER_CSS;
    root.append(style);

    const scroller = document.createElement('div');
    scroller.className = 'pdf-viewer__viewport';
    const pages = document.createElement('div');
    pages.className = 'pdf-viewer__pages';
    scroller.append(pages);
    root.append(scroller);
    this.scroller = scroller;
    this.pagesEl = pages;

    for (let i = 0; i < this.totalPages; i += 1) {
      const slot = document.createElement('div');
      slot.className = 'pdf-viewer__slot';
      slot.dataset['page'] = String(i);
      this.slots.push(slot);
    }
    this.applyRootDataAttrs();
    this.host.replaceChildren(root);
    this.bindDomEvents();
    if (typeof ResizeObserver !== 'undefined') {
      this.resizeObserver = new ResizeObserver(() => this.scheduleWindowSync());
      this.resizeObserver.observe(root);
    }
  }

  private applyRootDataAttrs(): void {
    if (!this.root) {
      return;
    }
    this.root.dataset['flow'] = this.flow;
    this.root.dataset['columns'] = String(this.flow === 'paginated' ? this.pdfPrefs.columns : 1);
    this.root.dataset['fit'] = this.pdfPrefs.fit;
    this.root.dataset['invert'] = this.pdfPrefs.invert ? 'true' : 'false';
  }

  private bindDomEvents(): void {
    const scroller = this.scroller;
    if (!scroller) {
      return;
    }
    scroller.addEventListener('scroll', this.onScroll, { passive: true });
    scroller.addEventListener('wheel', this.onWheel, { passive: false });
    scroller.addEventListener('click', this.onClick);
    scroller.addEventListener('dblclick', this.onDblClick);
    scroller.addEventListener('pointerdown', this.onPointerDown);
    scroller.addEventListener('pointermove', this.onPointerMove);
    scroller.addEventListener('pointerup', this.onPointerUp);
    scroller.addEventListener('pointercancel', this.onPointerUp);
  }

  private unbindDomEvents(): void {
    const scroller = this.scroller;
    if (!scroller) {
      return;
    }
    scroller.removeEventListener('scroll', this.onScroll);
    scroller.removeEventListener('wheel', this.onWheel);
    scroller.removeEventListener('click', this.onClick);
    scroller.removeEventListener('dblclick', this.onDblClick);
    scroller.removeEventListener('pointerdown', this.onPointerDown);
    scroller.removeEventListener('pointermove', this.onPointerMove);
    scroller.removeEventListener('pointerup', this.onPointerUp);
    scroller.removeEventListener('pointercancel', this.onPointerUp);
  }

  private onScroll = (): void => {
    if (!this.scroller || this.totalPages === 0) {
      return;
    }
    if (this.flow === 'scrolled') {
      const fromScroll = this.pageAtScrollCenter();
      if (fromScroll !== null && fromScroll !== this.currentPage) {
        this.currentPage = fromScroll;
        this.emitRelocate();
      }
    }
    this.scheduleWindowSync();
  };

  private onWheel = (event: WheelEvent): void => {
    if (!event.ctrlKey && !event.metaKey) {
      return;
    }
    event.preventDefault();
    const delta = event.deltaY < 0 ? 1.12 : 1 / 1.12;
    this.setZoom(this.zoomFactor * delta, { clientX: event.clientX, clientY: event.clientY });
  };

  private onClick = (event: MouseEvent): void => {
    const target = event.target as HTMLElement | null;
    if (!target || Date.now() < this.suppressClickUntil) {
      return;
    }
    const link = target.closest?.('a.pdf-viewer__link');
    if (link) {
      const action = this.linkActions.get(link as HTMLElement);
      if (action) {
        event.preventDefault();
        event.stopPropagation();
        action();
      }
      return;
    }
    if (target.closest?.('button')) {
      return;
    }
    if (this.flow !== 'paginated' || !this.prefs?.clickTurn) {
      return;
    }
    const rect = this.root?.getBoundingClientRect();
    if (!rect || rect.width <= 0) {
      return;
    }
    const relX = (event.clientX - rect.left) / rect.width;
    if (relX < 0.15) {
      this.prev();
    } else if (relX > 0.85) {
      this.next();
    }
  };

  private onDblClick = (event: MouseEvent): void => {
    const target = event.target as HTMLElement | null;
    if (target?.closest?.('a.pdf-viewer__link')) {
      return;
    }
    this.setZoom(this.zoomFactor > 1.05 ? 1 : 2, { clientX: event.clientX, clientY: event.clientY });
  };

  private onPointerDown = (event: PointerEvent): void => {
    if (event.pointerType !== 'touch') {
      return;
    }
    this.pointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
    if (this.pointers.size === 2) {
      const [a, b] = [...this.pointers.values()];
      this.pinchStart = {
        distance: Math.max(10, Math.hypot(a.x - b.x, a.y - b.y)),
        zoom: this.zoomFactor
      };
      this.suppressClickUntil = Date.now() + 500;
    }
  };

  private onPointerMove = (event: PointerEvent): void => {
    if (event.pointerType !== 'touch' || !this.pointers.has(event.pointerId)) {
      return;
    }
    this.pointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
    if (!this.pinchStart || this.pointers.size < 2) {
      return;
    }
    const [a, b] = [...this.pointers.values()];
    const distance = Math.max(10, Math.hypot(a.x - b.x, a.y - b.y));
    const factor = distance / this.pinchStart.distance;
    this.suppressClickUntil = Date.now() + 500;
    this.setZoom(this.pinchStart.zoom * factor, { clientX: (a.x + b.x) / 2, clientY: (a.y + b.y) / 2 });
  };

  private onPointerUp = (event: PointerEvent): void => {
    this.pointers.delete(event.pointerId);
    if (this.pointers.size < 2 && this.pinchStart) {
      this.pinchStart = null;
      this.scheduleCrispRender();
    }
  };

  // ---- Навигация, локаторы и история ----

  private pageOfLocator(locator: ReaderLocator | null): number | null {
    if (!locator || locator.type !== 'page') {
      return null;
    }
    const page = locator['page'];
    if (typeof page !== 'number' || !Number.isInteger(page) || page < 0 || page >= this.totalPages) {
      return null;
    }
    return page;
  }

  private async resolveDestPageIndex(dest: unknown): Promise<number | null> {
    const doc = this.doc;
    if (!doc || dest == null) {
      return null;
    }
    let destArray: unknown = dest;
    if (typeof dest === 'string') {
      destArray = await doc.getDestination(dest);
    }
    if (!Array.isArray(destArray) || destArray.length === 0) {
      return null;
    }
    const ref = destArray[0];
    if (typeof ref === 'number' && Number.isInteger(ref) && ref >= 0 && ref < this.totalPages) {
      return ref;
    }
    const index = await doc.getPageIndex(ref);
    return Number.isInteger(index) && index >= 0 ? index : null;
  }

  private goToPage(
    page: number,
    opts: { resetZoom?: boolean; recordHistory?: boolean; startRender?: boolean } = {}
  ): void {
    if (!this.doc || this.totalPages <= 0) {
      return;
    }
    const target = clampPage(page, this.totalPages);
    const changed = target !== this.currentPage;
    if (opts.recordHistory && changed) {
      this.backStack.push(this.currentPage);
      if (this.backStack.length > 100) {
        this.backStack.shift();
      }
      this.forwardStack.length = 0;
      this.emitHistoryChange();
    }
    this.currentPage = target;

    const shouldResetZoom = opts.resetZoom ?? !this.pdfPrefs.keepZoomOnTurn;
    if (shouldResetZoom && this.zoomFactor !== 1) {
      this.zoomFactor = 1;
      this.callbacks?.onZoomChange?.(1);
    }

    this.syncPagesDom();
    if (this.flow === 'scrolled' && this.slots[target]?.parentElement === this.pagesEl) {
      const top = this.slots[target].offsetTop - 12;
      const targetTop = Math.max(0, top);
      if (typeof this.scroller?.scrollTo === 'function') {
        try {
          this.scroller.scrollTo({ top: targetTop, behavior: 'auto' });
        } catch {
          // jsdom может не реализовывать scrollTo — дублируем присваиванием ниже.
        }
      }
      if (this.scroller) {
        this.scroller.scrollTop = targetTop;
      }
    }
    this.emitRelocate();
    if (opts.startRender !== false) {
      this.requestRenderPass();
    } else {
      this.renderEpoch += 1;
    }
  }

  private emitHistoryChange(): void {
    this.callbacks?.onHistoryChange?.(this.backStack.length > 0, this.forwardStack.length > 0);
  }

  private emitRelocate(): void {
    if (this.totalPages <= 0) {
      return;
    }
    const locator: ReaderLocator = { type: 'page', page: this.currentPage, total: this.totalPages };
    const chapterIdx = chapterIndexOfPage(this.chapters, this.currentPage);
    const chapter = chapterIdx !== null ? this.chapters[chapterIdx] : undefined;
    const tocLabel =
      chapter && (this.chapters.length > 1 || chapter.label !== this.untitledLabel)
        ? chapter.label
        : this.formatPositionLabel();
    const location: ReaderLocation = {
      locator,
      fraction: (this.currentPage + 1) / this.totalPages,
      tocHref: chapter ? `page:${chapter.startPage}` : `page:${this.currentPage}`,
      tocLabel,
      positionLabel: this.formatPositionLabel()
    };
    this.callbacks?.onRelocate(location);
  }

  private formatPositionLabel(): string {
    const page = this.currentPage + 1;
    const total = this.totalPages;
    const label = this.pageLabels?.[this.currentPage]?.trim() ?? '';
    if (label && label !== String(page)) {
      return this.deps.translate('reader.pdf.pagePositionLabel', { page, total, label });
    }
    return this.deps.translate('reader.pdf.pagePosition', { page, total });
  }

  // ---- Размеры и раскладка ----

  private viewportWidth(): number {
    const w = this.scroller?.clientWidth || this.root?.clientWidth || 0;
    return w > 0 ? w : 800;
  }

  private viewportHeight(): number {
    const h = this.scroller?.clientHeight || this.root?.clientHeight || 0;
    return h > 0 ? h : 600;
  }

  private effectiveCrop(page: number): PdfNormalizedBounds {
    if (!this.pdfPrefs.cropMargins) {
      return FULL_PAGE_BOUNDS;
    }
    return this.cropCache.get(page) ?? FULL_PAGE_BOUNDS;
  }

  private effectiveScale(page: number, dims: { width: number; height: number }, crop: PdfNormalizedBounds): number {
    const availW = this.viewportWidth() - 32;
    const availH = this.viewportHeight() - 24;
    const perPageAvailW =
      this.flow === 'paginated' && this.pdfPrefs.columns === 2 ? (availW - 8) / 2 : availW;
    const base = computePdfFitScale({
      fit: this.pdfPrefs.fit,
      customScale: this.pdfPrefs.customScale,
      availWidth: perPageAvailW,
      availHeight: availH,
      pageWidth: dims.width * cropW(crop),
      pageHeight: dims.height * cropH(crop)
    });
    return Math.min(ZOOM_MAX * 10, Math.max(0.05, base * this.zoomFactor));
  }

  private recordPageDims(page: number, pageProxy: PdfPageLike): void {
    const viewport = pageProxy.getViewport({ scale: 1 });
    const width = Math.max(1, viewport.width);
    const height = Math.max(1, viewport.height);
    this.pageDims.set(page, { width, height });
    if (page === 0) {
      this.defaultDims = { width, height };
    }
  }

  private layoutSlotSize(page: number): void {
    const slot = this.slots[page];
    if (!slot) {
      return;
    }
    const dims = this.pageDims.get(page) ?? this.defaultDims;
    const crop = this.effectiveCrop(page);
    const scale = this.effectiveScale(page, dims, crop);
    slot.style.width = `${Math.max(1, Math.round(dims.width * cropW(crop) * scale))}px`;
    slot.style.height = `${Math.max(1, Math.round(dims.height * cropH(crop) * scale))}px`;
    slot.style.boxSizing = 'border-box';

    const render = this.slotRenders.get(page);
    if (render) {
      this.positionRenderedSlot(render, scale);
    }
  }

  private positionRenderedSlot(render: SlotRenderInfo, currentScale: number): void {
    const { dims, crop, canvas, linksHost, highlightsHost, scale: renderScale } = render;
    const fullCssW = dims.width * currentScale;
    const fullCssH = dims.height * currentScale;
    canvas.style.width = `${fullCssW}px`;
    canvas.style.height = `${fullCssH}px`;
    canvas.style.left = `${-crop.x0 * fullCssW}px`;
    canvas.style.top = `${-crop.y0 * fullCssH}px`;

    for (const host of [linksHost, highlightsHost]) {
      host.style.width = `${dims.width * renderScale}px`;
      host.style.height = `${dims.height * renderScale}px`;
      host.style.left = `${-crop.x0 * dims.width * renderScale}px`;
      host.style.top = `${-crop.y0 * dims.height * renderScale}px`;
      host.style.transformOrigin = '0 0';
      const ratio = renderScale > 0 ? currentScale / renderScale : 1;
      host.style.transform = Math.abs(ratio - 1) > 0.0005 ? `scale(${ratio})` : '';
    }
  }

  private layoutAllSlots(): void {
    const scroller = this.scroller;
    const anchorMode = !!scroller && this.flow === 'scrolled' && this.slots.length > 0 && this.slots[0].parentElement === this.pagesEl;
    let anchorIndex = -1;
    let anchorOffset = 0;
    if (anchorMode && scroller) {
      anchorIndex = this.pageAtScrollTop() ?? this.currentPage;
      anchorOffset = this.slots[anchorIndex].offsetTop - scroller.scrollTop;
    }
    for (let i = 0; i < this.totalPages; i += 1) {
      this.layoutSlotSize(i);
    }
    if (anchorMode && scroller && anchorIndex >= 0) {
      const delta = this.slots[anchorIndex].offsetTop - scroller.scrollTop - anchorOffset;
      if (Math.abs(delta) > 0.5) {
        scroller.scrollTop += delta;
      }
    }
  }

  private spreadPages(): number[] {
    if (this.totalPages <= 0) {
      return [];
    }
    const start = clampPage(this.currentPage, this.totalPages);
    const pages = [start];
    if (this.flow === 'paginated' && this.pdfPrefs.columns === 2 && start + 1 < this.totalPages) {
      pages.push(start + 1);
    }
    return pages;
  }

  private activeWindowIndices(): number[] {
    if (this.totalPages <= 0) {
      return [];
    }
    if (this.flow === 'paginated') {
      return this.spreadPages();
    }
    const first = this.pageAtScrollTop() ?? this.currentPage;
    const lastVisible = this.lastVisiblePage(first);
    const start = Math.max(0, first - SCROLLED_KEEP_WINDOW);
    const end = Math.min(this.totalPages - 1, lastVisible + SCROLLED_KEEP_WINDOW);
    const out: number[] = [];
    for (let i = start; i <= end; i += 1) {
      out.push(i);
    }
    return out;
  }

  private pageAtScrollTop(): number | null {
    const scroller = this.scroller;
    if (!scroller || !this.slots.length || this.slots[0].parentElement !== this.pagesEl) {
      return null;
    }
    const target = scroller.scrollTop - 12;
    return this.binarySearchSlotByOffset(target);
  }

  private pageAtScrollCenter(): number | null {
    const scroller = this.scroller;
    if (!scroller || !this.slots.length || this.slots[0].parentElement !== this.pagesEl) {
      return null;
    }
    const target = scroller.scrollTop + scroller.clientHeight / 2 - 12;
    return this.binarySearchSlotByOffset(target);
  }

  private lastVisiblePage(first: number): number {
    const scroller = this.scroller;
    if (!scroller || !this.slots.length || this.slots[0].parentElement !== this.pagesEl) {
      return Math.min(this.totalPages - 1, first + 2);
    }
    const bottom = scroller.scrollTop + scroller.clientHeight - 12;
    let idx = first;
    while (idx < this.totalPages - 1 && this.slots[idx + 1].offsetTop <= bottom) {
      idx += 1;
      // Не уходим далеко на 10 тыс. страниц при нулевых offset'ах в jsdom.
      if (idx - first > 20) {
        break;
      }
    }
    return idx;
  }

  private binarySearchSlotByOffset(offset: number): number {
    let lo = 0;
    let hi = this.slots.length - 1;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (this.slots[mid].offsetTop <= offset) {
        lo = mid + 1;
      } else {
        hi = mid;
      }
    }
    return Math.min(this.totalPages - 1, Math.max(0, lo - 1));
  }

  private syncPagesDom(): void {
    const pages = this.pagesEl;
    if (!pages) {
      return;
    }
    if (this.flow === 'paginated') {
      const nodes = this.spreadPages().map((p) => this.slots[p]);
      const same =
        pages.childElementCount === nodes.length && nodes.every((node, i) => pages.children[i] === node);
      if (!same) {
        pages.replaceChildren(...nodes);
      }
    } else {
      const intact =
        pages.childElementCount === this.totalPages &&
        pages.firstElementChild === this.slots[0] &&
        pages.lastElementChild === this.slots[this.totalPages - 1];
      if (!intact) {
        const frag = document.createDocumentFragment();
        for (const slot of this.slots) {
          frag.append(slot);
        }
        pages.replaceChildren(frag);
      }
    }
    this.layoutAllSlots();
    const active = new Set(this.activeWindowIndices());
    for (const page of [...this.slotRenders.keys()]) {
      if (!active.has(page)) {
        this.releaseSlot(page);
      }
    }
  }

  private scheduleWindowSync(): void {
    if (this.layoutFrame) {
      return;
    }
    this.layoutFrame = frameRequest(() => {
      this.layoutFrame = 0;
      if (!this.doc) {
        return;
      }
      this.syncPagesDom();
      this.requestRenderPass();
    });
  }

  private requestRenderPass(): void {
    this.renderEpoch += 1;
    if (this.prefetchTimer !== null) {
      clearTimeout(this.prefetchTimer);
      this.timers.delete(this.prefetchTimer);
      this.prefetchTimer = null;
    }
    const active = new Set(this.activeWindowIndices());
    for (const [page, entry] of this.pageRenderTasks) {
      if (!active.has(page)) {
        try {
          entry.taskRef.current?.cancel();
        } catch {
          // Уже завершён.
        }
      }
    }
    this.runInBackground(this.renderVisiblePass(this.renderEpoch, this.generation));
  }

  // ---- Рендер страниц, отмена и кэши ----

  private async renderVisiblePass(epoch: number, generation: number): Promise<void> {
    const wanted = this.activeWindowIndices();
    const ordered = [...wanted].sort((a, b) => Math.abs(a - this.currentPage) - Math.abs(b - this.currentPage));
    let next = 0;
    const workers = Array.from({ length: Math.min(RENDER_CONCURRENCY, ordered.length) }, async () => {
      while (next < ordered.length && epoch === this.renderEpoch && generation === this.generation) {
        const page = ordered[next++];
        const promise = this.ensurePageRendered(page, generation);
        await promise.catch(() => undefined);
      }
    });
    await Promise.all(workers);
    if (epoch !== this.renderEpoch || generation !== this.generation || !this.doc) {
      return;
    }
    this.schedulePrefetch();
  }

  private currentScaleFor(page: number): { scale: number; dims: { width: number; height: number }; crop: PdfNormalizedBounds } {
    const dims = this.pageDims.get(page) ?? this.defaultDims;
    const crop = this.effectiveCrop(page);
    return { scale: this.effectiveScale(page, dims, crop), dims, crop };
  }

  private renderKey(dims: { width: number; height: number }, scale: number, crop: PdfNormalizedBounds): string {
    const r = (n: number): string => n.toFixed(4);
    return [
      (Math.round(dims.width * 100) / 100).toFixed(2),
      (Math.round(dims.height * 100) / 100).toFixed(2),
      r(scale),
      r(crop.x0),
      r(crop.y0),
      r(crop.x1),
      r(crop.y1)
    ].join('|');
  }

  private slotHasRender(page: number, key: string): boolean {
    const render = this.slotRenders.get(page);
    if (!render || render.canvas.parentElement !== this.slots[page]) {
      return false;
    }
    const fullKey = `${page}|${key}`;
    return render.canvas.dataset['renderKey'] === fullKey;
  }

  private readonly cropTasks = new Map<number, Promise<void>>();

  private ensureCropKnown(page: number, generation: number): Promise<void> {
    if (!this.pdfPrefs.cropMargins || this.cropCache.has(page)) {
      return Promise.resolve();
    }
    const existing = this.cropTasks.get(page);
    if (existing) {
      return existing;
    }
    const task = this.getPageProxy(page)
      .then((proxy) => this.computePageCrop(proxy, generation))
      .then((bounds) => {
        if (generation !== this.generation) {
          return;
        }
        this.cropCache.set(page, bounds);
        if (this.cropCache.size > CROP_CACHE_LIMIT) {
          const oldest = this.cropCache.keys().next().value;
          if (oldest !== undefined) {
            this.cropCache.delete(oldest);
          }
        }
        // Мгновенно обновляем размер слота по реальной рамке (до перерисовки).
        this.layoutSlotSize(page);
      })
      .catch(() => undefined)
      .finally(() => {
        this.cropTasks.delete(page);
      });
    this.cropTasks.set(page, task);
    return task;
  }

  private async ensurePageRendered(page: number, generation: number): Promise<void> {
    // Кроп обязан быть посчитан ДО сравнения ключа: иначе ключ ещё равен ключу
    // некропнутого canvas и проверка slotHasRender пропустит перерисовку.
    await this.ensureCropKnown(page, generation);
    if (generation !== this.generation || !this.doc) {
      return;
    }
    const { scale, dims, crop } = this.currentScaleFor(page);
    const key = `${page}|${this.renderKey(dims, scale, crop)}`;
    if (this.slotHasRender(page, key)) {
      return Promise.resolve();
    }
    const inflight = this.pageRenderTasks.get(page);
    if (inflight && inflight.key === key) {
      return inflight.promise.catch((err) => {
        if (generation === this.generation && !this.isRenderCancelError(err)) {
          this.setErrorPlaceholderIfWanted(page);
        }
      });
    }
    if (this.adoptFromReadyCache(page, key)) {
      return;
    }

    const taskRef: { current: PdfRenderTaskLike | null } = { current: null };
    const promise = this.doRenderPageOffscreen(page, scale, dims, crop, taskRef, generation)
      .then((result) => {
        if (!result || generation !== this.generation) {
          return;
        }
        const actualKey = `${page}|${this.renderKey(result.dims, result.scale, result.crop)}`;
        // Если страница сейчас нужна с таким же ключом — ставим на экран, иначе в кэш.
        const { scale: nowScale, dims: nowDims, crop: nowCrop } = this.currentScaleFor(page);
        const nowKey = `${page}|${this.renderKey(nowDims, nowScale, nowCrop)}`;
        const active = this.activeWindowIndices().includes(page);
        if (active && actualKey === nowKey) {
          this.mountRenderedIntoSlot(page, result);
        } else {
          this.putReadyCache(page, actualKey, result);
        }
      })
      .finally(() => {
        if (this.pageRenderTasks.get(page)?.promise === promise) {
          this.pageRenderTasks.delete(page);
        }
      });
    this.pageRenderTasks.set(page, { key, promise, taskRef });
    return promise.catch((err) => {
      if (generation === this.generation && !this.isRenderCancelError(err)) {
        this.setErrorPlaceholderIfWanted(page);
      }
    });
  }

  private setErrorPlaceholderIfWanted(page: number): void {
    if (!this.activeWindowIndices().includes(page)) {
      return;
    }
    const slot = this.slots[page];
    if (!slot || slot.querySelector('canvas')) {
      return;
    }
    slot.querySelector('.pdf-viewer__placeholder')?.remove();
    const box = document.createElement('div');
    box.className = 'pdf-viewer__placeholder';
    box.style.flexDirection = 'column';
    const text = document.createElement('span');
    text.textContent = this.deps.translate('reader.pdf.pageError', { page: page + 1 });
    const retry = document.createElement('button');
    retry.type = 'button';
    retry.className = 'pdf-viewer__retry';
    retry.textContent = this.deps.translate('common.retry');
    retry.addEventListener('click', (e) => {
      e.stopPropagation();
      this.retryPage(page);
    });
    box.append(text, retry);
    slot.append(box);
    slot.dataset['ready'] = 'false';
  }

  private releaseSlot(page: number): void {
    const slot = this.slots[page];
    const render = this.slotRenders.get(page);
    if (render) {
      render.canvas.width = 0;
      render.canvas.height = 0;
      render.canvas.remove();
      render.linksHost.remove();
      render.highlightsHost.remove();
      this.slotRenders.delete(page);
    }
    if (slot) {
      slot.dataset['ready'] = 'false';
    }
  }

  private retryPage(page: number): void {
    this.releaseSlot(page);
    const cachedProxy = this.pageProxies.get(page);
    if (cachedProxy) {
      void cachedProxy.then((p) => p.cleanup?.()).catch(() => undefined);
      this.pageProxies.delete(page);
    }
    this.layoutSlotSize(page);
    this.requestRenderPass();
  }

  private async doRenderPageOffscreen(
    pageIndex: number,
    initialScale: number,
    knownDims: { width: number; height: number },
    initialCrop: PdfNormalizedBounds,
    taskRef: { current: PdfRenderTaskLike | null },
    generation: number
  ): Promise<RenderPayload | null> {
    const pageProxy = await this.getPageProxy(pageIndex);
    if (generation !== this.generation) {
      return null;
    }
    this.recordPageDims(pageIndex, pageProxy);
    const realDims = this.pageDims.get(pageIndex) ?? knownDims;
    const crop = initialCrop;
    const scale = this.effectiveScale(pageIndex, realDims, crop);
    const dpr = Math.min(typeof window !== 'undefined' ? window.devicePixelRatio || 1 : 1, 2);
    let bitmapScale = scale * dpr;
    const fullW = pageProxy.getViewport({ scale: 1 }).width || realDims.width;
    const fullH = pageProxy.getViewport({ scale: 1 }).height || realDims.height;
    const rawPixels = fullW * bitmapScale * (fullH * bitmapScale);
    if (rawPixels > MAX_CANVAS_PIXELS) {
      bitmapScale *= Math.sqrt(MAX_CANVAS_PIXELS / rawPixels);
    }

    const renderViewport = pageProxy.getViewport({ scale: bitmapScale });
    const canvas = document.createElement('canvas');
    canvas.width = Math.max(1, Math.round(renderViewport.width));
    canvas.height = Math.max(1, Math.round(renderViewport.height));

    const task = pageProxy.render({ canvas, viewport: renderViewport });
    taskRef.current = task;
    try {
      await task.promise;
    } catch (err) {
      canvas.width = 0;
      canvas.height = 0;
      if (generation !== this.generation || this.isRenderCancelError(err)) {
        return null;
      }
      throw err;
    }

    return {
      canvas,
      scale,
      crop,
      dims: { width: fullW, height: fullH }
    };
  }

  private isRenderCancelError(err: unknown): boolean {
    const name = (err as { name?: unknown } | null)?.name;
    const message = (err as { message?: unknown } | null)?.message;
    return (
      name === 'RenderingCancelledException' ||
      (typeof message === 'string' && /cancelled|canceled/i.test(message))
    );
  }

  private putReadyCache(page: number, fullKey: string, entry: RenderPayload): void {
    // Тот же ключ уже лежит — старый холст освобождаем.
    const existingSame = this.readyCache.get(fullKey);
    if (existingSame) {
      this.readyCachePixels -= existingSame.canvas.width * existingSame.canvas.height;
      existingSame.canvas.width = 0;
      existingSame.canvas.height = 0;
      this.readyCache.delete(fullKey);
    }
    // Рендеры той же страницы с другим масштабом не держим в кэше одновременно.
    for (const [k, val] of [...this.readyCache.entries()]) {
      if (k.startsWith(`${page}|`) && k !== fullKey) {
        this.readyCachePixels -= val.canvas.width * val.canvas.height;
        val.canvas.width = 0;
        val.canvas.height = 0;
        this.readyCache.delete(k);
      }
    }
    const pixels = entry.canvas.width * entry.canvas.height;
    while (
      (this.readyCachePixels + pixels > MAX_READY_CACHE_PIXELS || this.readyCache.size >= MAX_READY_CACHE_ITEMS) &&
      this.readyCache.size > 0
    ) {
      let victimKey = [...this.readyCache.keys()].find((k) => !k.startsWith(`${this.currentPage}|`));
      victimKey ??= this.readyCache.keys().next().value as string | undefined;
      if (!victimKey) {
        break;
      }
      const victim = this.readyCache.get(victimKey)!;
      this.readyCachePixels -= victim.canvas.width * victim.canvas.height;
      victim.canvas.width = 0;
      victim.canvas.height = 0;
      this.readyCache.delete(victimKey);
    }
    this.readyCache.set(fullKey, entry);
    this.readyCachePixels += pixels;
  }

  private adoptFromReadyCache(page: number, key: string): boolean {
    const fullKey = `${page}|${key}`;
    const entry = this.readyCache.get(fullKey);
    if (!entry) {
      return false;
    }
    this.readyCache.delete(fullKey);
    this.readyCachePixels -= entry.canvas.width * entry.canvas.height;
    this.mountRenderedIntoSlot(page, entry);
    return true;
  }

  private mountRenderedIntoSlot(page: number, entry: RenderPayload): void {
    const slot = this.slots[page];
    if (!slot) {
      entry.canvas.width = 0;
      entry.canvas.height = 0;
      return;
    }
    this.releaseSlot(page);
    slot.querySelector('.pdf-viewer__placeholder')?.remove();

    const linksHost = document.createElement('div');
    linksHost.className = 'pdf-viewer__links';
    linksHost.style.pointerEvents = 'none';
    const highlightsHost = document.createElement('div');
    highlightsHost.className = 'pdf-viewer__highlights';
    highlightsHost.style.pointerEvents = 'none';

    entry.canvas.style.position = 'absolute';
    entry.canvas.classList.add('pdf-viewer__canvas');

    const render: SlotRenderInfo = { ...entry, linksHost, highlightsHost };
    slot.append(entry.canvas, linksHost, highlightsHost);
    slot.dataset['ready'] = 'true';
    slot.dataset['renderScale'] = String(entry.scale);
    this.slotRenders.set(page, render);
    entry.canvas.dataset['renderKey'] = `${page}|${this.renderKey(entry.dims, entry.scale, entry.crop)}`;

    this.layoutSlotSize(page);
    this.runInBackground(this.updateSlotOverlays(page, render));
  }

  private schedulePrefetch(): void {
    if (this.prefetchTimer !== null || this.totalPages <= 0) {
      return;
    }
    const generation = this.generation;
    this.prefetchTimer = this.later(160, () => {
      this.prefetchTimer = null;
      if (generation !== this.generation || !this.doc) {
        return;
      }
      const active = new Set(this.activeWindowIndices());
      const candidates: number[] = [];
      if (this.flow === 'paginated') {
        const cols = this.pdfPrefs.columns;
        const span = this.spreadPages();
        const base = span[0];
        for (const p of [base - cols, base + span.length, base - 2 * cols, base + span.length + cols]) {
          if (p >= 0 && p < this.totalPages && !active.has(p) && !candidates.includes(p)) {
            candidates.push(p);
          }
        }
      } else {
        for (const d of [-2, -1, 1, 2]) {
          const p = this.currentPage + d;
          if (p >= 0 && p < this.totalPages && !active.has(p) && !candidates.includes(p)) {
            candidates.push(p);
          }
        }
      }
      this.runInBackground(this.prefetchPages(candidates, generation));
    });
  }

  private async prefetchPages(pages: readonly number[], generation: number): Promise<void> {
    for (const page of pages) {
      if (generation !== this.generation || !this.doc) {
        return;
      }
      if (this.pageRenderTasks.has(page)) {
        continue;
      }
      const { scale, dims, crop } = this.currentScaleFor(page);
      const key = `${page}|${this.renderKey(dims, scale, crop)}`;
      if (this.readyCache.has(key)) {
        continue;
      }
      try {
        // Используем тот же путь ensurePageRendered — он сам положит результат в кэш,
        // если страница к моменту готовности не стала активной.
        await this.ensurePageRendered(page, generation);
      } catch {
        // Предзагрузка соседних страниц опциональна.
      }
    }
  }

  private async computePageCrop(pageProxy: PdfPageLike, generation: number): Promise<PdfNormalizedBounds> {
    const base = pageProxy.getViewport({ scale: 1 });
    const factor = Math.min(0.25, 256 / Math.max(base.width, base.height, 1));
    const previewViewport = pageProxy.getViewport({ scale: factor });
    const preview = document.createElement('canvas');
    preview.width = Math.max(8, Math.round(previewViewport.width));
    preview.height = Math.max(8, Math.round(previewViewport.height));
    const task = pageProxy.render({ canvas: preview, viewport: previewViewport });
    try {
      await task.promise;
      if (generation !== this.generation) {
        return { ...FULL_PAGE_BOUNDS };
      }
      const ctx = preview.getContext('2d');
      if (!ctx) {
        return { ...FULL_PAGE_BOUNDS };
      }
      const pixels = ctx.getImageData(0, 0, preview.width, preview.height).data;
      return computeContentBounds(pixels, preview.width, preview.height);
    } catch {
      return { ...FULL_PAGE_BOUNDS };
    } finally {
      preview.width = 0;
      preview.height = 0;
    }
  }

  private async getPageProxy(pageIndex: number): Promise<PdfPageLike> {
    if (!this.doc) {
      throw new Error('pdf: документ закрыт');
    }
    const existing = this.pageProxies.get(pageIndex);
    if (existing) {
      this.pageProxies.delete(pageIndex);
      this.pageProxies.set(pageIndex, existing);
      return existing;
    }
    const promise = this.doc.getPage(pageIndex + 1);
    this.pageProxies.set(pageIndex, promise);
    promise.catch(() => {
      if (this.pageProxies.get(pageIndex) === promise) {
        this.pageProxies.delete(pageIndex);
      }
    });
    while (this.pageProxies.size > PAGE_PROXY_CACHE_LIMIT) {
      const firstKey = this.pageProxies.keys().next().value as number | undefined;
      if (firstKey === undefined) {
        break;
      }
      const evicted = this.pageProxies.get(firstKey);
      this.pageProxies.delete(firstKey);
      void evicted?.then((p) => p.cleanup?.()).catch(() => undefined);
    }
    return promise;
  }

  private getPageTextInfo(pageIndex: number): Promise<PageTextInfo> {
    const cached = this.textInfos.get(pageIndex);
    if (cached) {
      this.textInfos.delete(pageIndex);
      this.textInfos.set(pageIndex, cached);
      return cached;
    }
    const promise = this.getPageProxy(pageIndex)
      .then((p) => p.getTextContent())
      .then((content) => buildPageText(content.items ?? []));
    this.textInfos.set(pageIndex, promise);
    promise.catch(() => {
      if (this.textInfos.get(pageIndex) === promise) {
        this.textInfos.delete(pageIndex);
      }
    });
    while (this.textInfos.size > TEXT_CACHE_LIMIT) {
      const oldest = this.textInfos.keys().next().value as number | undefined;
      if (oldest === undefined) {
        break;
      }
      this.textInfos.delete(oldest);
    }
    return promise;
  }

  private getLinkAnnotations(pageIndex: number, pageProxy: PdfPageLike): Promise<PdfAnnotationLike[]> {
    const cached = this.linkAnnotations.get(pageIndex);
    if (cached) {
      return cached;
    }
    const promise = pageProxy.getAnnotations ? pageProxy.getAnnotations().catch(() => []) : Promise.resolve([]);
    this.linkAnnotations.set(pageIndex, promise);
    while (this.linkAnnotations.size > ANNOTATION_CACHE_LIMIT) {
      const oldest = this.linkAnnotations.keys().next().value as number | undefined;
      if (oldest === undefined) {
        break;
      }
      this.linkAnnotations.delete(oldest);
    }
    return promise;
  }

  // ---- Оверлеи ссылок и подсветок поиска ----

  private async updateSlotOverlays(page: number, render: SlotRenderInfo): Promise<void> {
    const generation = this.generation;
    await Promise.all([
      this.updateSlotLinks(page, render, generation),
      this.updateSlotHighlights(page, render, generation)
    ]);
  }

  private async updateSlotLinks(page: number, render: SlotRenderInfo, generation: number): Promise<void> {
    render.linksHost.replaceChildren();
    try {
      const pageProxy = await this.getPageProxy(page);
      const annotations = await this.getLinkAnnotations(page, pageProxy);
      if (generation !== this.generation || this.slotRenders.get(page) !== render) {
        return;
      }
      const cssViewport = pageProxy.getViewport({ scale: render.scale });
      for (const ann of annotations) {
        if (ann.subtype && ann.subtype !== 'Link') {
          continue;
        }
        if (!ann.rect || ann.rect.length < 4 || (!ann.url && ann.dest == null)) {
          continue;
        }
        const rectCss = pdfRectToViewportRect(ann.rect, cssViewport.transform);
        if (rectCss.width < 2 || rectCss.height < 2) {
          continue;
        }
        const a = document.createElement('a');
        a.className = 'pdf-viewer__link';
        a.style.left = `${rectCss.left}px`;
        a.style.top = `${rectCss.top}px`;
        a.style.width = `${rectCss.width}px`;
        a.style.height = `${rectCss.height}px`;
        a.style.pointerEvents = 'auto';

        const safeUrl = safeHttpUrl(ann.url);
        if (safeUrl && !ann.dest) {
          // Переход в новой вкладке нативный для <a target=_blank>; без JS-обработчика
          // лишнего window.open (иначе всплывающие окна могут блокироваться).
          a.href = safeUrl;
          a.target = '_blank';
          a.rel = 'noopener noreferrer';
        } else if (safeUrl) {
          a.href = safeUrl;
          this.linkActions.set(a, () => {
            window.open(safeUrl, '_blank', 'noopener,noreferrer');
          });
        } else {
          const dest = ann.dest;
          a.href = `#page-${page + 1}`;
          this.linkActions.set(a, () => {
            this.runInBackground(
              this.resolveDestPageIndex(dest).then((targetPage) => {
                if (targetPage !== null) {
                  this.goToPage(targetPage, { recordHistory: true });
                }
              })
            );
          });
        }
        render.linksHost.append(a);
      }
    } catch {
      // Ссылки на странице опциональны.
    }
  }

  private async updateSlotHighlights(page: number, render: SlotRenderInfo, generation: number): Promise<void> {
    render.highlightsHost.replaceChildren();
    const request = this.activeSearchRequest;
    if (!request) {
      return;
    }
    try {
      const info = await this.getPageTextInfo(page);
      if (generation !== this.generation || this.slotRenders.get(page) !== render) {
        return;
      }
      const matches = findPageTextMatches(info.text, request).slice(0, MAX_PAGE_HIGHLIGHT_RECTS);
      if (!matches.length) {
        return;
      }
      const pageProxy = await this.getPageProxy(page);
      if (generation !== this.generation || this.slotRenders.get(page) !== render) {
        return;
      }
      const cssViewport = pageProxy.getViewport({ scale: render.scale });
      const fullW = render.dims.width * render.scale;
      const fullH = render.dims.height * render.scale;
      const frag = document.createDocumentFragment();
      let budget = MAX_PAGE_HIGHLIGHT_RECTS * 3;
      for (const match of matches) {
        const isActive =
          this.activeMatch !== null &&
          this.activeMatch.page === page &&
          this.activeMatch.start === match.start &&
          this.activeMatch.end === match.end;
        const rects: PdfRect[] = highlightRectsForRange(
          info,
          match.start,
          match.end,
          cssViewport.transform,
          fullW,
          fullH
        );
        for (const rect of rects) {
          if (budget-- <= 0) {
            break;
          }
          const div = document.createElement('div');
          div.className = isActive
            ? 'pdf-viewer__highlight pdf-viewer__highlight--active'
            : 'pdf-viewer__highlight';
          div.style.left = `${rect.left}px`;
          div.style.top = `${rect.top}px`;
          div.style.width = `${rect.width}px`;
          div.style.height = `${rect.height}px`;
          frag.append(div);
        }
      }
      render.highlightsHost.replaceChildren(frag);
    } catch {
      // Скан без текстового слоя: ошибок подсветки не показываем.
    }
  }

  private refreshHighlightsOfVisible(): void {
    for (const [page, render] of this.slotRenders) {
      this.runInBackground(this.updateSlotHighlights(page, render, this.generation));
    }
  }

  private setActiveMatch(locator: ReaderLocator | null): void {
    const page = this.pageOfLocator(locator);
    const start = locator?.['start'];
    const end = locator?.['end'];
    if (page !== null && typeof start === 'number' && typeof end === 'number') {
      this.activeMatch = { page, start, end };
    } else {
      this.activeMatch = null;
    }
    this.refreshHighlightsOfVisible();
  }

  private clearHighlights(): void {
    this.activeMatch = null;
    this.activeSearchRequest = null;
    for (const render of this.slotRenders.values()) {
      render.highlightsHost.replaceChildren();
    }
  }

  // ---- Поиск по текстовому слою PDF ----

  private async *runSearch(request: ReaderSearchRequest, signal: AbortSignal): AsyncIterable<ReaderSearchEvent> {
    if (request.mode === 'regex') {
      try {
        new RegExp(request.query, request.matchCase ? 'gu' : 'giu');
      } catch {
        throw new ReaderSearchError('invalid-regex');
      }
    }
    const doc = this.doc;
    if (!doc || this.totalPages === 0 || !request.query.trim()) {
      yield { type: 'done' };
      return;
    }

    this.activeSearchRequest = { ...request };
    this.refreshHighlightsOfVisible();

    const generation = this.generation;
    const indices = this.searchScopePages(request);
    const total = indices.length;
    let scanned = 0;
    for (const pageIndex of indices) {
      if (signal.aborted || generation !== this.generation || !this.doc) {
        return;
      }
      let info: PageTextInfo;
      try {
        info = await this.getPageTextInfo(pageIndex);
      } catch {
        scanned += 1;
        yield { type: 'progress', scanned, total };
        continue;
      }
      if (signal.aborted || generation !== this.generation) {
        return;
      }
      const sectionIndex = chapterIndexOfPage(this.chapters, pageIndex) ?? 0;
      const chapter = this.chapters[sectionIndex];
      const matches = findPageTextMatches(info.text, request);
      const items = matches.map((m) => ({
        locator: {
          type: 'page',
          page: pageIndex,
          total: this.totalPages,
          start: m.start,
          end: m.end
        } satisfies ReaderLocator,
        sectionIndex,
        fraction:
          this.totalPages > 0
            ? Math.min(1, (pageIndex + m.start / Math.max(1, info.text.length)) / this.totalPages)
            : 0,
        excerpt: m.excerpt
      }));
      if (items.length > 0) {
        yield {
          type: 'matches',
          sectionIndex,
          label:
            chapter && (this.chapters.length > 1 || chapter.label !== this.untitledLabel)
              ? chapter.label
              : this.deps.translate('reader.pdf.pagePosition', { page: pageIndex + 1, total: this.totalPages }),
          items
        };
      }
      scanned += 1;
      if (scanned % 2 === 0 || scanned === total) {
        yield { type: 'progress', scanned, total };
      }
    }
    yield { type: 'done' };
  }

  private searchScopePages(request: ReaderSearchRequest): number[] {
    if (request.scope === 'section' && request.sectionIndex !== null && request.sectionIndex !== undefined) {
      const chapter = this.chapters[request.sectionIndex];
      if (chapter) {
        const out: number[] = [];
        for (let p = Math.max(0, chapter.startPage); p < Math.min(this.totalPages, chapter.endPage); p += 1) {
          out.push(p);
        }
        return out;
      }
      return [clampPage(this.currentPage, this.totalPages)];
    }
    const out: number[] = [];
    for (let i = 0; i < this.totalPages; i += 1) {
      out.push(i);
    }
    return out;
  }

  // ---- Зум ----

  private setZoom(nextZoom: number, focal?: { clientX: number; clientY: number }): void {
    const clamped = Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, nextZoom));
    if (Math.abs(clamped - this.zoomFactor) < 0.001) {
      return;
    }
    const scroller = this.scroller;
    let beforeW = 0;
    let beforeH = 0;
    let relX = 0;
    let relY = 0;
    let fx = 0;
    let fy = 0;
    if (scroller) {
      beforeW = scroller.scrollWidth;
      beforeH = scroller.scrollHeight;
      const box = scroller.getBoundingClientRect();
      fx = focal ? focal.clientX - box.left : scroller.clientWidth / 2;
      fy = focal ? focal.clientY - box.top : scroller.clientHeight / 2;
      relX = scroller.scrollLeft + fx;
      relY = scroller.scrollTop + fy;
    }
    this.zoomFactor = clamped;
    this.callbacks?.onZoomChange?.(clamped);

    // Немедленное CSS-масштабирование текущих canvas, чёткая перерисовка — debounce.
    this.layoutAllSlots();
    if (scroller && beforeW > 1 && beforeH > 1) {
      const afterW = scroller.scrollWidth;
      const afterH = scroller.scrollHeight;
      if (afterW > 1 && afterH > 1) {
        scroller.scrollLeft = Math.max(0, (relX * afterW) / beforeW - fx);
        scroller.scrollTop = Math.max(0, (relY * afterH) / beforeH - fy);
      }
    }
    this.scheduleCrispRender();
  }

  private scheduleCrispRender(): void {
    if (this.zoomRenderTimer !== null) {
      clearTimeout(this.zoomRenderTimer);
      this.timers.delete(this.zoomRenderTimer);
    }
    this.zoomRenderTimer = this.later(120, () => {
      this.zoomRenderTimer = null;
      if (this.doc) {
        this.requestRenderPass();
      }
    });
  }

  // ---- Фоновое оглавление по заголовкам ----

  private async buildSuggestedToc(generation: number, signal: AbortSignal): Promise<void> {
    const limit = Math.min(this.totalPages, HEADING_SCAN_MAX_PAGES);
    const collected: Array<{ pageIndex: number; info: PageTextInfo }> = [];
    for (let p = 0; p < limit; p += 4) {
      if (generation !== this.generation || signal.aborted || !this.doc) {
        return;
      }
      const batch = Array.from({ length: Math.min(4, limit - p) }, (_, i) => p + i);
      const infos = await Promise.all(
        batch.map(async (pageIndex) => {
          try {
            const info = await this.getPageTextInfo(pageIndex);
            return { pageIndex, info };
          } catch {
            return null;
          }
        })
      );
      if (generation !== this.generation || signal.aborted) {
        return;
      }
      for (const item of infos) {
        if (item) {
          collected.push(item);
        }
      }
      await new Promise<void>((resolve) => {
        this.later(10, resolve);
      });
    }
    if (generation !== this.generation || signal.aborted || !this.doc || collected.length === 0) {
      return;
    }
    const suggested = suggestHeadingsFromPages(collected);
    if (suggested.length === 0) {
      return;
    }
    this.chapters = buildPdfChapters(suggested, this.totalPages, this.untitledLabel);
    this.sectionMetas = sectionMetasFromChapters(this.chapters, this.totalPages);
    this.tocItems = outlineToToc(suggested, this.untitledLabel);
    this.callbacks?.onTocChange?.(this.tocItems, this.sectionMetas);
    this.emitRelocate();
  }
}
