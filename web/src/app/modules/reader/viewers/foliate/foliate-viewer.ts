import { Injectable } from '@angular/core';

import { cfiFromLocator, fractionFromLocator, toLocator } from '@app/services/reading/reader-locator';
import { throwReaderIfAborted } from '../../reader-contract';
import type { ReaderLocator } from '@app/services/reading/reader-locator';
import { metadataText } from './book-metadata';
import { bookStyles } from './book-styles';
import type { ReaderPrefs } from '../../reader-prefs';
import type {
  ReaderBookManifest,
  ReaderCapabilities,
  ReaderFootnoteView,
  ReaderLocation,
  ReaderOpenCallbacks,
  ReaderSearchEngine,
  ReaderSource,
  ReaderTocItem,
  ReaderTextAnnotationEngine,
  ReaderViewer
} from '../../reader-contract';
import { compare as compareCfi } from '../../vendor/foliate-js/epubcfi.js';
import type { TocItem as FoliateTocItem } from '../../vendor/foliate-js/view';
import { FoliateEngine } from './foliate-engine';

function normalizeToc(items: readonly FoliateTocItem[]): ReaderTocItem[] {
  return items.map((item) => ({
    label: item.label,
    href: item.href,
    subitems: item.subitems?.length ? normalizeToc(item.subitems) : undefined
  }));
}

/** Адаптер FB2/EPUB: наружу отдаёт только форматно-нейтральный reader contract. */
@Injectable()
export class FoliateViewer implements ReaderViewer {
  constructor(private readonly engine: FoliateEngine = new FoliateEngine()) {}

  readonly capabilities: ReaderCapabilities = {
    history: true,
    seek: true,
    typography: true,
    textAnnotations: true,
    footnotes: true,
    search: true,
    comicLayout: false
  };

  readonly search: ReaderSearchEngine = {
    search: (request, signal) => this.engine.search(request, signal),
    setActiveMatch: (locator) => this.engine.setActiveSearchMatch(locator),
    clearHighlights: () => this.engine.clearSearchHighlights()
  };

  readonly textAnnotations: ReaderTextAnnotationEngine = {
    sectionMetas: () => this.engine.sectionMetas(),
    sectionIndexOf: (locator) => {
      const cfi = cfiFromLocator(locator);
      return cfi ? this.engine.sectionIndexOf(cfi) : null;
    },
    fractionOf: async (locator) => {
      const cfi = cfiFromLocator(locator);
      return cfi ? this.engine.fractionOfCFI(cfi) : null;
    },
    compare: (a, b) => {
      const left = cfiFromLocator(a);
      const right = cfiFromLocator(b);
      return left && right ? compareCfi(left, right) : 0;
    },
    locatorForRange: (doc, range) => {
      const cfi = this.engine.cfiForRange(doc, range);
      return cfi ? toLocator(cfi) : null;
    },
    addAnnotation: (annotation) => {
      const cfi = cfiFromLocator(annotation.locator);
      if (cfi) {
        this.engine.addAnnotation({ value: cfi, kind: annotation.kind, color: annotation.color });
      }
    },
    removeAnnotation: (locator) => {
      const cfi = cfiFromLocator(locator);
      if (cfi) {
        this.engine.removeAnnotation(cfi);
      }
    }
  };

  async open(
    host: HTMLElement,
    source: ReaderSource,
    callbacks: ReaderOpenCallbacks,
    signal: AbortSignal
  ): Promise<ReaderBookManifest> {
    throwReaderIfAborted(signal);
    const book = await this.engine.open(host, source.file, {
      onRelocate: (location) => {
        // paginator может прислать NaN на одноэкранной секции ((page-1)/(pages-2) = 0/0):
        // оператор ?? такое не ловит, а Math.round(NaN) показывал «NaN%» в хроме.
        const raw = location.fraction;
        const fraction =
          typeof raw === 'number' && Number.isFinite(raw) ? Math.min(1, Math.max(0, raw)) : 0;
        const normalized: ReaderLocation = {
          locator: location.cfi ? toLocator(location.cfi) : null,
          fraction,
          tocHref: location.tocItem?.href ?? '',
          tocLabel: location.tocItem?.label ?? ''
        };
        callbacks.onRelocate(normalized);
      },
      onLoad: callbacks.onLoad,
      onRendererRelocate: callbacks.onRendererRelocate,
      onFootnoteBeforeRender: (view) => callbacks.onFootnoteBeforeRender?.(view as unknown as ReaderFootnoteView),
      onFootnote: (detail) =>
        callbacks.onFootnote?.({
          view: detail.view as unknown as ReaderFootnoteView,
          href: detail.href,
          hidden: detail.hidden
        }),
      navigateFootnotes: callbacks.navigateFootnotes,
      onHistoryChange: callbacks.onHistoryChange,
      onAnnotationHit: (hit) =>
        callbacks.onAnnotationHit?.({
          locator: toLocator(hit.value),
          range: hit.range,
          doc: hit.doc
        })
    });
    throwReaderIfAborted(signal);
    return {
      title: metadataText(book.metadata?.title),
      toc: normalizeToc(book.toc ?? [])
    };
  }

  async init(initial: ReaderLocator | null): Promise<void> {
    const cfi = cfiFromLocator(initial);
    const fraction = fractionFromLocator(initial);
    if (!cfi && fraction !== null) {
      // Локатор по доле текста (мост KOSync): открываем движок и переходим
      // на точный текстовый символ с этой долей, а не на пиксель скролла.
      await this.engine.init(null);
      await this.engine.goToTextFraction(fraction);
      return;
    }
    await this.engine.init(cfi);
  }

  setPreferences(prefs: ReaderPrefs): void {
    this.engine.setStyles(bookStyles(prefs));
    this.engine.setFlow(prefs.flow);
    this.engine.setColumns(prefs.columns);
    this.engine.setMargin(prefs.margin);
    this.engine.setMaxInlineSize(prefs.maxInlineSize);
  }

  next(distance?: number): void {
    this.engine.next(distance);
  }

  prev(distance?: number): void {
    this.engine.prev(distance);
  }

  goLeft(): void {
    this.engine.goLeft();
  }

  goRight(): void {
    this.engine.goRight();
  }

  scrollBy(delta: number): void {
    this.engine.scrollBy(delta);
  }

  goTo(target: string): void {
    this.engine.goTo(target);
  }

  goToLocator(locator: ReaderLocator): void {
    const cfi = cfiFromLocator(locator);
    if (cfi) {
      this.engine.goTo(cfi);
      return;
    }
    const fraction = fractionFromLocator(locator);
    if (fraction !== null) {
      void this.engine.goToTextFraction(fraction);
    }
  }

  goToFraction(fraction: number): void {
    this.engine.goToFraction(fraction);
  }

  historyBack(): void {
    this.engine.historyBack();
  }

  historyForward(): void {
    this.engine.historyForward();
  }

  destroy(): void {
    this.engine.destroy();
  }
}
