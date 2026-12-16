/**
 * Декларация типов для вендоренного text-walker.js (апстрим типов не поставляет).
 * Описано только используемое Book Catalog подмножество API;
 * при обновлении вендора сверить с text-walker.js (см. VENDORED.md).
 */

export type TextRangeFactory = (
    startIndex: number,
    startOffset: number,
    endIndex: number,
    endOffset: number
) => Range

export function textWalker<T>(
    root: Document | Range | Node,
    func: (strs: string[], makeRange: TextRangeFactory) => Iterable<T>,
    filterFunc?: (node: Node) => number
): Generator<T>
