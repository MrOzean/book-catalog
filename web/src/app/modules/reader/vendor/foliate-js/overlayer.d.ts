/**
 * Декларация типов для вендоренного overlayer.js (апстрим типов не поставляет).
 * Описано только используемое Book Catalog подмножество; при обновлении
 * вендора сверить с overlayer.js (см. VENDORED.md).
 */

export class Overlayer {
    /** Полупрозрачная заливка прямоугольников диапазона (цвет выделения). */
    static highlight(rects: DOMRect[], options?: { color?: string }): SVGGElement
    static underline(
        rects: DOMRect[],
        options?: { color?: string; width?: number; writingMode?: string }
    ): SVGGElement
    static outline(
        rects: DOMRect[],
        options?: { color?: string; width?: number; radius?: number }
    ): SVGGElement
}
