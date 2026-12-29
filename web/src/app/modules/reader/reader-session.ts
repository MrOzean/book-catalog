import { DestroyRef, Injectable, inject, signal } from '@angular/core';

import { DownloadManager } from '@app/services/books/download-manager.service';
import type { ReaderLocator } from '@app/services/reading/reader-locator';
import { ReaderStepTimeoutError, withReaderTimeout } from './reader-async';
import type {
  ReaderBookManifest,
  ReaderCapabilities,
  ReaderLocation,
  ReaderOpenCallbacks,
  ReaderSearchEngine,
  ReaderSectionInfo,
  ReaderTextAnnotationEngine
} from './reader-contract';
import { ReaderPrefsService, type ReaderPrefs } from './reader-prefs';
import { ReaderPreload } from './reader-preload';
import { ReaderProgressService } from './reader-progress';
import { ReaderSourceError, ReaderSourceService } from './reader-source';
import { ReaderOpenCancelledError } from './reader-contract';
import { ReaderViewerRegistry, UnsupportedReaderFormatError } from './reader-viewer.registry';

const ENGINE_TIMEOUT_MS = 60_000;

export type ReaderState = 'loading' | 'ready' | 'missing' | 'unsupported' | 'error' | 'offline';

export interface ReaderOpenRequest {
  fileId: string;
  format: string;
  publicationId: string;
}

const NO_CAPABILITIES: ReaderCapabilities = {
  history: false,
  seek: false,
  typography: false,
  textAnnotations: false,
  footnotes: false,
  search: false,
  comicLayout: false
};

/** Координатор открытой книги: source → viewer → restore, навигация и lifecycle. */
@Injectable()
export class ReaderSession {
  private readonly sources = inject(ReaderSourceService);
  private readonly registry = inject(ReaderViewerRegistry);
  private readonly progressService = inject(ReaderProgressService);
  private readonly prefs = inject(ReaderPrefsService);
  private readonly preload = inject(ReaderPreload);
  private readonly downloads = inject(DownloadManager);
  private readonly destroyRef = inject(DestroyRef);

  readonly state = signal<ReaderState>('loading');
  readonly title = signal('');
  readonly toc = signal<ReaderBookManifest['toc']>([]);
  readonly progress = signal(0);
  readonly positionLabel = signal('');
  readonly currentTocHref = signal('');
  readonly currentTocLabel = signal('');
  readonly currentLocator = signal<ReaderLocator | null>(null);
  readonly canGoBack = signal(false);
  readonly canGoForward = signal(false);
  readonly capabilities = signal<ReaderCapabilities>(NO_CAPABILITIES);
  readonly sectionMetas = signal<ReaderSectionInfo[]>([]);
  readonly nextIssueFileId = signal<string | null>(null);
  readonly nextIssueFormat = signal<string | null>(null);
  readonly previousIssueFileId = signal<string | null>(null);
  readonly previousIssueFormat = signal<string | null>(null);
  readonly zoom = signal(1);

  private viewer: import('./reader-contract').ReaderViewer | null = null;
  private abort: AbortController | null = null;
  private generation = 0;
  private host: HTMLElement | null = null;
  private request: ReaderOpenRequest | null = null;

  constructor() {
    this.destroyRef.onDestroy(() => {
      void this.progressService.flush();
      this.progressService.destroy();
      this.abort?.abort();
      this.generation += 1;
      this.viewer?.destroy();
      this.viewer = null;
      this.downloads.setCurrentFile(null);
    });
  }

  get fileId(): string {
    return this.request?.fileId ?? '';
  }

  get textAnnotations(): ReaderTextAnnotationEngine | undefined {
    return this.viewer?.textAnnotations;
  }

  get search(): ReaderSearchEngine | undefined {
    return this.viewer?.search;
  }

  zoomIn(): void {
    this.viewer?.zoom?.zoomIn();
  }

  zoomOut(): void {
    this.viewer?.zoom?.zoomOut();
  }

  resetZoom(): void {
    this.viewer?.zoom?.resetZoom();
  }

  /** Индекс текущего раздела книги (для области поиска «текущая глава»). */
  currentSectionIndex(): number | null {
    const locator = this.currentLocator();
    return locator ? this.viewer?.textAnnotations?.sectionIndexOf(locator) ?? null : null;
  }

  async open(host: HTMLElement, request: ReaderOpenRequest, callbacks: ReaderOpenCallbacks): Promise<void> {
    this.host = host;
    this.request = request;
    this.downloads.setCurrentFile(null);
    const generation = ++this.generation;
    this.abort?.abort();
    const abort = new AbortController();
    this.abort = abort;
    this.progressService.destroy();
    this.viewer?.destroy();
    this.viewer = null;
    this.capabilities.set(NO_CAPABILITIES);
    this.state.set('loading');
    this.progress.set(0);
    this.positionLabel.set('');
    this.canGoBack.set(false);
    this.canGoForward.set(false);
    this.sectionMetas.set([]);
    this.nextIssueFileId.set(null);
    this.nextIssueFormat.set(null);
    this.previousIssueFileId.set(null);
    this.previousIssueFormat.set(null);
    this.zoom.set(1);

    try {
      const source = await this.sources.load(request.fileId, request.format, request.publicationId, abort.signal);
      this.ensureCurrent(generation, abort.signal);
      const [viewer, saved] = await withReaderTimeout(
        Promise.all([
          this.registry.create(source.localFormat),
          this.progressService.restore(source.fileId, source.localFormat)
        ]),
        ENGINE_TIMEOUT_MS,
        'подготовка движка и позиции'
      );
      this.ensureCurrent(generation, abort.signal);
      this.viewer = viewer;
      this.capabilities.set(viewer.capabilities);
      const isCurrent = (): boolean => generation === this.generation && !abort.signal.aborted;
      const guarded: ReaderOpenCallbacks = {
        onRelocate: (location) => {
          if (isCurrent()) {
            this.onRelocate(location);
            callbacks.onRelocate(location);
          }
        },
        onLoad: callbacks.onLoad ? (doc) => isCurrent() && callbacks.onLoad?.(doc) : undefined,
        onRendererRelocate: callbacks.onRendererRelocate
          ? (detail) => isCurrent() && callbacks.onRendererRelocate?.(detail)
          : undefined,
        onFootnoteBeforeRender: callbacks.onFootnoteBeforeRender
          ? (view) => isCurrent() && callbacks.onFootnoteBeforeRender?.(view)
          : undefined,
        onFootnote: callbacks.onFootnote ? (detail) => isCurrent() && callbacks.onFootnote?.(detail) : undefined,
        navigateFootnotes: callbacks.navigateFootnotes,
        onHistoryChange: (canGoBack, canGoForward) => {
          if (isCurrent()) {
            this.canGoBack.set(canGoBack);
            this.canGoForward.set(canGoForward);
            callbacks.onHistoryChange?.(canGoBack, canGoForward);
          }
        },
        onAnnotationHit: callbacks.onAnnotationHit
          ? (hit) => isCurrent() && callbacks.onAnnotationHit?.(hit)
          : undefined,
        onNavigateFile: callbacks.onNavigateFile
          ? (fileId, publicationId) => isCurrent() && callbacks.onNavigateFile?.(fileId, publicationId)
          : undefined,
        onZoomChange: (zoom) => {
          if (isCurrent()) {
            this.zoom.set(zoom);
            callbacks.onZoomChange?.(zoom);
          }
        },
        onTocChange: (toc, sections) => {
          if (isCurrent()) {
            this.toc.set(toc);
            if (sections) {
              this.sectionMetas.set(sections);
            }
            callbacks.onTocChange?.(toc, sections);
          }
        }
      };
      const manifest = await withReaderTimeout(
        viewer.open(host, source, guarded, abort.signal),
        ENGINE_TIMEOUT_MS,
        'открытие книги'
      );
      this.ensureCurrent(generation, abort.signal);
      this.title.set(manifest.title);
      this.toc.set(manifest.toc);
      this.nextIssueFileId.set(manifest.nextIssueFileId ?? null);
      this.nextIssueFormat.set(manifest.nextIssueFormat ?? null);
      this.previousIssueFileId.set(manifest.previousIssueFileId ?? null);
      this.previousIssueFormat.set(manifest.previousIssueFormat ?? null);
      this.sectionMetas.set(viewer.textAnnotations?.sectionMetas() ?? []);
      viewer.setPreferences?.(this.prefs.prefs());
      await withReaderTimeout(viewer.init(saved?.locator ?? null), ENGINE_TIMEOUT_MS, 'показ первой страницы');
      this.ensureCurrent(generation, abort.signal);
      this.state.set('ready');
      this.sources.registerOpened(source, manifest.title);
      // Открытый файл не вытесняется и обновляет LRU; фоном подтягиваем
      // следующий том/выпуск по политике хранения.
      this.downloads.setCurrentFile(source.fileId);
      if (source.localFormat === 'cbz') {
        void this.preload.preloadNextComic(source.fileId);
      } else {
        void this.preload.preloadNextBook(source.publicationId);
      }
    } catch (error) {
      if (generation !== this.generation || error instanceof ReaderOpenCancelledError || abort.signal.aborted) {
        return;
      }
      console.error('reader: не удалось открыть книгу', error);
      abort.abort();
      this.viewer?.destroy();
      this.viewer = null;
      if (error instanceof ReaderSourceError) {
        this.state.set(error.state);
      } else if (error instanceof UnsupportedReaderFormatError) {
        this.state.set('unsupported');
      } else if (error instanceof ReaderStepTimeoutError) {
        this.state.set('error');
      } else {
        this.state.set('error');
      }
    }
  }

  async retry(callbacks: ReaderOpenCallbacks): Promise<void> {
    if (this.host && this.request) {
      await this.open(this.host, this.request, callbacks);
    }
  }

  setPreferences(prefs: ReaderPrefs): void {
    this.viewer?.setPreferences?.(prefs);
  }

  next(): void {
    this.viewer?.next();
  }

  prev(): void {
    this.viewer?.prev();
  }

  goLeft(): void {
    this.viewer?.goLeft();
  }

  goRight(): void {
    this.viewer?.goRight();
  }

  goTo(target: string): void {
    this.viewer?.goTo(target);
  }

  goToLocator(locator: ReaderLocator): void {
    this.viewer?.goToLocator?.(locator);
  }

  goToFraction(fraction: number): void {
    if (this.capabilities().seek) {
      this.viewer?.goToFraction(fraction);
    }
  }

  scrollBy(delta: number): void {
    this.viewer?.scrollBy?.(delta);
  }

  historyBack(): void {
    this.viewer?.historyBack();
  }

  historyForward(): void {
    this.viewer?.historyForward();
  }

  private onRelocate(location: ReaderLocation): void {
    const fraction = Number.isFinite(location.fraction) ? Math.min(1, Math.max(0, location.fraction)) : 0;
    this.progress.set(Math.round(fraction * 100));
    this.positionLabel.set(location.positionLabel ?? '');
    this.currentTocHref.set(location.tocHref);
    this.currentTocLabel.set(location.tocLabel);
    this.currentLocator.set(location.locator);
    this.progressService.record(location);
  }

  private ensureCurrent(generation: number, signal: AbortSignal): void {
    if (generation !== this.generation || signal.aborted) {
      throw new ReaderOpenCancelledError('открытие книги заменено новым запросом');
    }
  }
}
