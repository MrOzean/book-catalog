import { Injectable } from '@angular/core';

import type { ReaderFlow } from '../../reader-prefs';
import type {
  ReaderLocator
} from '@app/services/reading/reader-locator';
import { cfiFromLocator, toLocator } from '@app/services/reading/reader-locator';
import type {
  ReaderSearchEvent,
  ReaderSearchMatch,
  ReaderSearchRequest,
  ReaderSectionInfo
} from '../../reader-contract';
import { DEFAULT_HIGHLIGHT_COLOR } from '../../annotation-types';
import { cfiSectionFraction, rangeAtCharFraction } from './cfi-progress';
import { createDocumentMatcher } from './foliate-search';
import { Overlayer } from '../../vendor/foliate-js/overlayer.js';
import type {
  Book,
  DrawAnnotationDetail,
  Location,
  RendererRelocateDetail,
  ShowAnnotationDetail,
  TocItem,
  View
} from '../../vendor/foliate-js/view';

/**
 * Ключ поисковой подсветки в overlayer'е. Начинается с апстримного
 * SEARCH_PREFIX ('foliate-search:'), поэтому view.js не эмитит по нему
 * show-annotation и клик не открывает попап пользовательской аннотации.
 */
const SEARCH_OVERLAY_PREFIX = 'foliate-search:';

function lastPositiveIndex(sizes: number[]): number {
  for (let i = sizes.length - 1; i >= 0; i--) {
    if (sizes[i] > 0) {
      return i;
    }
  }
  return 0;
}

interface SearchOverlayerApi {
  add(
    key: string,
    range: Range,
    draw: (rects: DOMRect[], options?: Record<string, unknown>) => SVGElement,
    options?: Record<string, unknown>
  ): void;
  remove(key: string): void;
}

interface SearchRendererEntry {
  index: number;
  doc: Document;
  overlayer?: SearchOverlayerApi;
}

type SearchOverlayKind = 'match' | 'current';

interface SearchTextIndex {
  offsets: Map<Node, number>;
  total: number;
}

export type RelocateHandler = (location: Location) => void;

/** Событие загрузки секции: документ книги внутри iframe движка. */
export type LoadHandler = (doc: Document) => void;

/** Сырое relocate рендерера: причина и края прокрутки (auto-advance глав). */
export type RendererRelocateHandler = (detail: RendererRelocateDetail) => void;

/** Аннотация для движка: value — CFI; kind/color — прикладные поля отрисовки. */
export interface EngineAnnotation {
  value: string;
  kind: 'bookmark' | 'highlight' | 'note';
  color?: string;
}

/** Клик по нарисованной аннотации в тексте: value + диапазон в документе секции. */
export interface AnnotationHit {
  value: string;
  range: Range;
  doc: Document | null;
}

/** Сноска, готовая к показу: попап-вью с извлечённым фрагментом. */
export interface FootnoteDetail {
  /** Отдельный <foliate-view> с содержимым сноски — страница кладёт его в свой оверлей. */
  view: View;
  /** Исходный href ссылки — для кнопки «перейти к сноске». */
  href: string;
  /** Тип по EPUB-семантике (footnote/endnote/note/…), может быть null. */
  type: string | null;
  /** Скрытая цель (aside): кнопку «перейти» показывать не нужно. */
  hidden: boolean;
}

export interface EngineCallbacks {
  onRelocate: RelocateHandler;
  /** Загрузка секции книги: через него страница вешает ввод внутрь iframe. */
  onLoad?: LoadHandler;
  /** Сырое relocate пагинатора (reason, atStart/atEnd — патч book-catalog). */
  onRendererRelocate?: RendererRelocateHandler;
  /** Попап сноски создан: настроить стили/слушатели до показа. */
  onFootnoteBeforeRender?: (view: View) => void;
  /** Сноска отрендерена: показать попап. */
  onFootnote?: (detail: FootnoteDetail) => void;
  /** true — сноски открываются обычным переходом, попап не перехватывает. */
  navigateFootnotes?: () => boolean;
  /** История переходов изменилась (доступность «назад/вперёд»). */
  onHistoryChange?: (canGoBack: boolean, canGoForward: boolean) => void;
  /** Клик по выделению в тексте книги. */
  onAnnotationHit?: (hit: AnnotationHit) => void;
}

/**
 * Тонкая обёртка над вендоренным foliate-js: страница читалки не знает о
 * custom element и DOM-деталях движка, а в тестах заменяется моком.
 * Движок загружается динамическим импортом при первом открытии книги.
 */
@Injectable()
export class FoliateEngine {
  private view: View | null = null;
  /**
   * Реестр аннотаций движка: пагинатор держит одну секцию, поэтому при
   * каждом create-overlay аннотации перерисовываются (addAnnotation
   * идемпотентен — overlayer сначала снимает старую отрисовку value).
   */
  private annotations: EngineAnnotation[] = [];
  private sectionsCache: ReaderSectionInfo[] | null = null;
  /** Разобранные документы секций для расчёта точной доли аннотации внутри главы. */
  private readonly sectionDocs = new Map<number, Document>();
  /** Поисковые подсветки по разделам: CFI совпадений в порядке книги. */
  private readonly searchCfiBySection = new Map<number, string[]>();
  private activeSearchCfi: string | null = null;
  private activeSearchSection: number | null = null;

  /**
   * Создаёт <foliate-view> внутри host и открывает файл. После возврата
   * renderer существует: можно настраивать стили/режим до init().
   */
  async open(host: HTMLElement, file: File, callbacks: EngineCallbacks): Promise<Book> {
    this.destroy();
    this.sectionsCache = null;
    // Импорт регистрирует custom element <foliate-view> (side effect view.js).
    await import('../../vendor/foliate-js/view.js');
    const view = document.createElement('foliate-view') as View;
    view.style.display = 'block';
    view.style.width = '100%';
    view.style.height = '100%';
    view.addEventListener('relocate', (event) => {
      callbacks.onRelocate((event as CustomEvent<Location>).detail);
    });
    if (callbacks.onLoad) {
      const onLoad = callbacks.onLoad;
      view.addEventListener('load', (event) => {
        onLoad((event as CustomEvent<{ doc: Document }>).detail.doc);
      });
    }
    // Отрисовка аннотаций: выделения/заметки — заливка цветом; закладки
    // в тексте не рисуются (это позиция, а не диапазон).
    view.addEventListener('draw-annotation', (event) => {
      const { draw, annotation } = (event as CustomEvent<DrawAnnotationDetail>).detail;
      const own = annotation as unknown as EngineAnnotation;
      if (own.kind === 'bookmark') {
        return;
      }
      draw(Overlayer.highlight, { color: own.color || DEFAULT_HIGHLIGHT_COLOR });
    });
    // Секция дорендерилась — перерисовываем аннотации (пагинатор держит
    // одну секцию, при листании overlayer пересоздаётся) и поисковые
    // подсветки, накопленные для этой секции.
    view.addEventListener('create-overlay', (event) => {
      for (const annotation of this.annotations) {
        void view.addAnnotation({ ...annotation });
      }
      const detail = (event as CustomEvent<{ index?: number }>).detail;
      if (typeof detail?.index === 'number') {
        this.scheduleSearchSectionRender(detail.index);
      }
    });
    if (callbacks.onAnnotationHit) {
      const onAnnotationHit = callbacks.onAnnotationHit;
      view.addEventListener('show-annotation', (event) => {
        const detail = (event as CustomEvent<ShowAnnotationDetail>).detail;
        const doc = view.renderer.getContents().find((entry) => entry.index === detail.index)?.doc ?? null;
        onAnnotationHit({ value: detail.value, range: detail.range, doc });
      });
    }
    host.append(view);
    this.view = view;
    await view.open(file);
    if (callbacks.onRendererRelocate) {
      const onRendererRelocate = callbacks.onRendererRelocate;
      view.renderer.addEventListener('relocate', (event) => {
        onRendererRelocate((event as CustomEvent<RendererRelocateDetail>).detail);
      });
    }

    // Сноски: ссылка-сноска показывается попапом (footnotes.js) вместо
    // перехода в конец главы/книги; не распознанная — обычный переход.
    const { FootnoteHandler } = await import('../../vendor/foliate-js/footnotes.js');
    const footnoteHandler = new FootnoteHandler();
    footnoteHandler.addEventListener('before-render', (event) => {
      callbacks.onFootnoteBeforeRender?.((event as CustomEvent<{ view: View }>).detail.view);
    });
    footnoteHandler.addEventListener('render', (event) => {
      callbacks.onFootnote?.((event as CustomEvent<FootnoteDetail>).detail);
    });
    view.addEventListener('link', (event) => {
      // Режим «переходом»: сноска — обычная ссылка (назад — историей переходов).
      if (callbacks.navigateFootnotes?.()) {
        return;
      }
      const handled = footnoteHandler.handle(view.book, event as CustomEvent<{ a: Element; href: string }>);
      handled?.catch(() => void view.goTo((event as CustomEvent<{ href: string }>).detail.href));
    });

    if (callbacks.onHistoryChange) {
      const onHistoryChange = callbacks.onHistoryChange;
      view.history.addEventListener('index-change', () => {
        onHistoryChange(view.history.canGoBack, view.history.canGoForward);
      });
    }
    return view.book;
  }

  /** Показывает начальную позицию (сохранённую или первую страницу). */
  async init(lastLocation: string | null): Promise<void> {
    await this.view?.init({ lastLocation, showTextStart: false });
  }

  /** CSS документа книги (тема/типографика, см. book-styles.ts). */
  setStyles(css: string): void {
    this.view?.renderer?.setStyles(css);
  }

  /** Режим листания: постраничный или прокрутка. */
  setFlow(flow: ReaderFlow): void {
    this.view?.renderer?.setAttribute('flow', flow);
  }

  /** Страниц в развороте: атрибут max-column-count пагинатора. */
  setColumns(count: 1 | 2): void {
    this.view?.renderer?.setAttribute('max-column-count', String(count));
  }

  /** Отступ текста от краёв, px: атрибут margin пагинатора. */
  setMargin(px: number): void {
    this.view?.renderer?.setAttribute('margin', `${px}px`);
  }

  /** Максимальная ширина колонки текста, px: атрибут max-inline-size. */
  setMaxInlineSize(px: number): void {
    this.view?.renderer?.setAttribute('max-inline-size', `${px}px`);
  }

  next(distance?: number): void {
    void this.view?.next(distance);
  }

  prev(distance?: number): void {
    void this.view?.prev(distance);
  }

  /** «Влево/вправо» с учётом направления письма книги (RTL). */
  goLeft(): void {
    void this.view?.goLeft();
  }

  goRight(): void {
    void this.view?.goRight();
  }

  /**
   * Прокрутка контейнера движка на дельту px (колесо в режиме прокрутки;
   * кламп к реальным границам — патч paginator в book-catalog).
   * scrollBy пагинатора ждёт дельту по ГЛАВНОЙ оси письма: в горизонтальном
   * — первым аргументом, в вертикальном — вторым (`#vertical ? dy : dx`),
   * поэтому передаём дельту в оба.
   */
  scrollBy(delta: number): void {
    this.view?.renderer?.scrollBy(delta, delta);
  }

  goTo(href: string): void {
    void this.view?.goTo(href);
  }

  /** Назад/вперёд по истории переходов (ссылки, оглавление, сноски). */
  historyBack(): void {
    this.view?.history.back();
  }

  historyForward(): void {
    this.view?.history.forward();
  }

  goToFraction(fraction: number): void {
    void this.view?.goToFraction(fraction);
  }

  /**
   * Переход по доле текста книги (шкала fractionOfCFI: вес раздела + доля
   * символов текста раздела). Используется для восстановления позиции из
   * моста KOSync: в отличие от goToFraction пагинатора (доля скроллируемых
   * пикселей) находит точный текстовый символ через Range-якорь и ставит его
   * к началу экрана. Историю переходов не трогает.
   */
  async goToTextFraction(fraction: number): Promise<void> {
    const view = this.view;
    if (!view || !Number.isFinite(fraction)) {
      return;
    }
    const clamped = Math.min(1, Math.max(0, fraction));
    const { sizes, totalSize } = this.sectionWeights();
    let index = -1;
    let within = 0;
    let remaining = clamped * totalSize;
    for (let i = 0; i < sizes.length; i++) {
      const size = sizes[i];
      if (size <= 0) {
        continue;
      }
      index = i;
      if (remaining <= size || i === lastPositiveIndex(sizes)) {
        within = Math.min(1, Math.max(0, remaining / size));
        break;
      }
      remaining -= size;
    }
    if (index < 0) {
      await view.goToFraction(clamped);
      return;
    }

    const renderer = view.renderer as unknown as {
      goTo(target: { index: number; anchor: (doc: Document) => Range }): Promise<unknown>;
    };
    await renderer.goTo({ index, anchor: (doc: Document) => rangeAtCharFraction(doc, within) });
  }

  /** CFI текущей позиции чтения (null — книга ещё не открыта). */
  currentCFI(): string | null {
    return this.view?.lastLocation?.cfi ?? null;
  }

  /**
   * CFI диапазона в документе секции (выделение пользователя). null —
   * секция не найдена или диапазон не мапится в CFI.
   */
  cfiForRange(doc: Document, range: Range): string | null {
    const view = this.view;
    if (!view) {
      return null;
    }
    const entry = view.renderer.getContents().find((item) => item.doc === doc);
    if (!entry) {
      return null;
    }
    try {
      return view.getCFI(entry.index, range);
    } catch {
      return null;
    }
  }

  /** Индекс раздела (spine) по CFI аннотации; null — разобрать не удалось. */
  sectionIndexOf(cfi: string): number | null {
    const view = this.view;
    if (!view) {
      return null;
    }
    try {
      const index = view.resolveNavigation(cfi)?.index;
      return typeof index === 'number' && index >= 0 ? index : null;
    } catch {
      return null;
    }
  }

  /**
   * Метаданные разделов книги: номер, общий прогресс начала раздела и заголовок
   * из оглавления. Разделы без своего пункта наследуют ближайший предыдущий.
   */
  sectionMetas(): ReaderSectionInfo[] {
    if (this.sectionsCache) {
      return this.sectionsCache;
    }
    const book = this.view?.book;
    if (!book?.sections?.length) {
      return [];
    }
    const sections = book.sections;
    const total = sections.length;
    const { sizes, totalSize } = this.sectionWeights();
    const labels: string[] = sections.map(() => '');
    const walk = (items: TocItem[], parentLabel: string): void => {
      for (const item of items) {
        const label = item.label?.trim() || parentLabel;
        if (item.href) {
          try {
            const index = this.view?.resolveNavigation(item.href)?.index;
            if (typeof index === 'number' && index >= 0 && index < total && label) {
              labels[index] = label;
            }
          } catch {
            // Битая ссылка оглавления не должна мешать списку аннотаций.
          }
        }
        if (item.subitems?.length) {
          walk(item.subitems, label);
        }
      }
    };
    if (book.toc) {
      walk(book.toc, '');
    }
    let lastLabel = '';
    let sum = 0;
    this.sectionsCache = sections.map((_, index) => {
      const fraction = sum / totalSize;
      sum += sizes[index];
      if (labels[index]) {
        lastLabel = labels[index];
      }
      return { index, total, fraction, label: lastLabel };
    });
    return this.sectionsCache;
  }

  /**
   * Общий прогресс книги (0..1) в позиции аннотации по CFI: вес раздела +
   * доля текста раздела до начала диапазона. В постраничном режиме процента
   * начала главы недостаточно — первая глава иначе всегда показывала бы 0%.
   */
  async fractionOfCFI(cfi: string): Promise<number | null> {
    const view = this.view;
    if (!view) {
      return null;
    }
    try {
      const index = view.resolveNavigation(cfi)?.index;
      const section = typeof index === 'number' ? view.book.sections[index] : undefined;
      if (typeof index !== 'number' || !section) {
        return null;
      }
      let doc = this.sectionDocs.get(index);
      if (!doc && section.createDocument) {
        doc = await section.createDocument();
        this.sectionDocs.set(index, doc);
      }
      if (!doc) {
        return null;
      }
      const within = cfiSectionFraction(doc, cfi);
      if (within === null) {
        return null;
      }
      const { sizes, totalSize } = this.sectionWeights();
      const sizeBefore = sizes.slice(0, index).reduce((a, b) => a + b, 0);
      return (sizeBefore + within * sizes[index]) / totalSize;
    } catch {
      return null;
    }
  }

  private sectionWeights(): { sizes: number[]; totalSize: number } {
    const sections = this.view?.book?.sections ?? [];
    const sizes = sections.map((section) => (section.linear !== 'no' && (section.size ?? 0) > 0 ? section.size! : 0));
    return { sizes, totalSize: sizes.reduce((a, b) => a + b, 0) || 1 };
  }

  /** Добавляет/перерисовывает аннотацию (реестр переживает смену секций). */
  addAnnotation(annotation: EngineAnnotation): void {
    this.annotations = [...this.annotations.filter((item) => item.value !== annotation.value), annotation];
    void this.view?.addAnnotation({ ...annotation });
  }

  /** Снимает аннотацию с текста и из реестра. */
  removeAnnotation(value: string): void {
    this.annotations = this.annotations.filter((item) => item.value !== value);
    void this.view?.deleteAnnotation({ value });
  }

  /**
   * Поиск по книге: отдаёт прогресс по разделам и совпадения каждой главы
   * с локаторами. Отмена проверяется между разделами и между совпадениями.
   */
  async *search(request: ReaderSearchRequest, signal: AbortSignal): AsyncGenerator<ReaderSearchEvent> {
    const view = this.view;
    const sections = view?.book?.sections ?? [];
    if (!view || !sections.length) {
      yield { type: 'done' };
      return;
    }
    this.clearSearchHighlights();
    let matcher: ReturnType<typeof createDocumentMatcher>;
    try {
      matcher = createDocumentMatcher(request, request.locale);
    } catch (error) {
      throw error instanceof Error ? error : new Error('search-failed');
    }
    const labels = new Map(this.sectionMetas().map((meta) => [meta.index, meta.label]));
    const indices = request.sectionIndex != null
      ? [request.sectionIndex].filter((index) => index >= 0 && index < sections.length)
      : sections.map((_, index) => index);
    const searchable = indices.filter((index) => typeof sections[index]?.createDocument === 'function');
    const total = searchable.length;
    const { sizes, totalSize } = this.sectionWeights();
    const weightBefore: number[] = [];
    let weightAcc = 0;
    for (let index = 0; index < sections.length; index += 1) {
      weightBefore[index] = weightAcc;
      weightAcc += sizes[index];
    }
    let scanned = 0;
    for (const index of searchable) {
      if (signal.aborted) {
        return;
      }
      const section = sections[index];
      const createDocument = section?.createDocument;
      if (!createDocument) {
        scanned += 1;
        yield { type: 'progress', scanned, total };
        continue;
      }
      let doc: Document;
      try {
        doc = await createDocument.call(section);
      } catch {
        scanned += 1;
        yield { type: 'progress', scanned, total };
        continue;
      }
      if (signal.aborted) {
        return;
      }
      const items: ReaderSearchMatch[] = [];
      let textIndex: SearchTextIndex | null = null;
      for (const match of matcher(doc, signal)) {
        if (signal.aborted) {
          return;
        }
        let cfi: string;
        try {
          cfi = view.getCFI(index, match.range);
        } catch {
          continue;
        }
        if (!textIndex) {
          textIndex = this.buildTextIndex(doc);
        }
        const within = this.withinSectionFraction(doc, match.range, cfi, textIndex);
        const fraction = Math.min(
          1,
          Math.max(0, (weightBefore[index] + within * sizes[index]) / totalSize)
        );
        items.push({ locator: toLocator(cfi), sectionIndex: index, fraction, excerpt: match.excerpt });
      }
      scanned += 1;
      if (items.length) {
        const cfis = items
          .map((item) => cfiFromLocator(item.locator))
          .filter((cfi): cfi is string => !!cfi);
        this.searchCfiBySection.set(index, cfis);
        this.renderSearchSection(index);
        yield {
          type: 'matches',
          sectionIndex: index,
          label: labels.get(index) ?? '',
          items
        };
      }
      yield { type: 'progress', scanned, total };
    }
    yield { type: 'done' };
  }

  /** Делает совпадение текущим (контрастная подсветка), остальные остаются мягкими. */
  setActiveSearchMatch(locator: ReaderLocator | null): void {
    const cfi = locator ? cfiFromLocator(locator) : null;
    if (cfi === this.activeSearchCfi) {
      return;
    }
    const previousCfi = this.activeSearchCfi;
    const previousSection = this.activeSearchSection;
    if (previousCfi && previousSection !== null && this.isSearchMatch(previousSection, previousCfi)) {
      this.removeSearchOverlay(previousSection, previousCfi);
      this.addSearchOverlay(previousSection, previousCfi, 'match');
    } else if (previousCfi) {
      this.removeSearchOverlay(previousSection, previousCfi);
    }
    this.activeSearchCfi = cfi;
    this.activeSearchSection = cfi ? this.searchSectionOf(cfi) : null;
    if (cfi && this.activeSearchSection !== null) {
      this.removeSearchOverlay(this.activeSearchSection, cfi);
      this.addSearchOverlay(this.activeSearchSection, cfi, 'current');
    }
  }

  /** Снимает поисковые подсветки со всех отрисованных секций и очищает реестр. */
  clearSearchHighlights(): void {
    const view = this.view;
    if (view) {
      for (const [index, cfis] of this.searchCfiBySection) {
        const entry = this.searchOverlayerEntry(index);
        if (!entry) {
          continue;
        }
        for (const cfi of cfis) {
          entry.overlayer?.remove(this.searchOverlayKey(cfi));
        }
      }
      if (this.activeSearchCfi) {
        this.removeSearchOverlay(this.activeSearchSection, this.activeSearchCfi);
      }
    }
    this.searchCfiBySection.clear();
    this.activeSearchCfi = null;
    this.activeSearchSection = null;
  }

  /** Смещения текстовых узлов документа раздела (один проход на главу). */
  private buildTextIndex(doc: Document): SearchTextIndex {
    const offsets = new Map<Node, number>();
    let total = 0;
    const root = doc.documentElement;
    if (root) {
      const walker = doc.createTreeWalker(root, 4 /* NodeFilter.SHOW_TEXT */);
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        offsets.set(node, total);
        total += node.nodeValue?.length ?? 0;
      }
    }
    return { offsets, total };
  }

  /** Доля текста раздела до начала диапазона (та же шкала, что у fractionOfCFI). */
  private withinSectionFraction(
    doc: Document,
    range: Range,
    cfi: string,
    textIndex: SearchTextIndex
  ): number {
    const start = range.startContainer;
    const nodeOffset = textIndex.offsets.get(start);
    if (nodeOffset !== undefined && textIndex.total > 0) {
      return Math.min(1, Math.max(0, (nodeOffset + range.startOffset) / textIndex.total));
    }
    return cfiSectionFraction(doc, cfi) ?? 0;
  }

  private searchOverlayKey(cfi: string): string {
    return `${SEARCH_OVERLAY_PREFIX}${cfi}`;
  }

  private searchSectionOf(cfi: string): number | null {
    try {
      const index = this.view?.resolveNavigation(cfi)?.index;
      return typeof index === 'number' ? index : null;
    } catch {
      return null;
    }
  }

  private isSearchMatch(sectionIndex: number, cfi: string): boolean {
    return this.searchCfiBySection.get(sectionIndex)?.includes(cfi) ?? false;
  }

  private searchOverlayerEntry(index: number): SearchRendererEntry | null {
    const renderer = this.view?.renderer as unknown as
      | { getContents?: () => SearchRendererEntry[] }
      | undefined;
    const entry = renderer?.getContents?.().find((item) => item.index === index && item.overlayer);
    return entry ?? null;
  }

  private removeSearchOverlay(sectionIndex: number | null, cfi: string): void {
    if (sectionIndex === null) {
      return;
    }
    this.searchOverlayerEntry(sectionIndex)?.overlayer?.remove(this.searchOverlayKey(cfi));
  }

  private addSearchOverlay(sectionIndex: number, cfi: string, kind: SearchOverlayKind): void {
    const view = this.view;
    const entry = this.searchOverlayerEntry(sectionIndex);
    if (!view || !entry?.overlayer) {
      return;
    }
    try {
      const resolved = view.resolveCFI(cfi);
      if (!resolved) {
        return;
      }
      const range = resolved.anchor(entry.doc) as Range;
      // Range принадлежит iframe-документу (другой realm), поэтому проверяем
      // по наличию API, а не через instanceof Range.
      if (!range || typeof range.getClientRects !== 'function') {
        return;
      }
      entry.overlayer.add(this.searchOverlayKey(cfi), range, this.searchHighlightDraw(kind));
    } catch {
      // Битый CFI одной подсветки не должен ломать остальные.
    }
  }

  /**
   * Событие create-overlay приходит ДО attach overlayer'а в рендерер
   * (view.js отдаёт overlayer пагинатору только после возврата из
   * обработчика), поэтому подсветки этой секции дорисовываем микрозадачей.
   */
  private scheduleSearchSectionRender(index: number): void {
    const view = this.view;
    queueMicrotask(() => {
      if (this.view === view) {
        this.renderSearchSection(index);
      }
    });
  }

  private renderSearchSection(index: number): void {
    if (!this.searchCfiBySection.has(index)) {
      return;
    }
    const entry = this.searchOverlayerEntry(index);
    if (!entry?.overlayer) {
      return;
    }
    const cfis = this.searchCfiBySection.get(index) ?? [];
    for (const cfi of cfis) {
      entry.overlayer.remove(this.searchOverlayKey(cfi));
      this.addSearchOverlay(index, cfi, cfi === this.activeSearchCfi ? 'current' : 'match');
    }
  }

  private searchHighlightDraw(kind: SearchOverlayKind): (rects: DOMRect[]) => SVGElement {
    const style = kind === 'current'
      ? { color: '#ff8f00', opacity: '0.55' }
      : { color: '#ffc107', opacity: '0.32' };
    return (rects: DOMRect[]): SVGElement => {
      const fill = Overlayer.highlight(rects, { color: style.color });
      fill.style.opacity = style.opacity;
      if (kind !== 'current') {
        return fill;
      }
      // Текущее совпадение дополнительно обводим — отличается и на тёмной теме.
      const outline = Overlayer.outline(rects, { color: style.color, width: 2, radius: 2 });
      const wrap = document.createElementNS('http://www.w3.org/2000/svg', 'g');
      wrap.append(fill, outline);
      return wrap;
    };
  }

  destroy(): void {
    this.annotations = [];
    this.sectionsCache = null;
    this.sectionDocs.clear();
    this.searchCfiBySection.clear();
    this.activeSearchCfi = null;
    this.activeSearchSection = null;
    this.view?.close();
    this.view?.remove();
    this.view = null;
  }
}
