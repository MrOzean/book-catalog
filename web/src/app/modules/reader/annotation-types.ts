import type { ReaderLocator } from '@app/services/reading/reader-locator';
import type { PopupAnchor } from './popup-layout';

/** Цвет выделения по умолчанию (аннотация без своего цвета). */
export const DEFAULT_HIGHLIGHT_COLOR = '#ffd54a';

/** Палитра выделений (hex — данные аннотации и отрисовка в документе книги). */
export const HIGHLIGHT_COLORS = [DEFAULT_HIGHLIGHT_COLOR, '#7ed67e', '#6db3f2', '#f28bb6'];

/** Аннотация читалки: запись кэша + вычисленная движком позиция в книге. */
export interface ReaderAnnotationItem {
  id: string;
  kind: 'bookmark' | 'highlight' | 'note';
  locator: ReaderLocator;
  color: string;
  excerpt: string;
  body: string;
  createdAt: string;
  /** Индекс раздела и общий прогресс книги в позиции аннотации (0..1). */
  sectionIndex: number | null;
  fraction: number | null;
}

/** Черновик выделения для popup'а: локатор + якорь в координатах stage-wrap. */
export interface ReaderSelectionDraft {
  locator: ReaderLocator;
  text: string;
  x: number;
  y: number;
  above: boolean;
  anchor?: PopupAnchor;
}

/** Popup существующей аннотации (клик по выделению в тексте). */
export interface ReaderAnnotationPeek {
  annotation: ReaderAnnotationItem;
  x: number;
  y: number;
  above: boolean;
  anchor?: PopupAnchor;
}

/** Черновик заметки в модалке: создание по выделению или правка. */
export interface ReaderNoteDraft {
  mode: 'create' | 'edit';
  locator?: ReaderLocator;
  excerpt?: string;
  annotationId?: string;
  text: string;
}

/** Группа списка аннотаций по главе/разделу. */
export interface AnnotationGroup {
  key: string;
  title: string;
  /** Индекс раздела для строгого порядка групп (битый локатор — в конец). */
  sectionIndex: number | null;
  items: ReaderAnnotationItem[];
}
