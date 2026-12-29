import type { ReaderPrefs } from './reader-prefs';
import type { ReaderLocator } from '@app/services/reading/reader-locator';
import type { catalog_ComicManifest } from '@app/api/generated/models/catalog_ComicManifest';

/** Возможности движка, доступные общей оболочке читалки. */
export interface ReaderCapabilities {
  history: boolean;
  seek: boolean;
  typography: boolean;
  textAnnotations: boolean;
  footnotes: boolean;
  search: boolean;
  /** Постраничный движок комиксов: настройки разворота, направления и fit. */
  comicLayout: boolean;
  /** Движок PDF-страниц: свои fit/flow/обрезка полей, постраничный локатор. */
  pdfLayout?: boolean;
  /** Масштабирование страниц и панорамирование зажатой мышью/тачем. */
  zoom?: boolean;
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
  /** Предыдущий выпуск серии комиксов. */
  previousIssueFileId?: string;
  previousIssueFormat?: string;
  /** Следующий выпуск серии комиксов (для кнопки продолжения на последней странице). */
  nextIssueFileId?: string;
  nextIssueFormat?: string;
}

/** Текущая позиция в книге. */
export interface ReaderLocation {
  locator: ReaderLocator | null;
  fraction: number;
  tocHref: string;
  tocLabel: string;
  /** Подпись позиции в хроме (для PDF — «Стр. 12 / 340» и печатный номер). */
  positionLabel?: string;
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
  /** Комикс без локального OPFS-файла: страницы подгружаются с сервера по одной. */
  remote?: boolean;
  /** Уже загруженный серверный манифест удалённого комикса. */
  comicManifest?: catalog_ComicManifest;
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
  /** Переход к соседнему выпуску серии комиксов. */
  onNavigateFile?: (fileId: string, publicationId?: string) => void;
  /** Изменение масштаба страницы комикса (1 — вписывание). */
  onZoomChange?: (zoom: number) => void;
  /** Отложенное построение оглавления после открытия (например, по заголовкам PDF). */
  onTocChange?: (toc: ReaderTocItem[], sections?: ReaderSectionInfo[]) => void;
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

export type ReaderSearchMode = 'text' | 'regex';
export type ReaderSearchScope = 'book' | 'section';

/** Настройки поиска, общие для UI и движка (сериализуемы для будущего API). */
export interface ReaderSearchSettings {
  mode: ReaderSearchMode;
  scope: ReaderSearchScope;
  matchCase: boolean;
  matchWholeWords: boolean;
  matchDiacritics: boolean;
}

/** Запрос поиска по открытой книге. sectionIndex задаёт область «текущая глава». */
export interface ReaderSearchRequest extends ReaderSearchSettings {
  query: string;
  sectionIndex?: number | null;
  locale?: string;
}

/** Контекст совпадения: фрагменты до/совпадение/после (пробелы схлопнуты). */
export interface ReaderSearchExcerpt {
  pre: string;
  match: string;
  post: string;
}

/** Найденное совпадение: локатор, прогресс книги и сниппет для списка. */
export interface ReaderSearchMatch {
  locator: ReaderLocator;
  sectionIndex: number;
  /** Доля книги до начала совпадения (0..1) — в UI показывается процентом. */
  fraction: number;
  excerpt: ReaderSearchExcerpt;
}

export interface ReaderSearchMatchesEvent {
  type: 'matches';
  sectionIndex: number;
  label: string;
  items: ReaderSearchMatch[];
}

export interface ReaderSearchProgressEvent {
  type: 'progress';
  scanned: number;
  total: number;
}

export type ReaderSearchEvent =
  | ReaderSearchMatchesEvent
  | ReaderSearchProgressEvent
  | { type: 'done' };

export type ReaderSearchErrorCode = 'invalid-regex' | 'search-failed';

/** Ошибка поиска с машинным кодом для локализации в UI. */
export class ReaderSearchError extends Error {
  constructor(readonly code: ReaderSearchErrorCode) {
    super(code);
    this.name = 'ReaderSearchError';
  }
}

/**
 * Capability поиска по книге. Сейчас реализуется клиентским адаптером
 * foliate; сериализуемые запрос/результаты позволяют позже подставить
 * серверный провайдер (см. ARCHITECTURE.md §16.5).
 */
export interface ReaderSearchEngine {
  search(request: ReaderSearchRequest, signal: AbortSignal): AsyncIterable<ReaderSearchEvent>;
  /** Подсветить одно совпадение как текущее (null — снять выделение текущего). */
  setActiveMatch(locator: ReaderLocator | null): void;
  /** Снять все поисковые подсветки с текста книги. */
  clearHighlights(): void;
}

/** Масштабирование страниц (комиксы/манга). */
export interface ReaderZoomEngine {
  zoomIn(): void;
  zoomOut(): void;
  resetZoom(): void;
}

/** Узкий общий контракт viewer'а. Специфика форматов — в capability-интерфейсах. */
export interface ReaderViewer {
  readonly capabilities: ReaderCapabilities;
  readonly textAnnotations?: ReaderTextAnnotationEngine;
  readonly search?: ReaderSearchEngine;
  readonly zoom?: ReaderZoomEngine;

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
