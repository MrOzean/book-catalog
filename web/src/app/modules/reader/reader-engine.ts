import { Injectable } from '@angular/core';

import type { ReaderFlow } from './reader-prefs';
import type { Book, Location, RendererRelocateDetail, View } from './vendor/foliate-js/view';

export type RelocateHandler = (location: Location) => void;

/** Событие загрузки секции: документ книги внутри iframe движка. */
export type LoadHandler = (doc: Document) => void;

/** Сырое relocate рендерера: причина и края прокрутки (auto-advance глав). */
export type RendererRelocateHandler = (detail: RendererRelocateDetail) => void;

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
   * Создаёт <foliate-view> внутри host и открывает файл. После возврата
   * renderer существует: можно настраивать стили/режим до init().
   */
  async open(host: HTMLElement, file: File, callbacks: EngineCallbacks): Promise<Book> {
    this.destroy();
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

  destroy(): void {
    this.view?.close();
    this.view?.remove();
    this.view = null;
  }
}
