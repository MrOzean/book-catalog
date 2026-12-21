import type { catalog_ComicManifest } from '@app/api/generated/models/catalog_ComicManifest';
import type { catalog_ComicPage } from '@app/api/generated/models/catalog_ComicPage';
import type { ReaderLocator } from '@app/services/reading/reader-locator';

import type { ReaderPrefs } from '../../reader-prefs';
import type {
  ReaderBookManifest,
  ReaderCapabilities,
  ReaderLocation,
  ReaderOpenCallbacks,
  ReaderSectionInfo,
  ReaderSource,
  ReaderTextAnnotationEngine,
  ReaderTocItem,
  ReaderViewer
} from '../../reader-contract';
import { throwReaderIfAborted } from '../../reader-contract';
import { readCbzEntries, readCbzEntry, type CbzEntry } from './comic-archive';
import { ComicPageCache } from './comic-page-cache';

const WHEEL_THRESHOLD = 50;
const WHEEL_COOLDOWN_MS = 220;
const SWIPE_MIN_PX = 50;
const SWIPE_MAX_MS = 600;
const CLICK_ZONE_FRACTION = 0.3;

export interface ComicViewerDeps {
  /** Загрузка страницы с сервера (для онлайн-чтения без скачивания архива). */
  loadRemotePage: (fileId: string, pageIndex: number, signal: AbortSignal) => Promise<Blob>;
  /** Локализация подписей страниц в оглавлении. */
  translate: (key: string, params?: Record<string, unknown>) => string;
}

/**
 * Постраничная читалка комиксов и манги: single/double разворот, LTR/RTL,
 * вписывание в экран/ширину/высоту и непрерывная лента (webtoon).
 * Онлайн страницы подгружаются по одной с сервера, офлайн — из локального CBZ.
 */
export class ComicViewer implements ReaderViewer {
  readonly capabilities: ReaderCapabilities = {
    history: false,
    seek: true,
    typography: false,
    textAnnotations: true,
    footnotes: false,
    search: false,
    comicLayout: true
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

  private manifest: catalog_ComicManifest | null = null;
  private localEntries: CbzEntry[] = [];
  private localFile: Blob | null = null;
  private cache: ComicPageCache | null = null;
  private callbacks: ReaderOpenCallbacks | null = null;
  private prefs: ReaderPrefs | null = null;

  private host: HTMLElement | null = null;
  private root: HTMLElement | null = null;
  private scrollContainer: HTMLElement | null = null;
  private pageImages = new Map<number, HTMLImageElement>();

  private currentPage = 0;
  private generation = 0;
  private wheelAccum = 0;
  private wheelCooldownUntil = 0;
  private swipeStart: { x: number; y: number; time: number } | null = null;
  private suppressClick = false;
  private resizeObserver: ResizeObserver | null = null;
  private scrollFrame = 0;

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
    this.bindInput(root);

    if (this.localFile && typeof ResizeObserver !== 'undefined') {
      // В scrolled-режиме локальный файл отслеживает размеры через ResizeObserver.
      this.resizeObserver = new ResizeObserver(() => this.scheduleScrolledSync());
      this.resizeObserver.observe(root);
    }

    return {
      title: this.displayTitle(source.file.name),
      toc: this.buildToc(),
      nextIssueFileId: this.manifest?.nextFileId ?? this.manifest?.nextUnreadFileId
    };
  }

  async init(initial: ReaderLocator | null): Promise<void> {
    const saved = this.pageOfLocator(initial);
    this.goToPage(saved ?? 0, false);
  }

  setPreferences(prefs: ReaderPrefs): void {
    const previous = this.prefs;
    this.prefs = prefs;
    if (!this.root || !this.manifestReady) {
      return;
    }
    const directionChanged =
      previous && this.resolveDirection(previous) !== this.resolveDirection(prefs);
    const flowChanged = previous?.flow !== prefs.flow;
    const columnsChanged = previous?.columns !== prefs.columns;
    if (!previous || flowChanged) {
      this.render();
    } else if (directionChanged || columnsChanged) {
      this.render();
    } else {
      this.applyFit(this.root);
    }
  }

  next(): void {
    const step = this.prefs?.flow === 'scrolled' ? 1 : (this.prefs?.columns ?? 1);
    if (this.prefs?.flow === 'scrolled') {
      this.scrollContainer?.scrollBy({ top: this.pageHeight(), behavior: 'smooth' });
      return;
    }
    this.goToPage(this.currentPage + step);
  }

  prev(): void {
    if (this.prefs?.flow === 'scrolled') {
      this.scrollContainer?.scrollBy({ top: -this.pageHeight(), behavior: 'smooth' });
      return;
    }
    this.goToPage(this.currentPage - (this.prefs?.columns ?? 1));
  }

  goLeft(): void {
    if (this.resolveDirection() === 'rtl') {
      this.next();
    } else {
      this.prev();
    }
  }

  goRight(): void {
    if (this.resolveDirection() === 'rtl') {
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
    this.scrollContainer?.scrollBy({ top: delta });
  }

  destroy(): void {
    this.generation += 1;
    this.resizeObserver?.disconnect();
    this.resizeObserver = null;
    if (this.scrollFrame && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(this.scrollFrame);
      this.scrollFrame = 0;
    }
    this.unbindInput();
    this.cache?.destroy();
    this.cache = null;
    this.host?.replaceChildren();
    this.root = null;
    this.scrollContainer = null;
    this.pageImages.clear();
    this.manifest = null;
    this.localEntries = [];
    this.localFile = null;
    this.callbacks = null;
    this.host = null;
  }

  private get totalPages(): number {
    return this.manifest?.pages?.length ?? this.localEntries.length;
  }

  private get manifestReady(): boolean {
    return this.totalPages > 0;
  }

  private get effectiveDirection(): 'ltr' | 'rtl' {
    return this.resolveDirection();
  }

  private resolveDirection(prefs: ReaderPrefs | null = this.prefs): 'ltr' | 'rtl' {
    const pref = prefs?.comicDirection ?? 'auto';
    if (pref === 'ltr' || pref === 'rtl') {
      return pref;
    }
    return this.manifest?.readingDirection === 'rtl' ? 'rtl' : 'ltr';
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
    const fit = this.prefs?.comicFit ?? 'screen';
    root.dataset['fit'] = fit;
    root.dataset['flow'] = this.prefs?.flow ?? 'paginated';
    root.dataset['dir'] = this.effectiveDirection;
  }

  private render(): void {
    if (!this.root) {
      return;
    }
    const generation = ++this.generation;
    this.applyFit(this.root);
    this.unbindScroll();
    this.pageImages.clear();
    this.root.replaceChildren();

    if (this.prefs?.flow === 'scrolled') {
      const scroller = document.createElement('div');
      scroller.className = 'comic-viewer__scroller';
      for (let index = 0; index < this.totalPages; index += 1) {
        const wrapper = document.createElement('div');
        wrapper.className = 'comic-viewer__scrolled-page';
        wrapper.dataset['page'] = String(index);
        const img = document.createElement('img');
        img.alt = this.deps.translate('reader.comic.pageAlt', { page: index + 1 });
        img.draggable = false;
        wrapper.append(img);
        scroller.append(wrapper);
        this.pageImages.set(index, img);
      }
      this.root.append(scroller);
      this.scrollContainer = scroller;
      this.bindScroll(scroller);
      void this.renderScrolledWindow(generation);
      this.goToPage(this.currentPage, false);
      return;
    }

    this.scrollContainer = null;
    const spread = document.createElement('div');
    spread.className = 'comic-viewer__spread';
    for (const index of this.visibleSpread()) {
      const img = document.createElement('img');
      img.className = 'comic-viewer__page';
      img.alt = this.deps.translate('reader.comic.pageAlt', { page: index + 1 });
      img.draggable = false;
      img.dataset['page'] = String(index);
      spread.append(img);
      this.pageImages.set(index, img);
    }
    this.root.append(spread);
    // Позицию сообщаем сразу при переключении страницы, не дожидаясь сети:
    // восстановление прогресса и кнопки навигации не должны зависеть от загрузки картинки.
    this.emitRelocate();
    void this.fillImages(this.visibleSpread(), generation);
  }

  private visibleSpread(): number[] {
    const count = this.prefs?.columns === 2 ? 2 : 1;
    const start = count === 2 ? Math.floor(this.currentPage / 2) * 2 : this.currentPage;
    const indices: number[] = [];
    for (let i = start; i < start + count && i < this.totalPages; i += 1) {
      indices.push(i);
    }
    if (count === 2 && this.effectiveDirection === 'rtl') {
      indices.reverse();
    }
    return indices;
  }

  private async fillImages(indices: number[], generation: number): Promise<void> {
    const cache = this.cache;
    if (!cache) {
      return;
    }
    await Promise.all(
      indices.map(async (index) => {
        const img = this.pageImages.get(index);
        if (!img) {
          return;
        }
        try {
          const url = await cache.get(index);
          if (generation === this.generation && this.pageImages.get(index) === img) {
            img.src = url;
            img.classList.add('is-loaded');
          }
        } catch {
          // Отмена при перелистывании/уничтожении — не ошибка отображения.
        }
      })
    );
  }

  private async renderScrolledWindow(generation: number): Promise<void> {
    if (!this.cache || !this.scrollContainer) {
      return;
    }
    const viewport = this.scrollContainer.getBoundingClientRect();
    const preloadBefore = viewport.height * 2;
    const preloadAfter = viewport.height * 3;
    const wanted: number[] = [];
    for (let index = 0; index < this.totalPages; index += 1) {
      const img = this.pageImages.get(index);
      const wrapper = img?.parentElement;
      if (!img || !wrapper) {
        continue;
      }
      const rect = wrapper.getBoundingClientRect();
      if (rect.bottom >= viewport.top - preloadBefore && rect.top <= viewport.bottom + preloadAfter) {
        wanted.push(index);
      } else if (img.src) {
        img.removeAttribute('src');
      }
    }
    await this.fillImages(wanted, generation);
  }

  private scheduleScrolledSync(): void {
    if (this.prefs?.flow !== 'scrolled' || typeof requestAnimationFrame !== 'function' || this.scrollFrame) {
      return;
    }
    this.scrollFrame = requestAnimationFrame(() => {
      this.scrollFrame = 0;
      const generation = this.generation;
      void this.renderScrolledWindow(generation).then(() => {
        if (generation === this.generation) {
          this.syncCurrentFromScroll();
        }
      });
    });
  }

  private syncCurrentFromScroll(): void {
    if (!this.scrollContainer || this.prefs?.flow !== 'scrolled') {
      return;
    }
    const viewport = this.scrollContainer.getBoundingClientRect();
    const centerY = viewport.top + viewport.height / 2;
    let best = 0;
    let bestDistance = Number.POSITIVE_INFINITY;
    for (const [index, img] of this.pageImages) {
      const rect = img.parentElement?.getBoundingClientRect();
      if (!rect) {
        continue;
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
    return this.scrollContainer?.clientHeight || 600;
  }

  private goToPage(page: number, userInitiated = true): void {
    if (!this.totalPages) {
      return;
    }
    const nextPage = Math.min(this.totalPages - 1, Math.max(0, Math.round(page)));
    const changed = nextPage !== this.currentPage;
    this.currentPage = nextPage;
    if (this.prefs?.flow === 'scrolled') {
      const wrapper = this.pageImages.get(nextPage)?.parentElement;
      if (wrapper && this.scrollContainer) {
        const top =
          wrapper.getBoundingClientRect().top -
          this.scrollContainer.getBoundingClientRect().top +
          this.scrollContainer.scrollTop;
        this.scrollContainer.scrollTo({ top, behavior: userInitiated && changed ? 'smooth' : 'auto' });
      }
      if (changed) {
        this.scheduleScrolledSync();
      }
      return;
    }
    if (!changed && this.root?.querySelector('.comic-viewer__spread')) {
      this.cache?.prefetch(nextPage);
      return;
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

  private bindInput(root: HTMLElement): void {
    root.addEventListener('click', this.onClick);
    root.addEventListener('wheel', this.onWheel, { passive: false });
    root.addEventListener('pointerdown', this.onPointerDown);
    root.addEventListener('pointerup', this.onPointerUp);
    root.addEventListener('pointercancel', this.onPointerCancel);
  }

  private unbindInput(): void {
    this.root?.removeEventListener('click', this.onClick);
    this.root?.removeEventListener('wheel', this.onWheel);
    this.root?.removeEventListener('pointerdown', this.onPointerDown);
    this.root?.removeEventListener('pointerup', this.onPointerUp);
    this.root?.removeEventListener('pointercancel', this.onPointerCancel);
  }

  private bindScroll(scroller: HTMLElement): void {
    scroller.addEventListener('scroll', this.onScroll, { passive: true });
  }

  private unbindScroll(): void {
    this.scrollContainer?.removeEventListener('scroll', this.onScroll);
  }

  private onScroll = (): void => {
    this.scheduleScrolledSync();
  };

  private onClick = (event: MouseEvent): void => {
    // Собственная обработка краёв: не всплываем до stage-обработчика Foliate.
    event.stopPropagation();
    if (this.suppressClick) {
      this.suppressClick = false;
      return;
    }
    if (!this.prefs?.clickTurn || !this.root) {
      return;
    }
    const rect = this.root.getBoundingClientRect();
    if (!rect.width) {
      return;
    }
    const x = (event.clientX - rect.left) / rect.width;
    if (x <= CLICK_ZONE_FRACTION) {
      this.goLeft();
    } else if (x >= 1 - CLICK_ZONE_FRACTION) {
      this.goRight();
    }
  };

  private onWheel = (event: WheelEvent): void => {
    if (event.ctrlKey || !this.prefs?.wheelTurn) {
      return;
    }
    if (this.prefs.flow === 'scrolled') {
      // В ленте колесо крутит нативный скролл-контейнер.
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    const now = Date.now();
    if (now < this.wheelCooldownUntil) {
      return;
    }
    this.wheelAccum += event.deltaMode === 1 ? event.deltaY * 16 : event.deltaY;
    if (Math.abs(this.wheelAccum) >= WHEEL_THRESHOLD) {
      if (this.wheelAccum > 0) {
        this.goRight();
      } else {
        this.goLeft();
      }
      this.wheelAccum = 0;
      this.wheelCooldownUntil = now + WHEEL_COOLDOWN_MS;
    }
  };

  private onPointerDown = (event: PointerEvent): void => {
    if (!this.prefs?.swipeTurn || !event.isPrimary) {
      return;
    }
    this.swipeStart = { x: event.clientX, y: event.clientY, time: Date.now() };
  };

  private onPointerUp = (event: PointerEvent): void => {
    const start = this.swipeStart;
    this.swipeStart = null;
    if (!start || !this.prefs?.swipeTurn) {
      return;
    }
    const dx = event.clientX - start.x;
    const dy = event.clientY - start.y;
    if (Date.now() - start.time > SWIPE_MAX_MS) {
      return;
    }
    if (Math.abs(dx) >= SWIPE_MIN_PX && Math.abs(dx) >= Math.abs(dy) * 1.5) {
      this.suppressClick = true;
      setTimeout(() => {
        this.suppressClick = false;
      }, 0);
      if (dx < 0) {
        this.goRight();
      } else {
        this.goLeft();
      }
    }
  };

  private onPointerCancel = (): void => {
    this.swipeStart = null;
  };
}
