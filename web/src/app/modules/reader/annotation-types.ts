import { DEFAULT_HIGHLIGHT_COLOR } from './reader-engine';

/** Палитра выделений (hex — данные аннотации и отрисовка в документе книги). */
export const HIGHLIGHT_COLORS = [DEFAULT_HIGHLIGHT_COLOR, '#7ed67e', '#6db3f2', '#f28bb6'];

/** Аннотация читалки: запись кэша, разобранная до CFI + позиция в книге. */
export interface ReaderAnnotationItem {
  id: string;
  kind: 'bookmark' | 'highlight' | 'note';
  cfi: string;
  color: string;
  excerpt: string;
  body: string;
  createdAt: string;
  /** Индекс раздела (spine) и общий прогресс книги в позиции аннотации (0..1). */
  sectionIndex: number | null;
  fraction: number | null;
}

/** Группа списка аннотаций по главе/разделу. */
export interface AnnotationGroup {
  key: string;
  title: string;
  /** Индекс раздела для строгого порядка групп (битый CFI — в конец). */
  sectionIndex: number | null;
  items: ReaderAnnotationItem[];
}
