import { computePopupLayout } from './popup-layout';

describe('computePopupLayout', () => {
  const viewport = { width: 800, height: 600 };

  it('places a compact popup above the selection when there is room', () => {
    const layout = computePopupLayout({ x: 120, y: 200, bottom: 230, width: 100 }, { width: 220, height: 40 }, viewport);
    expect(layout).toEqual({ left: 120, top: 152, below: false });
  });

  it('flips below the selection on the first lines of the page', () => {
    const layout = computePopupLayout({ x: 40, y: 24, bottom: 48, width: 120 }, { width: 220, height: 40 }, viewport);
    expect(layout).toEqual({ left: 40, top: 56, below: true });
  });

  it('keeps a tall peek popup below the overlay header even when clicked near the top', () => {
    // Overlay-шапка 48px; выделение на y=90; попап высотой 220px не влезает ни сверху, ни снизу.
    const layout = computePopupLayout(
      { x: 60, y: 90, bottom: 120, width: 80 },
      { width: 320, height: 220 },
      { width: 800, height: 500, topInset: 48 }
    );
    expect(layout.top).toBeGreaterThanOrEqual(56);
    expect(layout.top + 220).toBeLessThanOrEqual(492);
  });

  it('clamps horizontally and vertically into a small viewport', () => {
    const layout = computePopupLayout(
      { x: 390, y: 590, bottom: 600, width: 40 },
      { width: 320, height: 200 },
      { width: 420, height: 320 }
    );
    expect(layout.left).toBeGreaterThanOrEqual(8);
    expect(layout.left + 320).toBeLessThanOrEqual(412);
    expect(layout.top).toBeGreaterThanOrEqual(8);
    expect(layout.top + 200).toBeLessThanOrEqual(312);
  });
});
