import type { catalog_ComicManifest } from '@app/api/generated/models/catalog_ComicManifest';
import type { catalog_ComicPage } from '@app/api/generated/models/catalog_ComicPage';
import { fractionFromLocator, type ReaderLocator } from '@app/services/reading/reader-locator';

import { DEFAULT_READER_COMIC, type ReaderComicPrefs, type ReaderPrefs } from '../../reader-prefs';
import type {
  ReaderBookManifest,
  ReaderCapabilities,
  ReaderLocation,
  ReaderOpenCallbacks,
  ReaderSectionInfo,
  ReaderSource,
  ReaderTextAnnotationEngine,
  ReaderTocItem,
  ReaderViewer,
  ReaderZoomEngine
} from '../../reader-contract';
import { throwReaderIfAborted } from '../../reader-contract';
import { readCbzEntries, readCbzEntry, type CbzEntry } from './comic-archive';
import { ComicPageCache } from './comic-page-cache';
import { ComicGestureController } from './comic-gestures';

export interface ComicViewerDeps {
  /** Загрузка страницы с сервера (для онлайн-чтения без скачивания архива). */
  loadRemotePage: (fileId: string, pageIndex: number, signal: AbortSignal) => Promise<Blob>;
  /** Локализация подписей страниц в оглавлении. */
  translate: (key: string, params?: Record<string, unknown>) => string;
}

/**
 * Постраничная читалка комиксов и манги: single/double разворот, LTR/RTL,
 * вписывание в экран/ширину/высоту/свою ширину, зум с панорамированием
 * и непрерывная лента (webtoon). Онлайн страницы подгружаются по одной
 * с сервера, офлайн — из локального CBZ.
 */
export class ComicViewer implements ReaderViewer {
  readonly capabilities: ReaderCapabilities = {
    history: false,
    seek: true,
    typography: false,
    textAnnotations: true,
    footnotes: false,
    search: false,
    comicLayout: true,
    zoom: true
  };

  readonly textAnnotations: ReaderTextAnnotationEngine = {
    sectionMetas: () => this.sectionMetas(),
    sectionIndexOf: (locator) => this.pageOfLocator(locator),
    fractionOf: async (locator) => {
      const page = this.pageOfLocator(locator);
      return page !== null && this.totalPages > 0 ? (page + 1) / this.totalPages : null;
    },
    compare: (a, b) => (this.pageOfLocator(a) ?? 0) - (this.pageOfLocator(b) ?? 0),
    locatorForRange: () => null,
    // Выделения текста на изображениях страниц не рисуются.
    addAnnotation: () => undefined,
    removeAnnotation: () => undefined
  };

  readonly zoom: ReaderZoomEngine = {
    zoomIn: () => this.gestures?.zoomBy(1.25),
    zoomOut: () => this.gestures?.zoomBy(0.8),
    resetZoom: () => this.gestures?.reset()
  };

  private manifest: catalog_ComicManifest | null = null;
  private localEntries: CbzEntry[] = [];
  private localFile: Blob | null = null;
  private cache: ComicPageCache | null = null;
  private callbacks: ReaderOpenCallbacks | null = null;
  private prefs: ReaderPrefs | null = null;

  private host: HTMLElement | null = null;
  private root: HTMLElement | null = null;
  private viewport: HTMLElement | null = null;
  private spreadFrame: HTMLElement | null = null;
  private spread: HTMLElement | null = null;
  private spreadBase: { width: number; height: number } | null = null;
  private scroller: HTMLElement | null = null;
  private spacer: HTMLElement | null = null;
  private strip: HTMLElement | null = null;
  private spreadLoader: HTMLElement | null = null;
  private pageImages = new Map<number, HTMLImageElement>();
  private failedPages = new Set<number>();
  private gestures: ComicGestureController | null = null;

  private currentPage = 0;
  private generation = 0;
  private resizeObserver: ResizeObserver | null = null;
  private layoutFrame = 0;
  private scrollFrame = 0;
  /** Текущий зум ленты (spacer пересчитывается по нему после загрузок/ресайза). */
  private stripZoom = 1;
  /** До какого момента якорь не трогаем: setZoom сам балансирует скролл. */
  private anchorSuppressedUntil = 0;
  /**
   * Якорь скролла ленты: страница + её смещение от верха вьюпорта на момент
   * скролла. Пока страницы догружаются и их высоты «вспыхивают» от 48px
   * (локальный CBZ без манифеста) или меняются от снятия max-width при зуме,
   * якорь возвращает скролл на то место, где читатель реально находился.
   */
  private scrollAnchor: { index: number; offset: number } | null = null;
  /** Индекс якоря прошлого кадра: сканирования стартуют от него, а не от 0. */
  private lastAnchorIndex = 0;
  /** Полный проход окна нужен после программного прыжка (сик/оглавление). */
  private needsFullWindowPass = true;
  /** Курсор амортизованной разгрузки src выше окна (пачка на кадр). */
  private unloadAboveCursor: number | null = null;

  constructor(private readonly deps: ComicViewerDeps) {}

  async open(
    host: HTMLElement,
    source: ReaderSource,
    callbacks: ReaderOpenCallbacks,
    signal: AbortSignal
  ): Promise<ReaderBookManifest> {
    this.destroy();
    this.host = host;
    this.callbacks = callbacks;
    throwReaderIfAborted(signal);

    if (source.comicManifest) {
      this.manifest = source.comicManifest;
      this.localFile = null;
      this.localEntries = [];
    } else if (source.file.size > 0) {
      this.localFile = source.file;
      this.localEntries = await readCbzEntries(source.file);
      if (!this.localEntries.length) {
        throw new Error('comic: в архиве нет страниц');
      }
      this.manifest = null;
    } else {
      throw new Error('comic: нет ни манифеста сервера, ни локального архива');
    }
    throwReaderIfAborted(signal);

    this.cache = new ComicPageCache(
      this.totalPages,
      async (pageIndex, pageSignal) => {
        if (this.localFile) {
          const entry = this.localEntries[pageIndex];
          if (!entry) {
            throw new Error(`comic: страница ${pageIndex} не найдена`);
          }
          return readCbzEntry(this.localFile, entry, pageSignal);
        }
        return this.deps.loadRemotePage(source.fileId, pageIndex, pageSignal);
      },
      8,
      2
    );

    const root = document.createElement('div');
    root.className = 'comic-viewer';
    this.root = root;
    host.replaceChildren(root);
    this.gestures = new ComicGestureController(root, {
      flow: () => this.comicPrefs.flow,
      clickTurn: () => this.prefs?.clickTurn ?? true,
      wheelTurn: () => this.prefs?.wheelTurn ?? true,
      swipeTurn: () => this.prefs?.swipeTurn ?? true,
      zoomPanEnabled: () => this.comicPrefs.zoomPanEnabled,
      goLeft: () => this.goLeft(),
      goRight: () => this.goRight(),
      viewport: () => (this.comicPrefs.flow === 'scrolled' ? this.scroller : this.viewport),
      content: () => (this.comicPrefs.flow === 'scrolled' ? this.strip : this.spread),
      applyZoom: (zoom) => this.applyZoom(zoom),
      onZoomChange: (zoom) => this.callbacks?.onZoomChange?.(zoom),
      onViewChange: () => this.updatePanState()
    });

    if (typeof ResizeObserver !== 'undefined') {
      this.resizeObserver = new ResizeObserver(() => {
        if (this.comicPrefs.flow === 'scrolled') {
          this.applyZoom(this.stripZoom);
          this.scheduleScrolledSync();
        } else {
          // clientWidth вьюпорта меняется при появлении скроллбара: базовая
          // ширина разворота обязана следовать за ним, иначе появляется горизонталь.
          this.applyZoom(this.stripZoom, true);
        }
        this.gestures?.refresh();
      });
      this.resizeObserver.observe(root);
    }

    return {
      title: this.displayTitle(source.file.name),
      toc: this.buildToc(),
      previousIssueFileId: this.manifest?.previousFileId ?? undefined,
      previousIssueFormat: this.manifest?.previousFileFormat ?? undefined,
      nextIssueFileId: this.manifest?.nextFileId ?? this.manifest?.nextUnreadFileId ?? undefined,
      nextIssueFormat: this.manifest?.nextFileFormat ?? undefined
    };
  }

  async init(initial: ReaderLocator | null): Promise<void> {
    const saved = this.pageOfLocator(initial);
    if (saved !== null) {
      this.goToPage(saved, false);
      return;
    }
    const fraction = fractionFromLocator(initial);
    if (fraction !== null && this.totalPages > 0) {
      this.goToPage(Math.min(this.totalPages - 1, Math.floor(fraction * this.totalPages)), false);
      return;
    }
    this.goToPage(0, false);
  }

  setPreferences(prefs: ReaderPrefs): void {
    const previous = this.prefs?.comic;
    const next = prefs.comic;
    this.prefs = prefs;
    if (!this.root || !this.manifestReady) {
      return;
    }
    const layoutChanged =
      !previous ||
      previous.flow !== next.flow ||
      previous.columns !== next.columns ||
      this.resolveDirection(previous) !== this.resolveDirection(next);
    const fitChanged = !previous || previous.fit !== next.fit || previous.fitWidth !== next.fitWidth;
    const chromeChanged = !!previous && (previous.header !== next.header || previous.footer !== next.footer);
    if (layoutChanged || fitChanged) {
      this.gestures?.reset();
      this.render();
    } else {
      if (previous.zoomPanEnabled !== next.zoomPanEnabled) {
        this.gestures?.reset();
        if (next.flow === 'scrolled') {
          // reset() обнуляет скролл ленты — возвращаемся к странице,
          // которую читали, а не на первую.
          this.goToPage(this.currentPage, false);
        }
      }
      this.applyFit(this.root);
      this.updatePanState();
    }
    if (chromeChanged) {
      // Effect настроек может отработать до новой высоты header/footer в DOM.
      // На следующем кадре stage уже имеет конечную высоту — перемеряем fit.
      this.schedulePaginatedRebase();
    }
  }

  next(): void {
    if (this.comicPrefs.flow === 'scrolled') {
      this.scroller?.scrollBy({ top: this.pageHeight(), behavior: 'smooth' });
      return;
    }
    this.goToPage(this.currentPage + this.comicPrefs.columns);
  }

  prev(): void {
    if (this.comicPrefs.flow === 'scrolled') {
      this.scroller?.scrollBy({ top: -this.pageHeight(), behavior: 'smooth' });
      return;
    }
    this.goToPage(this.currentPage - this.comicPrefs.columns);
  }

  goLeft(): void {
    if (this.resolveTurnDirection() === 'rtl') {
      this.next();
    } else {
      this.prev();
    }
  }

  goRight(): void {
    if (this.resolveTurnDirection() === 'rtl') {
      this.prev();
    } else {
      this.next();
    }
  }

  goTo(target: string): void {
    const match = /^page:(\d+)$/.exec(target);
    if (match) {
      this.goToPage(Number(match[1]));
    }
  }

  goToLocator(locator: ReaderLocator): void {
    const page = this.pageOfLocator(locator);
    if (page !== null) {
      this.goToPage(page);
      return;
    }
    const fraction = fractionFromLocator(locator);
    if (fraction !== null) {
      this.goToFraction(fraction);
    }
  }

  goToFraction(fraction: number): void {
    if (this.totalPages <= 0) {
      return;
    }
    const clamped = Math.min(1, Math.max(0, fraction));
    this.goToPage(Math.min(this.totalPages - 1, Math.floor(clamped * this.totalPages)));
  }

  historyBack(): void {
    // История переходов внутри выпуска не ведётся.
  }

  historyForward(): void {
    // История переходов внутри выпуска не ведётся.
  }

  scrollBy(delta: number): void {
    this.scroller?.scrollBy({ top: delta });
  }

  destroy(): void {
    this.generation += 1;
    this.resizeObserver?.disconnect();
    this.resizeObserver = null;
    if (this.layoutFrame && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(this.layoutFrame);
      this.layoutFrame = 0;
    }
    if (this.scrollFrame && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(this.scrollFrame);
      this.scrollFrame = 0;
    }
    this.unbindScroll();
    this.gestures?.destroy();
    this.gestures = null;
    this.cache?.destroy();
    this.cache = null;
    this.host?.replaceChildren();
    this.root = null;
    this.viewport = null;
    this.spreadFrame = null;
    this.spread = null;
    this.spreadBase = null;
    this.scroller = null;
    this.spacer = null;
    this.strip = null;
    this.spreadLoader = null;
    this.pageImages.clear();
    this.failedPages.clear();
    this.manifest = null;
    this.localEntries = [];
    this.localFile = null;
    this.callbacks = null;
    this.host = null;
  }

  private get comicPrefs(): ReaderComicPrefs {
    return this.prefs?.comic ?? DEFAULT_READER_COMIC;
  }

  private get totalPages(): number {
    return this.manifest?.pages?.length ?? this.localEntries.length;
  }

  private get manifestReady(): boolean {
    return this.totalPages > 0;
  }

  private resolveDirection(prefs: ReaderComicPrefs = this.comicPrefs): 'ltr' | 'rtl' {
    if (prefs.direction === 'ltr' || prefs.direction === 'rtl') {
      return prefs.direction;
    }
    return this.manifest?.readingDirection === 'rtl' ? 'rtl' : 'ltr';
  }

  private resolveTurnDirection(prefs: ReaderComicPrefs = this.comicPrefs): 'ltr' | 'rtl' {
    if (prefs.turnDirection === 'ltr' || prefs.turnDirection === 'rtl') {
      return prefs.turnDirection;
    }
    return this.resolveDirection(prefs);
  }

  private displayTitle(fileName: string): string {
    if (this.manifest?.title) {
      const series = this.manifest.seriesName;
      return series && series !== this.manifest.title
        ? `${series} — ${this.manifest.title}`
        : this.manifest.title;
    }
    return fileName.replace(/\.cbz$/i, '') || 'Comic';
  }

  private buildToc(): ReaderTocItem[] {
    const total = this.totalPages;
    const pages = this.manifest?.pages;
    return Array.from({ length: total }, (_, index) => {
      const name = pages?.[index]?.name;
      const shortName = name?.split('/').pop();
      return {
        href: `page:${index}`,
        label: this.deps.translate('reader.comic.pageLabel', {
          page: index + 1,
          total,
          name: shortName ? ` · ${shortName}` : ''
        })
      };
    });
  }

  private sectionMetas(): ReaderSectionInfo[] {
    const total = this.totalPages;
    return Array.from({ length: total }, (_, index) => ({
      index,
      total,
      fraction: total > 0 ? (index + 1) / total : 0,
      label: this.deps.translate('reader.comic.pageLabel', { page: index + 1, total, name: '' })
    }));
  }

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

  private applyFit(root: HTMLElement): void {
    const comic = this.comicPrefs;
    root.dataset['fit'] = comic.fit;
    root.dataset['flow'] = comic.flow;
    root.dataset['dir'] = this.resolveDirection(comic);
    root.dataset['columns'] = String(comic.flow === 'paginated' ? comic.columns : 1);
    root.style.touchAction = comic.zoomPanEnabled ? 'none' : 'pan-y';
    // Скроллер ленты — сам scroll-контейнер: по цепочке touch-action жест
    // решает ОН (не корень). Паны отдаём браузеру (pan-x pan-y — нативно,
    // с momentum), пинч остаётся нашему pointer-жесту.
    if (this.scroller) {
      this.scroller.style.touchAction = comic.zoomPanEnabled ? 'pan-x pan-y' : 'pan-y';
    }
    if (comic.fit === 'custom') {
      root.style.setProperty('--comic-fit-width', `${comic.fitWidth}%`);
    } else {
      root.style.removeProperty('--comic-fit-width');
    }
  }

  private applyZoom(zoom: number, rebase = false): void {
    this.stripZoom = zoom;
    // Во время жеста зума скролл балансирует сам setZoom вокруг фокусной
    // точки — если якорь тут же «дожмёт» scrollTop к старому смещению,
    // получаются рывки/ступени на пинче.
    this.anchorSuppressedUntil = Date.now() + 250;
    this.root?.classList.toggle('comic-viewer--zoomed', zoom > 1.001);
    if (this.comicPrefs.flow === 'scrolled') {
      if (this.strip && this.spacer && this.scroller) {
        // Базовая ширина фиксируется в px: зум — только transform на strip,
        // а реальный диапазон скролла задаёт spacer. На кадр зума нет reflow
        // обёрток и перерисовки страниц — только композитор (как в paginated).
        const scrollerWidth = this.scroller.clientWidth || 800;
        const fit = this.comicPrefs.fit;
        if (fit === 'custom') {
          this.strip.style.width = `${Math.round((scrollerWidth * this.comicPrefs.fitWidth) / 100)}px`;
        } else if (fit === 'original') {
          this.strip.style.width = 'max-content';
        } else {
          this.strip.style.width = `${scrollerWidth}px`;
        }
        this.strip.style.transform = Math.abs(zoom - 1) > 0.001 ? `scale(${zoom})` : '';
        const base = this.strip.offsetWidth || scrollerWidth;
        this.spacer.style.width = `${base * zoom}px`;
        this.spacer.style.height = `${this.strip.offsetHeight * zoom}px`;
      }
      return;
    }
    const viewport = this.viewport;
    const frame = this.spreadFrame;
    const spread = this.spread;
    if (!viewport || !frame || !spread) {
      return;
    }
    if (rebase || !this.spreadBase) {
      this.spreadBase = this.measureSpreadBase(viewport, spread);
    }
    const { width, height } = this.spreadBase;
    // Transform не меняет layout-размер. Фрейм задаёт реальные границы
    // скролла и центрируется margin:auto, а spread остаётся базового размера.
    frame.style.width = `${width * zoom}px`;
    frame.style.height = `${height * zoom}px`;
    spread.style.width = `${width}px`;
    spread.style.height = `${height}px`;
    spread.style.transform = zoom === 1 ? '' : `scale(${zoom})`;
  }

  private schedulePaginatedRebase(): void {
    if (this.comicPrefs.flow !== 'paginated') {
      return;
    }
    if (typeof requestAnimationFrame !== 'function') {
      this.applyZoom(this.stripZoom, true);
      return;
    }
    if (this.layoutFrame) {
      return;
    }
    this.layoutFrame = requestAnimationFrame(() => {
      this.layoutFrame = 0;
      if (this.comicPrefs.flow === 'paginated' && this.viewport) {
        this.applyZoom(this.stripZoom, true);
        this.gestures?.refresh();
      }
    });
  }

  /** Базовый размер разворота до зума, уже с учётом реальных скроллбаров. */
  private measureSpreadBase(viewport: HTMLElement, spread: HTMLElement): { width: number; height: number } {
    const viewportRect = viewport.getBoundingClientRect();
    const hostRect = this.host?.getBoundingClientRect();
    const viewportWidth = viewport.clientWidth || viewportRect.width || hostRect?.width || 800;
    const viewportHeight = viewport.clientHeight || viewportRect.height || hostRect?.height || 600;
    const fit = this.comicPrefs.fit;
    let width = viewportWidth;
    let height = viewportHeight;
    // Измеряем содержимое, не очищая размеры внешнего фрейма: исчезновение
    // скроллбара на время замера иначе создаёт цикл ResizeObserver.
    spread.style.minWidth = '0';
    spread.style.minHeight = '0';
    if (fit === 'width' || fit === 'custom') {
      width = viewportWidth * (fit === 'custom' ? this.comicPrefs.fitWidth / 100 : 1);
      spread.style.width = `${width}px`;
      spread.style.height = 'max-content';
      height = Math.max(viewportHeight, spread.offsetHeight);
    } else if (fit === 'height') {
      spread.style.width = 'max-content';
      spread.style.height = `${height}px`;
      width = Math.max(viewportWidth, spread.offsetWidth);
    } else if (fit === 'original') {
      spread.style.width = 'max-content';
      spread.style.height = 'max-content';
      width = Math.max(viewportWidth, spread.offsetWidth);
      height = Math.max(viewportHeight, spread.offsetHeight);
    }
    return { width, height };
  }

  private updatePanState(): void {
    const vp = this.comicPrefs.flow === 'scrolled' ? this.scroller : this.viewport;
    // Порог совпадает с ComicGestureController: пару пикселей округления
    // не считаем прокруткой, иначе браузер снова перехватит разрешённый свайп.
    const horizontalPan = this.comicPrefs.zoomPanEnabled && !!vp && vp.scrollWidth > vp.clientWidth + 2;
    const pannable = this.comicPrefs.zoomPanEnabled && !!vp && (horizontalPan || vp.scrollHeight > vp.clientHeight + 1);
    this.root?.classList.toggle('comic-viewer--pannable', pannable);
    if (this.viewport && this.comicPrefs.flow === 'paginated') {
      // Viewport — ближайший scroll-контейнер к точке касания, поэтому именно
      // его touch-action решает, уйдёт ли жест браузеру. Без горизонтальной
      // прокрутки оставляем нативную только вертикаль: иначе Chrome забирает
      // свайп себе, эмитит pointercancel, и перелистывание не срабатывает.
      this.viewport.style.touchAction = horizontalPan ? 'pan-x pan-y' : 'pan-y';
    }
  }

  private render(): void {
    if (!this.root) {
      return;
    }
    const generation = ++this.generation;
    if (this.layoutFrame && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(this.layoutFrame);
      this.layoutFrame = 0;
    }
    this.spreadBase = null;
    this.resizeObserver?.disconnect();
    this.resizeObserver?.observe(this.root);
    this.applyFit(this.root);
    this.unbindScroll();
    this.pageImages.clear();
    this.failedPages.clear();
    this.scrollAnchor = null;
    this.lastAnchorIndex = 0;
    this.needsFullWindowPass = true;
    this.unloadAboveCursor = null;
    this.root.replaceChildren();

    if (this.comicPrefs.flow === 'scrolled') {
      const scroller = document.createElement('div');
      scroller.className = 'comic-viewer__scroller';
      // Нативные паны (обе оси при зуме) — браузеру на композиторе; щипок и
      // прочие жесты — нашему ComicGestureController (pinch-zoom не отдан).
      scroller.style.touchAction = this.comicPrefs.zoomPanEnabled ? 'pan-x pan-y' : 'pan-y';
      const spacer = document.createElement('div');
      spacer.className = 'comic-viewer__spacer';
      const strip = document.createElement('div');
      strip.className = 'comic-viewer__strip';
      for (let index = 0; index < this.totalPages; index += 1) {
        const wrapper = document.createElement('div');
        wrapper.className = 'comic-viewer__scrolled-page';
        wrapper.dataset['page'] = String(index);
        const page = this.manifest?.pages?.[index];
        if (page?.width && page.height) {
          wrapper.style.aspectRatio = `${page.width} / ${page.height}`;
        }
        const img = document.createElement('img');
        img.alt = this.deps.translate('reader.comic.pageAlt', { page: index + 1 });
        img.draggable = false;
        wrapper.append(img);
        strip.append(wrapper);
        this.pageImages.set(index, img);
      }
      spacer.append(strip);
      scroller.append(spacer);
      this.root.append(scroller);
      this.scroller = scroller;
      this.spacer = spacer;
      this.strip = strip;
      this.viewport = null;
      this.spreadFrame = null;
      this.spread = null;
      this.spreadLoader = null;
      this.applyZoom(1);
      this.bindScroll(scroller);
      void this.renderScrolledWindow(generation);
      this.goToPage(this.currentPage, false);
      return;
    }

    this.scroller = null;
    this.spacer = null;
    this.strip = null;
    const viewport = document.createElement('div');
    viewport.className = 'comic-viewer__viewport';
    const frame = document.createElement('div');
    frame.className = 'comic-viewer__spread-frame';
    const spread = document.createElement('div');
    spread.className = 'comic-viewer__spread';
    for (const index of this.visibleSpread()) {
      const img = document.createElement('img');
      img.className = 'comic-viewer__page';
      img.alt = this.deps.translate('reader.comic.pageAlt', { page: index + 1 });
      img.draggable = false;
      img.dataset['page'] = String(index);
      const page = this.manifest?.pages?.[index];
      if (page?.width && page.height) {
        // Пропорции известны до сети: первый расчёт fit не ждёт onload.
        img.width = page.width;
        img.height = page.height;
      }
      spread.append(img);
      this.pageImages.set(index, img);
    }
    const loader = document.createElement('div');
    loader.className = 'comic-viewer__loader';
    loader.hidden = true;
    loader.innerHTML = '<span class="comic-viewer__spinner" aria-hidden="true"></span>';
    spread.append(loader);
    frame.append(spread);
    viewport.append(frame);
    this.root.append(viewport);
    this.viewport = viewport;
    this.spreadFrame = frame;
    this.spread = spread;
    this.spreadLoader = loader;
    this.resizeObserver?.observe(viewport);
    // Разворот пересоздан — восстанавливаем текущий зум (keepZoomOnTurn).
    this.applyZoom(this.stripZoom, true);
    // Контрольный замер после Angular-кадра: header/footer могли изменить
    // высоту stage уже после синхронного создания DOM разворота.
    this.schedulePaginatedRebase();
    this.updatePanState();
    // Позицию сообщаем сразу при переключении страницы, не дожидаясь сети:
    // восстановление прогресса и кнопки навигации не должны зависеть от загрузки картинки.
    this.emitRelocate();
    void this.fillImages(this.visibleSpread(), generation);
  }

  private visibleSpread(): number[] {
    const count = this.comicPrefs.columns === 2 ? 2 : 1;
    const start = count === 2 ? Math.floor(this.currentPage / 2) * 2 : this.currentPage;
    const indices: number[] = [];
    for (let i = start; i < start + count && i < this.totalPages; i += 1) {
      indices.push(i);
    }
    if (count === 2 && this.resolveDirection() === 'rtl') {
      indices.reverse();
    }
    return indices;
  }

  private async fillImages(indices: number[], generation: number): Promise<void> {
    const cache = this.cache;
    if (!cache) {
      return;
    }
    if (this.spreadLoader) {
      this.spreadLoader.hidden = false;
    }
    await Promise.all(
      indices.map(async (index) => {
        const img = this.pageImages.get(index);
        if (!img) {
          return;
        }
        this.failedPages.delete(index);
        try {
          const url = await cache.get(index);
          if (generation === this.generation && this.pageImages.get(index) === img) {
            img.onload = () => {
              if (generation === this.generation) {
                this.onPageLayoutSettled(img);
              }
            };
            img.src = url;
            img.classList.add('is-loaded');
            img.parentElement?.classList.add('is-loaded');
            img.parentElement?.querySelector('.comic-viewer__page-error')?.remove();
          }
        } catch {
          if (generation === this.generation && this.pageImages.get(index) === img && this.cache === cache) {
            this.failedPages.add(index);
            this.showPageError(index);
          }
        }
      })
    );
    if (generation === this.generation && this.spreadLoader) {
      this.spreadLoader.hidden = true;
      this.gestures?.refresh();
    }
  }

  private showPageError(index: number): void {
    const img = this.pageImages.get(index);
    const host = img?.parentElement;
    if (!host || host.querySelector('.comic-viewer__page-error')) {
      return;
    }
    const box = document.createElement('div');
    box.className = 'comic-viewer__page-error';
    const label = document.createElement('span');
    label.textContent = this.deps.translate('reader.comic.pageError', { page: index + 1 });
    const retry = document.createElement('button');
    retry.type = 'button';
    retry.className = 'comic-viewer__retry';
    retry.setAttribute('data-comic-controls', '');
    retry.textContent = this.deps.translate('common.retry');
    retry.addEventListener('click', (event) => {
      event.stopPropagation();
      box.remove();
      void this.fillImages([index], this.generation);
    });
    box.append(label, retry);
    host.append(box);
  }

  private async renderScrolledWindow(generation: number): Promise<void> {
    if (!this.cache || !this.scroller) {
      return;
    }
    const viewport = this.scroller.getBoundingClientRect();
    const preloadBefore = viewport.height * 2;
    const preloadAfter = viewport.height * 3;
    const wanted: number[] = [];
    // Позиции монотонны: при обычном скролле сканируем от якоря и обрываемся
    // за нижней кромкой окна (O(окна) на кадр). Полный проход — после
    // программного прыжка, чтобы снять src в районе старой позиции.
    const full = this.needsFullWindowPass;
    this.needsFullWindowPass = false;
    const rectOf = (index: number): DOMRect | undefined =>
      this.pageImages.get(index)?.parentElement?.getBoundingClientRect();
    // Верх окна: от якоря вверх через страницы в пределах preloadBefore —
    // они должны остаться загруженными (быстрый флинг назад не должен мигать).
    let upper = full ? 0 : Math.max(0, (this.scrollAnchor?.index ?? this.currentPage) - 1);
    if (!full) {
      while (upper > 0) {
        const rect = rectOf(upper - 1);
        if (!rect || rect.bottom < viewport.top - preloadBefore) {
          break;
        }
        upper -= 1;
      }
    }
    const limit = viewport.bottom + preloadAfter;
    for (let index = upper; index < this.totalPages; index += 1) {
      const img = this.pageImages.get(index);
      const wrapper = img?.parentElement;
      if (!img || !wrapper) {
        continue;
      }
      const rect = wrapper.getBoundingClientRect();
      if (rect.bottom >= viewport.top - preloadBefore && rect.top <= limit) {
        wanted.push(index);
      } else if (img.src && full) {
        img.removeAttribute('src');
        img.classList.remove('is-loaded');
        wrapper.classList.remove('is-loaded');
      }
      if (!full && rect.top > limit) {
        break;
      }
    }
    // Разгрузка выше окна — амортизовано (пачка на кадр): иначе глубокий
    // скролл копит decoded-страницы выше вьюпорта и съедает память.
    if (!full) {
      if (this.unloadAboveCursor === null || this.unloadAboveCursor > upper) {
        this.unloadAboveCursor = upper;
      }
      let budget = 12;
      let cursor = this.unloadAboveCursor;
      while (cursor > 0 && budget > 0) {
        cursor -= 1;
        const img = this.pageImages.get(cursor);
        if (img?.src) {
          img.removeAttribute('src');
          img.classList.remove('is-loaded');
          img.parentElement?.classList.remove('is-loaded');
        }
        budget -= 1;
      }
      this.unloadAboveCursor = cursor;
    } else {
      this.unloadAboveCursor = null;
    }
    // Страницы окна не вытесняются из кэша: их <img> держит object URL,
    // а отзыв URL у показанной страницы даёт «мёртвую картинку».
    this.cache.retainOnly(wanted);
    await this.fillImages(wanted, generation);
    // Возвращаем скролл к якорю после изменения высот (зум/догрузка).
    this.restoreScrollAnchor();
  }

  private scheduleScrolledSync(): void {
    if (this.comicPrefs.flow !== 'scrolled' || typeof requestAnimationFrame !== 'function' || this.scrollFrame) {
      return;
    }
    this.scrollFrame = requestAnimationFrame(() => {
      this.scrollFrame = 0;
      const generation = this.generation;
      void this.renderScrolledWindow(generation).then(() => {
        if (generation === this.generation) {
          // Якорь уже восстановлен внутри renderScrolledWindow — фиксируем
          // текущую страницу по центру вьюпорта.
          this.syncCurrentFromScroll();
        }
      });
    });
  }

  /** Страница, с которой начинается вьюпорт, + её смещение от его верха. */
  private captureScrollAnchor(): void {
    if (!this.scroller || this.comicPrefs.flow !== 'scrolled' || this.totalPages === 0) {
      this.scrollAnchor = null;
      return;
    }
    const viewportTop = this.scroller.getBoundingClientRect().top;
    const rectOf = (index: number): DOMRect | undefined =>
      this.pageImages.get(index)?.parentElement?.getBoundingClientRect();
    // Позиции страниц монотонны: идём от якоря прошлого кадра, а не от 0.
    let index = Math.min(this.lastAnchorIndex, this.totalPages - 1);
    let rect = rectOf(index);
    while (index > 0 && rect && rect.top > viewportTop + 1) {
      index -= 1;
      rect = rectOf(index);
    }
    while (index < this.totalPages - 1 && rect && rect.bottom <= viewportTop + 1) {
      index += 1;
      rect = rectOf(index);
    }
    if (rect) {
      this.scrollAnchor = { index, offset: rect.top - viewportTop };
      this.lastAnchorIndex = index;
    } else {
      this.scrollAnchor = null;
    }
  }

  /** Возвращаем скролл к якорю после изменения высот страниц выше него. */
  private restoreScrollAnchor(): void {
    const anchor = this.scrollAnchor;
    const scroller = this.scroller;
    if (!anchor || !scroller || this.comicPrefs.flow !== 'scrolled') {
      return;
    }
    // Во время жеста зума скролл держит setZoom — иначе якорь дерётся с ним.
    if (Date.now() < this.anchorSuppressedUntil) {
      return;
    }
    const wrapper = this.pageImages.get(anchor.index)?.parentElement;
    if (!wrapper) {
      this.scrollAnchor = null;
      return;
    }
    const delta =
      wrapper.getBoundingClientRect().top - scroller.getBoundingClientRect().top - anchor.offset;
    if (Math.abs(delta) > 0.5) {
      scroller.scrollTop += delta;
    }
  }

  /**
   * Страница дорисовалась: пиним её пропорции (у локального CBZ без манифеста
   * обёртка до загрузки — 48px заглушка) и возвращаем скролл к якорю —
   * иначе догрузка взрывает высоты и лента уезжает.
   */
  private onPageLayoutSettled(img: HTMLImageElement): void {
    const wrapper = img.parentElement;
    if (wrapper && !wrapper.style.aspectRatio && img.naturalWidth > 0 && img.naturalHeight > 0) {
      wrapper.style.aspectRatio = `${img.naturalWidth} / ${img.naturalHeight}`;
    }
    // Порядок важен: сначала возвращаем скролл к якорю (восстановление
    // подавлено самим applyZoom), затем пересчитываем размеры spacer.
    this.restoreScrollAnchor();
    this.applyZoom(this.stripZoom, true);
    this.gestures?.refresh();
  }

  private syncCurrentFromScroll(): void {
    if (!this.scroller || this.comicPrefs.flow !== 'scrolled') {
      return;
    }
    const viewport = this.scroller.getBoundingClientRect();
    const centerY = viewport.top + viewport.height / 2;
    let best = 0;
    let bestDistance = Number.POSITIVE_INFINITY;
    for (const [index, img] of this.pageImages) {
      const rect = img.parentElement?.getBoundingClientRect();
      if (!rect) {
        continue;
      }
      // Позиции монотонны: дальше этого места центр ближе уже не станет.
      if (rect.top - centerY > bestDistance) {
        break;
      }
      const distance = Math.abs(rect.top + rect.height / 2 - centerY);
      if (distance < bestDistance) {
        bestDistance = distance;
        best = index;
      }
    }
    if (best !== this.currentPage) {
      this.currentPage = best;
      this.emitRelocate();
    }
  }

  private pageHeight(): number {
    return this.scroller?.clientHeight || 600;
  }

  private goToPage(page: number, userInitiated = true): void {
    if (!this.totalPages) {
      return;
    }
    const nextPage = Math.min(this.totalPages - 1, Math.max(0, Math.round(page)));
    const changed = nextPage !== this.currentPage;
    this.currentPage = nextPage;
    if (this.comicPrefs.flow === 'scrolled') {
      const wrapper = this.pageImages.get(nextPage)?.parentElement;
      if (wrapper && this.scroller) {
        const top =
          wrapper.getBoundingClientRect().top -
          this.scroller.getBoundingClientRect().top +
          this.scroller.scrollTop;
        // Пиним страницу якорем: пока она догружается и высота ленты
        // «вспыхивает», скролл останется на ней, а не уедет в начало.
        this.scrollAnchor = { index: nextPage, offset: 0 };
        this.scroller.scrollTo?.({ top, behavior: userInitiated && changed ? 'smooth' : 'auto' });
      }
      if (changed) {
        // Прыжок на другую страницу: следующий проход окна — полный,
        // чтобы разгрузить страницы в районе старой позиции.
        this.needsFullWindowPass = true;
        this.scheduleScrolledSync();
      }
      return;
    }
    if (!changed && this.root?.querySelector('.comic-viewer__spread')) {
      this.cache?.prefetch(nextPage);
      return;
    }
    // По умолчанию зум сбрасывается к вписыванию; настройка keepZoomOnTurn
    // оставляет его (полезно для мелкого текста на телефоне).
    if (!this.comicPrefs.keepZoomOnTurn) {
      this.gestures?.reset();
    }
    this.render();
  }

  private emitRelocate(): void {
    const total = this.totalPages;
    if (!total) {
      return;
    }
    const locator: ReaderLocator = { type: 'page', page: this.currentPage, total };
    const pageInfo: catalog_ComicPage | undefined = this.manifest?.pages?.[this.currentPage];
    const location: ReaderLocation = {
      locator,
      // Последняя страница даёт 1.0 (>= 0.98) для автостатуса «прочитано».
      fraction: (this.currentPage + 1) / total,
      tocHref: `page:${this.currentPage}`,
      tocLabel: this.deps.translate('reader.comic.pageLabel', {
        page: this.currentPage + 1,
        total,
        name: pageInfo?.name ? ` · ${pageInfo.name.split('/').pop()}` : ''
      })
    };
    this.callbacks?.onRelocate(location);
  }

  private bindScroll(scroller: HTMLElement): void {
    scroller.addEventListener('scroll', this.onScroll, { passive: true });
  }

  private unbindScroll(): void {
    this.scroller?.removeEventListener('scroll', this.onScroll);
  }

  private onScroll = (): void => {
    this.captureScrollAnchor();
    this.scheduleScrolledSync();
  };
}
