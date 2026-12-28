import { ComicGestureController, type ComicGestureOptions } from './comic-gestures';

describe('ComicGestureController', () => {
  let root: HTMLElement;
  let viewport: HTMLElement;
  let content: HTMLElement;
  let controller: ComicGestureController;
  let options: ComicGestureOptions;
  let zoom: number;
  let zoomPan: boolean;
  let goLeft: ReturnType<typeof vi.fn<() => void>>;
  let goRight: ReturnType<typeof vi.fn<() => void>>;
  let scrollLeft: number;
  let scrollTop: number;
  let maxLeft: number;
  let maxTop: number;

  function pointer(type: string, x: number, y: number, id = 1, pointerType = 'touch'): void {
    const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: y, button: 0 });
    Object.defineProperties(event, {
      pointerType: { value: pointerType },
      isPrimary: { value: id === 1 },
      pointerId: { value: id }
    });
    root.dispatchEvent(event);
  }

  function setScrollable(width: number, height: number): void {
    maxLeft = Math.max(0, width - 1000);
    maxTop = Math.max(0, height - 800);
  }

  beforeEach(() => {
    vi.useFakeTimers();
    // zoomBy коалесцирует через rAF: в тестах применяем фактор синхронно.
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
      cb(0);
      return 1;
    });
    vi.stubGlobal('cancelAnimationFrame', vi.fn());
    zoom = 1;
    zoomPan = true;
    scrollLeft = 0;
    scrollTop = 0;
    root = document.createElement('div');
    root.getBoundingClientRect = () => new DOMRect(0, 0, 1000, 800);
    viewport = document.createElement('div');
    content = document.createElement('div');
    viewport.append(content);
    root.append(viewport);
    document.body.append(root);
    setScrollable(1000, 3000);
    Object.defineProperties(viewport, {
      clientWidth: { value: 1000 },
      clientHeight: { value: 800 },
      scrollWidth: { get: () => 1000 + maxLeft },
      scrollHeight: { get: () => 800 + maxTop },
      scrollLeft: {
        get: () => scrollLeft,
        set: (value: number) => {
          scrollLeft = Math.min(maxLeft, Math.max(0, value));
        }
      },
      scrollTop: {
        get: () => scrollTop,
        set: (value: number) => {
          scrollTop = Math.min(maxTop, Math.max(0, value));
        }
      }
    });
    content.getBoundingClientRect = () => new DOMRect(-scrollLeft, -scrollTop, 1000 * zoom, 3000 * zoom);
    goLeft = vi.fn<() => void>();
    goRight = vi.fn<() => void>();
    options = {
      flow: () => 'paginated',
      clickTurn: () => true,
      wheelTurn: () => true,
      swipeTurn: () => true,
      zoomPanEnabled: () => zoomPan,
      goLeft,
      goRight,
      viewport: () => viewport,
      content: () => content,
      applyZoom: (next) => {
        zoom = next;
        setScrollable(1000 * next, 3000 * next);
      },
      onZoomChange: vi.fn()
    };
    controller = new ComicGestureController(root, options);
  });

  afterEach(() => {
    controller.destroy();
    root.remove();
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  it('turns pages from left/right click zones and ignores image center clicks', () => {
    pointer('pointerdown', 50, 400, 1, 'mouse');
    pointer('pointerup', 50, 400, 1, 'mouse');
    root.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 50, clientY: 400 }));
    expect(goLeft).toHaveBeenCalledTimes(1);

    pointer('pointerdown', 950, 400, 1, 'mouse');
    pointer('pointerup', 950, 400, 1, 'mouse');
    root.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 950, clientY: 400 }));
    expect(goRight).toHaveBeenCalledTimes(1);

    root.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 500, clientY: 400 }));
    vi.advanceTimersByTime(300);
    expect(goLeft).toHaveBeenCalledTimes(1);
    expect(goRight).toHaveBeenCalledTimes(1);
  });

  it('pans a tall page vertically with native scroll without horizontal drift and suppresses click', () => {
    pointer('pointerdown', 500, 400, 1, 'mouse');
    pointer('pointermove', 560, 340, 1, 'mouse');
    pointer('pointerup', 560, 340, 1, 'mouse');
    expect(scrollTop).toBe(60);
    // По ширине страница не шире вьюпорта — горизонтальный сдвиг ограничен нулём.
    expect(scrollLeft).toBe(0);

    root.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 950, clientY: 400 }));
    vi.advanceTimersByTime(300);
    expect(goRight).not.toHaveBeenCalled();
  });

  it('lets the wheel scroll a tall page natively and turns the page at its bottom edge', () => {
    // Уже у нижнего края высокой страницы (в браузере предыдущие колеса докрутили до него).
    scrollTop = 2200;
    root.dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, deltaY: 80 }));
    expect(goRight).toHaveBeenCalledTimes(1);
  });

  it('zooms with Ctrl+wheel around the cursor keeping the focal point stable', () => {
    root.dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, ctrlKey: true, deltaY: -315, clientX: 500, clientY: 400 }));
    expect(zoom).toBeGreaterThan(1);
    // Точка контента (500, 400) после зума и прокрутки остаётся в (500, 400).
    expect(500 * zoom - scrollLeft).toBeCloseTo(500);
    expect(400 * zoom - scrollTop).toBeCloseTo(400);

    controller.reset();
    expect(zoom).toBe(1);
    expect(scrollTop).toBe(0);
  });

  it('keeps the focal point when paginated auto-centering turns off above 1x', () => {
    // При zoom < 1 узкий фрейм центрирован; при zoom > 1 он прижат к нулю
    // и открывает горизонтальный скролл. Формула без учёта нового margin
    // ошибочно даёт scrollLeft 500 вместо 250.
    content.getBoundingClientRect = () => {
      const width = 1000 * zoom;
      const left = width < 1000 ? (1000 - width) / 2 : -scrollLeft;
      return new DOMRect(left, -scrollTop, width, 3000 * zoom);
    };
    controller.zoomBy(0.5, { x: 500, y: 400 });
    expect(zoom).toBe(0.5);
    controller.zoomBy(3, { x: 500, y: 400 });
    expect(zoom).toBe(1.5);
    expect(scrollLeft).toBe(250);
    // Базовая координата 500 после зума: 500 * 1.5 - 250 = фокус 500.
    expect(500 * zoom - scrollLeft).toBe(500);
  });

  it('zooms on double-tap and supports two-finger pinch', () => {
    pointer('pointerdown', 500, 400, 1);
    pointer('pointerup', 500, 400, 1);
    root.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 500, clientY: 400 }));
    vi.advanceTimersByTime(60);
    pointer('pointerdown', 504, 402, 2);
    pointer('pointerup', 504, 402, 2);
    root.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 504, clientY: 402 }));
    expect(zoom).toBe(2);

    controller.reset();
    pointer('pointerdown', 400, 400, 1);
    pointer('pointerdown', 600, 400, 2);
    pointer('pointermove', 300, 400, 1);
    expect(zoom).toBeCloseTo(1.5);
    pointer('pointerup', 300, 400, 1);
    pointer('pointerup', 600, 400, 2);
  });

  it('uses a 10% click zone on fine pointers and keeps 30% on touch', () => {
    vi.stubGlobal('matchMedia', vi.fn((query: string) => ({ matches: query === '(pointer: fine)' })));
    // 15% ширины на ПК — уже центральная зона, не листает.
    root.dispatchEvent(new MouseEvent('click', { bubbles: true, clientX: 150, clientY: 400 }));
    expect(goLeft).not.toHaveBeenCalled();
    pointer('pointermove', 150, 400, 1, 'mouse');
    expect(root.classList.contains('comic-viewer--zone-left')).toBe(false);
    pointer('pointermove', 50, 400, 1, 'mouse');
    expect(root.classList.contains('comic-viewer--zone-left')).toBe(true);
    vi.unstubAllGlobals();
  });

  it('disables zoom and drag-pan when zoomPanEnabled is off and shows edge arrow cursors', () => {
    zoomPan = false;
    root.dispatchEvent(new WheelEvent('wheel', { bubbles: true, cancelable: true, ctrlKey: true, deltaY: -315, clientX: 500, clientY: 400 }));
    expect(zoom).toBe(1);

    pointer('pointerdown', 500, 400, 1, 'mouse');
    pointer('pointermove', 500, 320, 1, 'mouse');
    pointer('pointerup', 500, 320, 1, 'mouse');
    expect(scrollTop).toBe(0);

    pointer('pointermove', 50, 400, 1, 'mouse');
    expect(root.classList.contains('comic-viewer--zone-left')).toBe(true);
    pointer('pointermove', 950, 400, 1, 'mouse');
    expect(root.classList.contains('comic-viewer--zone-left')).toBe(false);
    expect(root.classList.contains('comic-viewer--zone-right')).toBe(true);
    root.dispatchEvent(new Event('pointerleave'));
    expect(root.classList.contains('comic-viewer--zone-right')).toBe(false);
  });
});
