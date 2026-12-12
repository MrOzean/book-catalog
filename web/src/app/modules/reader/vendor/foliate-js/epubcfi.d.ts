/**
 * Декларация типов для вендоренного epubcfi.js (апстрим типов не поставляет).
 * Описано только используемое Book Catalog подмножество; при обновлении
 * вендора сверить с epubcfi.js (см. VENDORED.md).
 */

/**
 * Сравнение двух CFI по порядку в книге: <0 — a раньше b, 0 — равны,
 * >0 — a позже b. На некорректных CFI может бросать — вызывающий ловит.
 */
export function compare(a: string, b: string): number

export interface CfiStep {
  index: number;
  offset?: number;
  id?: string;
}

/** Разобранные шаги CFI (сегменты через `!`; у диапазона — { parent, start, end }). */
export type CfiParts = CfiStep[][] | { parent?: CfiStep[][]; start: CfiStep[][]; end: CfiStep[][] };

export function parse(cfi: string): CfiParts

/** Восстанавливает DOM Range по частям CFI в документе секции. */
export function toRange(doc: Document, parts: CfiParts): Range

/** Строит CFI диапазона по DOM Range внутри документа секции. */
export function fromRange(range: Range): string
