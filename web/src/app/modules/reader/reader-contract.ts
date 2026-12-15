import type { ReaderPrefs } from './reader-prefs';
import type { ReaderLocator } from '@app/services/reading/reader-locator';

/** Возможности движка, доступные общей оболочке читалки. */
export interface ReaderCapabilities {
  history: boolean;
  seek: boolean;
  typography: boolean;
  textAnnotations: boolean;
  footnotes: boolean;
}

/** Пункт оглавления. href — непрозрачная цель навигации конкретного движка. */
export interface ReaderTocItem {
  label?: string;
  href?: string;
  subitems?: ReaderTocItem[];
}

/** Краткие сведения об открытой книге без типов конкретного движка. */
export interface ReaderBookManifest {
  title: string;
  toc: ReaderTocItem[];
}

/** Текущая позиция в книге. */
export interface ReaderLocation {
  locator: ReaderLocator | null;
  fraction: number;
  tocHref: string;
  tocLabel: string;
}

/** Края прокрутки текущего фрагмента (использует scrolled-ввод Foliate). */
export interface ReaderRendererRelocateDetail {
  atStart?: boolean;
  atEnd?: boolean;
}

/** Источник, переданный движку после OPFS/network-загрузки. */
export interface ReaderSource {
  fileId: string;
  publicationId: string;
  sourceFormat: string;
  localFormat: string;
  blob: Blob;
  file: File;
}

/** Клик по нарисованной аннотации в документе движка. */
export interface ReaderAnnotationHit {
  locator: ReaderLocator;
  range: Range;
  doc: Document | null;
}

/** Минимальный интерфейс popup-view сноски, не привязанный к <foliate-view>. */
export interface ReaderFootnoteView extends HTMLElement {
  renderer: {
    setStyles(css: string): void;
    setAttribute(name: string, value: string): void;
  };
  close?: () => void;
}

export interface ReaderFootnoteDetail {
  view: ReaderFootnoteView;
  href: string;
  hidden: boolean;
}

/** Колбэки открытия. Форматные движки используют только поддерживаемую часть. */
export interface ReaderOpenCallbacks {
  onRelocate: (location: ReaderLocation) => void;
  onLoad?: (doc: Document) => void;
  onRendererRelocate?: (detail: ReaderRendererRelocateDetail) => void;
  onFootnoteBeforeRender?: (view: ReaderFootnoteView) => void;
  onFootnote?: (detail: ReaderFootnoteDetail) => void;
  navigateFootnotes?: () => boolean;
  onHistoryChange?: (canGoBack: boolean, canGoForward: boolean) => void;
  onAnnotationHit?: (hit: ReaderAnnotationHit) => void;
}

/** Аннотация, переданная в renderer движка. */
export interface ReaderEngineAnnotation {
  locator: ReaderLocator;
  kind: 'bookmark' | 'highlight' | 'note';
  color?: string;
}

/** Сведения о разделе для навигатора аннотаций. */
export interface ReaderSectionInfo {
  index: number;
  total: number;
  fraction: number;
  label: string;
}

/** Дополнительный capability-интерфейс текстовых аннотаций. */
export interface ReaderTextAnnotationEngine {
  sectionMetas(): ReaderSectionInfo[];
  sectionIndexOf(locator: ReaderLocator): number | null;
  fractionOf(locator: ReaderLocator): Promise<number | null>;
  compare(a: ReaderLocator, b: ReaderLocator): number;
  locatorForRange(doc: Document, range: Range): ReaderLocator | null;
  addAnnotation(annotation: ReaderEngineAnnotation): void;
  removeAnnotation(locator: ReaderLocator): void;
}

/** Узкий общий контракт viewer'а. Специфика форматов — в capability-интерфейсах. */
export interface ReaderViewer {
  readonly capabilities: ReaderCapabilities;
  readonly textAnnotations?: ReaderTextAnnotationEngine;

  open(
    host: HTMLElement,
    source: ReaderSource,
    callbacks: ReaderOpenCallbacks,
    signal: AbortSignal
  ): Promise<ReaderBookManifest>;
  init(initial: ReaderLocator | null): Promise<void>;
  destroy(): void;

  next(distance?: number): void;
  prev(distance?: number): void;
  goLeft(): void;
  goRight(): void;
  goTo(target: string): void;
  goToLocator?(locator: ReaderLocator): void;
  goToFraction(fraction: number): void;
  historyBack(): void;
  historyForward(): void;

  setPreferences?(prefs: ReaderPrefs): void;
  scrollBy?(delta: number): void;
}

/** Отмена устаревшего открытия книги (retry или уход со страницы). */
export class ReaderOpenCancelledError extends Error {}

export function throwReaderIfAborted(signal: AbortSignal): void {
  if (signal.aborted) {
    throw new ReaderOpenCancelledError('открытие книги отменено');
  }
}

/** Стабильный ключ для сравнения локаторов без знания их формата. */
export function readerLocatorKey(locator: ReaderLocator): string {
  return JSON.stringify(locator);
}
