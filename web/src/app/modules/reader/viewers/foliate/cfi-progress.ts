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

/**
 * Обратная функция к текстовой доле раздела (cfiSectionFraction): строит
 * пустой диапазон на текстовом символе с долей `within` (0..1) от длины
 * текста всего раздела. Range `toString()` и `textContent` суммируют сырые
 * данные текстовых узлов без добавления разделителей между абзацами, поэтому
 * шкала обратной доли совпадает с cfiSectionFraction точно, без сдвига на
 * высоту экрана (который даёт навигация goToFraction по скроллу).
 */
export function rangeAtCharFraction(doc: Document, within: number): Range {
  const root = doc.documentElement;
  const range = doc.createRange();
  const clamped = Number.isFinite(within) ? Math.min(1, Math.max(0, within)) : 0;
  const total = root?.textContent?.length ?? 0;
  if (!root || total <= 0) {
    if (root) {
      range.selectNodeContents(root);
      range.collapse(clamped < 1);
    }
    return range;
  }

  const target = clamped * total;
  const walker = doc.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  let seen = 0;
  let lastNode: Node | null = null;
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const text = node.textContent ?? '';
    if (!text.length) {
      continue;
    }
    lastNode = node;
    if (seen + text.length >= target) {
      const offset = Math.min(text.length, Math.max(0, Math.floor(target - seen)));
      range.setStart(node, offset);
      range.collapse(true);
      return range;
    }
    seen += text.length;
  }

  if (lastNode) {
    range.setStart(lastNode, (lastNode.textContent ?? '').length);
  } else {
    range.selectNodeContents(root);
    range.collapse(false);
  }
  range.collapse(true);
  return range;
}
