import { describe, expect, it } from 'vitest';
import { FULL_PAGE_BOUNDS, computeContentBounds } from './pdf-crop';

function makePage(width: number, height: number, rects: Array<{ x0: number; y0: number; x1: number; y1: number }>): Uint8ClampedArray {
  const data = new Uint8ClampedArray(width * height * 4);
  // Белый фон непрозрачной страницы.
  for (let i = 0; i < data.length; i += 4) {
    data[i] = 255;
    data[i + 1] = 255;
    data[i + 2] = 255;
    data[i + 3] = 255;
  }
  for (const r of rects) {
    for (let y = r.y0; y < r.y1; y += 1) {
      for (let x = r.x0; x < r.x1; x += 1) {
        const i = (y * width + x) * 4;
        data[i] = 20;
        data[i + 1] = 20;
        data[i + 2] = 20;
      }
    }
  }
  return data;
}

describe('computeContentBounds', () => {
  it('находит прямоугольник текста внутри белых полей с небольшим отступом', () => {
    const data = makePage(100, 200, [{ x0: 20, y0: 40, x1: 80, y1: 170 }]);
    const bounds = computeContentBounds(data, 100, 200, { padRatio: 0 });
    expect(bounds.x0).toBeCloseTo(0.2, 2);
    expect(bounds.y0).toBeCloseTo(0.2, 2);
    expect(bounds.x1).toBeCloseTo(0.8, 2);
    expect(bounds.y1).toBeCloseTo(0.85, 2);
  });

  it('игнорирует одиночные точки мусора по полям скана', () => {
    const data = makePage(100, 200, [
      { x0: 20, y0: 40, x1: 80, y1: 170 },
      { x0: 2, y0: 5, x1: 3, y1: 6 } // пылинка 1x1
    ]);
    const bounds = computeContentBounds(data, 100, 200, { padRatio: 0 });
    expect(bounds.x0).toBeCloseTo(0.2, 2);
    expect(bounds.y0).toBeCloseTo(0.2, 2);
  });

  it('пустая или почти пустая страница не кропится в крошечную рамку', () => {
    const blank = makePage(100, 100, []);
    expect(computeContentBounds(blank, 100, 100)).toEqual(FULL_PAGE_BOUNDS);
    const tiny = makePage(100, 100, [{ x0: 40, y0: 40, x1: 45, y1: 45 }]);
    expect(computeContentBounds(tiny, 100, 100)).toEqual(FULL_PAGE_BOUNDS);
  });

  it('широкий, но короткий текстовый блок (короткая глава на 13% площади листа) кропится, не отбрасывается', () => {
    const data = makePage(100, 100, [{ x0: 10, y0: 20, x1: 90, y1: 36 }]); // площадь 0.8*0.16 = 0.128 < 0.2
    const bounds = computeContentBounds(data, 100, 100, { padRatio: 0 });
    expect(bounds.x0).toBeCloseTo(0.1, 2);
    expect(bounds.x1).toBeCloseTo(0.9, 2);
    expect(bounds.y0).toBeCloseTo(0.2, 2);
    expect(bounds.y1).toBeCloseTo(0.36, 2);
  });

  it('прозрачный фон canvas PDF считается фоном, а не пятном', () => {
    const data = new Uint8ClampedArray(50 * 100 * 4); // полностью прозрачные пиксели
    for (let y = 20; y < 80; y += 1) {
      for (let x = 10; x < 40; x += 1) {
        const i = (y * 50 + x) * 4;
        data[i] = 0;
        data[i + 1] = 0;
        data[i + 2] = 0;
        data[i + 3] = 255;
      }
    }
    const bounds = computeContentBounds(data, 50, 100, { padRatio: 0 });
    // Площадь 0.6*0.6 = 0.36 > 0.2 — рамка найдена.
    expect(bounds.x0).toBeCloseTo(0.2, 2);
    expect(bounds.x1).toBeCloseTo(0.8, 2);
    expect(computeContentBounds(new Uint8ClampedArray(0), 0, 0)).toEqual(FULL_PAGE_BOUNDS);
  });
});
