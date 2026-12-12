import { Injectable } from '@angular/core';

import type { ReaderFlow } from './reader-prefs';
import { cfiSectionFraction } from './cfi-progress';
import { Overlayer } from './vendor/foliate-js/overlayer.js';
import type {
  Book,
  DrawAnnotationDetail,
  Location,
  RendererRelocateDetail,
  ShowAnnotationDetail,
  TocItem,
  View
} from './vendor/foliate-js/view';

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

/** Цвет выделения по умолчанию (аннотация без своего цвета). */
export const DEFAULT_HIGHLIGHT_COLOR = '#ffd54a';

/** Сведения о разделе книги для навигатора аннотаций. */
export interface ReaderSectionInfo {
  index: number;
  total: number;
  /** Начало раздела в общем прогрессе книги (0..1). */
  fraction: number;
  /** Заголовок главы из оглавления (ближайший к разделу). */
  label: string;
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
export class ReaderEngine {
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

  /**
   * Создаёт <foliate-view> внутри host и открывает файл. После возврата
   * renderer существует: можно настраивать стили/режим до init().
   */
  async open(host: HTMLElement, file: File, callbacks: EngineCallbacks): Promise<Book> {
    this.destroy();
    this.sectionsCache = null;
    // Импорт регистрирует custom element <foliate-view> (side effect view.js).
    await import('./vendor/foliate-js/view.js');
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
    // одну секцию, при листании overlayer пересоздаётся).
    view.addEventListener('create-overlay', () => {
      for (const annotation of this.annotations) {
        void view.addAnnotation({ ...annotation });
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
    const { FootnoteHandler } = await import('./vendor/foliate-js/footnotes.js');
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

  destroy(): void {
    this.annotations = [];
    this.sectionsCache = null;
    this.sectionDocs.clear();
    this.view?.close();
    this.view?.remove();
    this.view = null;
  }
}
