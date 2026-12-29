/** Нормализованные (0..1) границы содержимого страницы без белых полей. */
export interface PdfNormalizedBounds {
  x0: number;
  y0: number;
  x1: number;
  y1: number;
}

export const FULL_PAGE_BOUNDS: PdfNormalizedBounds = { x0: 0, y0: 0, x1: 1, y1: 1 };

export interface PdfCropOptions {
  /** Белый порог яркости канала (0..255, по умолчанию 242). */
  whiteThreshold?: number;
  /** Альфа ниже которой пиксель считается прозрачным фоном (по умолчанию 32). */
  minAlpha?: number;
  /** Доля поля отступа вокруг найденного контента (по умолчанию 0.012). */
  padRatio?: number;
}

/**
 * Ищет рамку содержимого страницы по пикселям уменьшенного рендера.
 * Колонка/строка считается содержащей текст/графику только при пороге плотности
 * (защита от одиночных точек пыли скана и спеклов по краям). Почти пустые
 * страницы (рамка < 20% площади) возвращают полные границы, чтобы кроп не
 * раздувал одиночный номер страницы на полколонки.
 */
export function computeContentBounds(
  pixels: Uint8ClampedArray,
  width: number,
  height: number,
  options: PdfCropOptions = {}
): PdfNormalizedBounds {
  if (width <= 0 || height <= 0 || pixels.length < width * height * 4) {
    return { ...FULL_PAGE_BOUNDS };
  }
  const white = options.whiteThreshold ?? 242;
  const minAlpha = options.minAlpha ?? 32;
  const pad = options.padRatio ?? 0.012;

  const colHits = new Int32Array(width);
  const rowHits = new Int32Array(height);
  for (let y = 0; y < height; y += 1) {
    const rowOffset = y * width * 4;
    for (let x = 0; x < width; x += 1) {
      const idx = rowOffset + x * 4;
      const alpha = pixels[idx + 3];
      const isInk =
        alpha >= minAlpha &&
        (pixels[idx] < white || pixels[idx + 1] < white || pixels[idx + 2] < white);
      if (isInk) {
        colHits[x] += 1;
        rowHits[y] += 1;
      }
    }
  }

  const minColHits = Math.max(2, Math.floor(height * 0.0015));
  const minRowHits = Math.max(2, Math.floor(width * 0.0015));
  let firstCol = -1;
  let lastCol = -1;
  for (let x = 0; x < width; x += 1) {
    if (colHits[x] >= minColHits) {
      if (firstCol < 0) {
        firstCol = x;
      }
      lastCol = x;
    }
  }
  let firstRow = -1;
  let lastRow = -1;
  for (let y = 0; y < height; y += 1) {
    if (rowHits[y] >= minRowHits) {
      if (firstRow < 0) {
        firstRow = y;
      }
      lastRow = y;
    }
  }
  if (firstCol < 0 || firstRow < 0) {
    return { ...FULL_PAGE_BOUNDS };
  }

  const x0 = Math.max(0, firstCol / width - pad);
  const x1 = Math.min(1, (lastCol + 1) / width + pad);
  const y0 = Math.max(0, firstRow / height - pad);
  const y1 = Math.min(1, (lastRow + 1) / height + pad);
  const cw = x1 - x0;
  const ch = y1 - y0;
  // Защищаемся от раздувания одиночного пятна/номера страницы (крошечные рамки),
  // но НЕ отклоняем широкие короткие текстовые блоки и узкие длинные колонки:
  // хотя бы одна ось должна покрывать ≥25% листа, вторая — быть не микроскопической.
  const tinyBoth = cw < 0.25 && ch < 0.25;
  if (cw <= 0 || ch <= 0 || tinyBoth || cw < 0.08 || ch < 0.05) {
    return { ...FULL_PAGE_BOUNDS };
  }
  if (x0 < 0.02 && y0 < 0.02 && x1 > 0.98 && y1 > 0.98) {
    return { ...FULL_PAGE_BOUNDS };
  }
  return { x0, y0, x1, y1 };
}
