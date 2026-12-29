// Узкие интерфейсы PDF.js и ленивый загрузчик движка. Вся работа с реальным
// pdfjs-dist изолирована здесь: PdfViewer, оглавление, текст и кроп зависят
// только от этих типов и в jsdom-тестах работают на подставных моках без worker.

export interface PdfViewportLike {
  width: number;
  height: number;
  /** Матрица преобразования PDF user space → CSS-пиксели viewport (6 чисел). */
  transform: number[];
}

export interface PdfTextItemLike {
  str?: unknown;
  /** [scaleX, skewY, skewX, scaleY, x, y] в PDF user space. */
  transform?: number[];
  width?: number;
  height?: number;
  hasEOL?: boolean;
  fontName?: string;
}

export interface PdfTextContentLike {
  items: PdfTextItemLike[];
}

export interface PdfRenderTaskLike {
  promise: Promise<unknown>;
  cancel(): void;
}

export interface PdfAnnotationLike {
  subtype?: string;
  rect?: number[];
  dest?: unknown;
  url?: string;
}

export interface PdfPageLike {
  pageNumber: number;
  rotate?: number;
  getViewport(params: { scale: number; rotation?: number }): PdfViewportLike;
  render(params: {
    canvas: HTMLCanvasElement;
    viewport: PdfViewportLike;
  }): PdfRenderTaskLike;
  getTextContent(): Promise<PdfTextContentLike>;
  getAnnotations?(): Promise<PdfAnnotationLike[]>;
  cleanup?(): void;
}

export interface PdfOutlineNodeLike {
  title?: string;
  dest?: unknown;
  items?: PdfOutlineNodeLike[];
}

export interface PdfDocumentLike {
  numPages: number;
  getPage(pageNumber: number): Promise<PdfPageLike>;
  getOutline(): Promise<PdfOutlineNodeLike[] | null>;
  getPageLabels(): Promise<string[] | null>;
  getDestination(id: string): Promise<unknown[] | null>;
  getPageIndex(ref: unknown): Promise<number>;
  getMetadata(): Promise<{ info?: Record<string, unknown> | null }>;
  destroy(): Promise<void> | void;
}

export interface PdfDocumentLoadingTaskLike {
  promise: Promise<PdfDocumentLike>;
  destroy(): Promise<void> | void;
}

export interface PdfEngineApi {
  getDocument(params: Record<string, unknown>): PdfDocumentLoadingTaskLike;
}

import { ensurePdfRuntimePolyfills } from './pdf-polyfills';

/** Публичные ассеты pdfjs: копируются сборкой из node_modules в /assets/pdfjs/. */
export const PDFJS_ASSETS_BASE = '/assets/pdfjs';
/**
 * Наш модульный загрузчик worker'а (worker-loader.mjs): ставит polyfills ES2025
 * внутри worker-глобальной области и уже потом подгружает pdf.worker.min.mjs.
 */
export const PDFJS_WORKER_SRC = `${PDFJS_ASSETS_BASE}/worker-loader.mjs`;

let enginePromise: Promise<PdfEngineApi> | null = null;

/** Лениво загружает pdfjs-dist в отдельном чанке (не в initial-бандле shell). */
export function loadPdfEngine(): Promise<PdfEngineApi> {
  // Polyfills ставятся ДО dynamic import pdfjs и до вызова getDocument.
  ensurePdfRuntimePolyfills();
  if (!enginePromise) {
    enginePromise = import('pdfjs-dist').then((pdfjs) => {
      const GlobalWorkerOptions = (pdfjs as unknown as { GlobalWorkerOptions: { workerSrc: string } })
        .GlobalWorkerOptions;
      if (GlobalWorkerOptions) {
        // Безусловно: дефолт или чужой путь не должен обходить наш polyfill-wrapper.
        GlobalWorkerOptions.workerSrc = PDFJS_WORKER_SRC;
      }
      return {
        getDocument: (params: Record<string, unknown>) =>
          pdfjs.getDocument(params) as unknown as PdfDocumentLoadingTaskLike
      };
    });
    enginePromise.catch(() => {
      // Сбой загрузки чанка не должен навсегда кэшировать reject на всю сессию.
      enginePromise = null;
    });
  }
  return enginePromise;
}

/** Создаёт loadingTask для локального PDF (онлайн OPFS-кэш или Blob из сети). */
export async function openPdfLoadingTask(
  data: Uint8Array,
  api?: PdfEngineApi
): Promise<PdfDocumentLoadingTaskLike> {
  ensurePdfRuntimePolyfills();
  const engine = api ?? (await loadPdfEngine());
  return engine.getDocument({
    data,
    cMapUrl: `${PDFJS_ASSETS_BASE}/cmaps/`,
    cMapPacked: true,
    standardFontDataUrl: `${PDFJS_ASSETS_BASE}/standard_fonts/`,
    wasmUrl: `${PDFJS_ASSETS_BASE}/wasm/`,
    // Не даём PDF использовать eval в JS/шрифтах и снижаем риски CSP/XSS.
    isEvalSupported: false,
    enableScripting: false
  });
}
