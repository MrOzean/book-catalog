import * as CFI from '../../vendor/foliate-js/epubcfi.js';

/**
 * Доля текста секции (0..1) до начала диапазона CFI. Шаг `/6/N` (spine)
 * срезаем, как в view.js resolveCFI: внутри документа секции его нет, иначе
 * toRange возвращает #document и setEnd(#document, 1) даёт 100% для всего.
 */
export function cfiSectionFraction(doc: Document, cfi: string): number | null {
  try {
    const parts = CFI.parse(cfi);
    const head = Array.isArray(parts) ? parts : (parts.parent ?? parts.start);
    if (head.length > 1) {
      head.shift();
    }
    const range = CFI.toRange(doc, parts);
    const { startContainer, startOffset } = range;
    const root = doc.documentElement;
    const total = root?.textContent?.length ?? 0;
    if (!root || !total || !startContainer || startContainer.nodeType === Node.DOCUMENT_NODE) {
      return null;
    }
    const before = doc.createRange();
    before.selectNodeContents(root);
    before.setEnd(startContainer, startOffset);
    return Math.min(1, Math.max(0, before.toString().length / total));
  } catch {
    return null;
  }
}
