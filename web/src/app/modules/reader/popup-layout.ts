/** Якорь выделения в координатах stage-wrap (объединённый bbox диапазона). */
export interface PopupAnchor {
  x: number;
  y: number;
  bottom: number;
  width: number;
}

export interface PopupViewport {
  width: number;
  height: number;
  /** Высота overlay-шапки, перекрывающей верх stage-wrap (режим hidden). */
  topInset?: number;
}

/**
 * Позиция попапа аннотации: предпочтительно над выделением, иначе под ним;
 * если попап высокий и ни сверху, ни снизу целиком не помещается — прижимается
 * к более просторной стороне, но ВСЕГДА остаётся в видимой области вьюпорта.
 */
export function computePopupLayout(
  anchor: PopupAnchor,
  popup: { width: number; height: number },
  viewport: PopupViewport,
  gap = 8
): { left: number; top: number; below: boolean } {
  const inset = Math.max(0, viewport.topInset ?? 0);
  const minX = 8;
  const maxX = Math.max(minX, viewport.width - popup.width - 8);
  // Центрируем относительно начала выделения, а не середины длинного многострочного bbox.
  const left = Math.min(Math.max(anchor.x, minX), maxX);

  const minY = inset + 8;
  const maxY = Math.max(minY, viewport.height - popup.height - 8);
  const aboveTop = anchor.y - gap - popup.height;
  const belowTop = anchor.bottom + gap;

  if (aboveTop >= minY) {
    return { left, top: Math.min(aboveTop, maxY), below: false };
  }
  if (belowTop + popup.height <= viewport.height - 8) {
    return { left, top: belowTop, below: true };
  }
  const spaceAbove = Math.max(0, anchor.y - minY);
  const spaceBelow = Math.max(0, viewport.height - 8 - anchor.bottom);
  const below = spaceBelow > spaceAbove;
  const desired = below ? belowTop : aboveTop;
  return { left, top: Math.min(Math.max(desired, minY), maxY), below };
}
