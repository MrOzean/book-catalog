import type { ReaderFlow } from '../../reader-prefs';

export const COMIC_MIN_ZOOM = 0.5;
export const COMIC_MAX_ZOOM = 4;
export const COMIC_DOUBLE_TAP_ZOOM = 2;

const DOUBLE_TAP_MS = 220;
const DOUBLE_TAP_SLOP_PX = 32;
const DRAG_THRESHOLD_PX = 6;
const SWIPE_MIN_PX = 50;
const SWIPE_MAX_MS = 600;
const WHEEL_THRESHOLD = 50;
const WHEEL_COOLDOWN_MS = 220;
const MOUSE_CLICK_ZONE_FRACTION = 0.1;
const TOUCH_CLICK_ZONE_FRACTION = 0.3;
const EDGE_PX = 2;

export interface ComicGestureOptions {
  flow: () => ReaderFlow;
  clickTurn: () => boolean;
  wheelTurn: () => boolean;
  swipeTurn: () => boolean;
  zoomPanEnabled: () => boolean;
  goLeft: () => void;
  goRight: () => void;
  /** Прокручиваемый контейнер страницы/ленты. */
  viewport: () => HTMLElement | null;
  /** Масштабируемый элемент внутри viewport (spread или strip). */
  content: () => HTMLElement | null;
  applyZoom: (zoom: number) => void;
  onZoomChange: (zoom: number) => void;
  onViewChange?: () => void;
}

interface TrackedPointer {
  x: number;
  y: number;
}

/**
 * Жесты комиксной читалки: клик-зоны по краям, свайп на 1×, pinch/Ctrl+wheel/
 * двойной тап для зума и перетаскивание через нативный скролл вьюпорта.
 * Панорамирование ограничено реальными границами прокрутки: если страница не
 * шире экрана, горизонтальный сдвиг невозможен.
 */
export class ComicGestureController {
  private readonly pointers = new Map<number, TrackedPointer>();
  private zoomValue = 1;
  private dragStart: { x: number; y: number; time: number } | null = null;
  private dragging = false;
  private pinchStart: { dist: number; midX: number; midY: number; zoom: number } | null = null;
  private suppressClick = false;
  private clickTimer = 0;
  private lastTap: { time: number; x: number; y: number } | null = null;
  private lastPointerType = 'mouse';
  private hoverZone: 'left' | 'right' | null = null;
  private wheelAccum = 0;
  private wheelCooldownUntil = 0;
  private destroyed = false;
  /** Накопленный зум-фактор тиков колеса/кнопок: применяется одним setZoom на кадр. */
  private pendingZoomFactor = 1;
  private pendingZoomOrigin: { x: number; y: number } | null = null;
  /** Абсолютная цель пинча последнего pointermove — тоже одним setZoom на кадр. */
  private pendingAbsoluteZoom: { zoom: number; fx: number; fy: number } | null = null;
  /** Сдвиг середины щипка, накопленный между кадрами (пан двумя пальцами). */
  private pinchPanX = 0;
  private pinchPanY = 0;
  private pinchMidLast: { x: number; y: number } | null = null;
  private zoomFlushScheduled = false;
  private zoomFrame = 0;

  constructor(
    private readonly root: HTMLElement,
    private readonly options: ComicGestureOptions
  ) {
    root.addEventListener('click', this.onClick);
    root.addEventListener('dblclick', this.onDoubleClick);
    root.addEventListener('wheel', this.onWheel, { passive: false });
    root.addEventListener('pointerdown', this.onPointerDown);
    root.addEventListener('pointermove', this.onPointerMove);
    root.addEventListener('pointerup', this.onPointerUp);
    root.addEventListener('pointercancel', this.onPointerCancel);
    root.addEventListener('pointerleave', this.onPointerLeave);
    // Системный зум страницы недопустим: пинч на Android приходит как
    // Ctrl+колесо, на iOS — gesture*-события; Chrome игнорирует
    // user-scalable=no, поэтому гасим явно и на document (жест может
    // начаться над HUD/панелями вне root).
    document.addEventListener('wheel', this.onDocumentWheel, { capture: true, passive: false });
    document.addEventListener('gesturestart', this.onGestureZoom, true);
    document.addEventListener('gesturechange', this.onGestureZoom, true);
  }

  get zoom(): number {
    return this.zoomValue;
  }

  /** Сброс к вписыванию (при перелистывании или смене режима). */
  reset(): void {
    this.cancelPendingClick();
    this.pendingZoomFactor = 1;
    this.pendingZoomOrigin = null;
    this.pendingAbsoluteZoom = null;
    this.zoomValue = 1;
    this.options.applyZoom(1);
    const vp = this.options.viewport();
    if (vp) {
      vp.scrollLeft = 0;
      vp.scrollTop = 0;
    }
    this.options.onZoomChange(1);
    this.options.onViewChange?.();
  }

  /** Перепроверить доступность панорамирования после загрузки/ресайза. */
  refresh(): void {
    this.options.onViewChange?.();
  }

  zoomBy(factor: number, origin?: { x: number; y: number }): void {
    // Коалесцируем тики колеса/кнопок в один setZoom на кадр: каждый тик
    // вызывает reflow ленты и O(всех страниц) проходы скролл-синка, из-за
    // чего вебтун-зум проседал по кадрам (постраничный зум — transform, ему
    // reflow не нужен).
    this.pendingZoomFactor *= factor;
    if (origin) {
      this.pendingZoomOrigin = origin;
    }
    this.scheduleZoomFlush();
  }

  destroy(): void {
    this.destroyed = true;
    this.cancelPendingClick();
    if (this.zoomFrame && typeof cancelAnimationFrame === 'function') {
      cancelAnimationFrame(this.zoomFrame);
      this.zoomFrame = 0;
    }
    this.pendingZoomFactor = 1;
    this.pendingZoomOrigin = null;
    this.pendingAbsoluteZoom = null;
    document.removeEventListener('wheel', this.onDocumentWheel, { capture: true });
    document.removeEventListener('gesturestart', this.onGestureZoom, true);
    document.removeEventListener('gesturechange', this.onGestureZoom, true);
    this.root.removeEventListener('click', this.onClick);
    this.root.removeEventListener('dblclick', this.onDoubleClick);
    this.root.removeEventListener('wheel', this.onWheel);
    this.root.removeEventListener('pointerdown', this.onPointerDown);
    this.root.removeEventListener('pointermove', this.onPointerMove);
    this.root.removeEventListener('pointerup', this.onPointerUp);
    this.root.removeEventListener('pointercancel', this.onPointerCancel);
    this.root.removeEventListener('pointerleave', this.onPointerLeave);
    this.setHoverZone(null);
    this.pointers.clear();
  }

  private scheduleZoomFlush(): void {
    if (typeof requestAnimationFrame !== 'function') {
      this.flushZoom();
      return;
    }
    if (this.zoomFlushScheduled) {
      return;
    }
    this.zoomFlushScheduled = true;
    this.zoomFrame = requestAnimationFrame(() => {
      this.zoomFrame = 0;
      this.zoomFlushScheduled = false;
      if (!this.destroyed) {
        this.flushZoom();
      }
    });
  }

  private flushZoom(): void {
    const absolute = this.pendingAbsoluteZoom;
    this.pendingAbsoluteZoom = null;
    if (absolute && !this.destroyed) {
      this.setZoom(absolute.zoom, absolute.fx, absolute.fy);
      // Сдвиг середины щипка с прошлого кадра: содержимое следует за пальцами.
      const vp = this.options.viewport();
      if (vp && (this.pinchPanX !== 0 || this.pinchPanY !== 0)) {
        vp.scrollLeft -= this.pinchPanX;
        vp.scrollTop -= this.pinchPanY;
      }
    }
    this.pinchPanX = 0;
    this.pinchPanY = 0;
    const factor = this.pendingZoomFactor;
    const origin = this.pendingZoomOrigin;
    this.pendingZoomFactor = 1;
    this.pendingZoomOrigin = null;
    if (factor === 1 || this.destroyed) {
      return;
    }
    const rect = this.root.getBoundingClientRect();
    const fx = origin?.x ?? rect.width / 2;
    const fy = origin?.y ?? rect.height / 2;
    this.setZoom(this.zoomValue * factor, fx, fy);
  }

  /** Гасим системный зум страницы вне root (HUD, панели): пинч на Android
   * приходит как Ctrl+колесо, и без preventDefault браузер зумит вьюпорт. */
  private onDocumentWheel = (event: WheelEvent): void => {
    if (!(event.ctrlKey || event.metaKey) || !this.options.zoomPanEnabled()) {
      return;
    }
    event.preventDefault();
  };

  /** iOS Safari: пинч страницы идёт через gesture*, а не wheel/pointer. */
  private onGestureZoom = (event: Event): void => {
    if (this.options.zoomPanEnabled()) {
      event.preventDefault();
    }
  };

  private setZoom(rawZoom: number, focalX: number, focalY: number): void {
    const nextZoom = Math.min(COMIC_MAX_ZOOM, Math.max(COMIC_MIN_ZOOM, rawZoom));
    const previousZoom = this.zoomValue;
    if (nextZoom === previousZoom) {
      return;
    }
    const vp = this.options.viewport();
    const content = this.options.content();
    const vRect = vp?.getBoundingClientRect();
    const cRect = content?.getBoundingClientRect();
    const ox = vp && vRect && cRect ? cRect.left - vRect.left : 0;
    const oy = vp && vRect && cRect ? cRect.top - vRect.top : 0;
    const ratio = nextZoom / previousZoom;
    this.zoomValue = nextZoom;
    this.options.applyZoom(nextZoom);
    if (vp && (ox !== 0 || oy !== 0 || (cRect && cRect.width > 0))) {
      if (this.options.flow() === 'paginated' && vRect && cRect && content) {
        // Фрейм разворота меняет auto-margin вместе с зумом. Измеряем новую
        // геометрию и оставляем точку под фокусом неподвижной независимо от
        // центрирования; простая формула origin 0 0 здесь даёт скачок.
        const contentX = (focalX - ox) / previousZoom;
        const contentY = (focalY - oy) / previousZoom;
        const nextRect = content.getBoundingClientRect();
        vp.scrollLeft += nextRect.left - vRect.left + contentX * nextZoom - focalX;
        vp.scrollTop += nextRect.top - vRect.top + contentY * nextZoom - focalY;
      } else {
        // Вебтун: transform-origin 0 0 и spacer сохраняют прежнюю механику.
        vp.scrollLeft += ox + (focalX - ox) * ratio - focalX;
        vp.scrollTop += oy + (focalY - oy) * ratio - focalY;
      }
    }
    this.options.onZoomChange(nextZoom);
    this.options.onViewChange?.();
  }

  private isControlTarget(event: Event): boolean {
    const target = event.target as HTMLElement | null;
    return !!target && typeof target.closest === 'function' && !!target.closest('[data-comic-controls]');
  }

  private onClick = (event: MouseEvent): void => {
    // Собственная обработка зон/тапов: не всплываем до stage-обработчика Foliate.
    event.stopPropagation();
    if (this.isControlTarget(event) || this.suppressClick || this.dragging || this.pinchStart) {
      if (this.suppressClick) {
        this.suppressClick = false;
      }
      return;
    }
    const rect = this.root.getBoundingClientRect();
    if (!rect.width || !rect.height) {
      return;
    }
    const x = event.clientX - rect.left;
    const y = event.clientY - rect.top;
    const zoneFraction = this.clickZoneFraction();
    const fraction = x / rect.width;
    const inTurnZone = fraction <= zoneFraction || fraction >= 1 - zoneFraction;
    // Мышью по краям (и тачем при выключенном зуме) листаем сразу без окна на дабл-тап.
    if (this.options.clickTurn() && inTurnZone && (this.lastPointerType === 'mouse' || !this.options.zoomPanEnabled())) {
      this.lastTap = null;
      this.turnAt(fraction);
      return;
    }
    if (!this.options.zoomPanEnabled()) {
      return;
    }
    const now = Date.now();
    if (this.lastTap && now - this.lastTap.time <= DOUBLE_TAP_MS && Math.hypot(x - this.lastTap.x, y - this.lastTap.y) <= DOUBLE_TAP_SLOP_PX) {
      this.cancelPendingClick();
      this.lastTap = null;
      this.zoomBy(this.zoomValue > 1.05 ? 1 / this.zoomValue : COMIC_DOUBLE_TAP_ZOOM, { x, y });
      return;
    }
    this.lastTap = { time: now, x, y };
    if (!this.options.clickTurn() || !inTurnZone) {
      return;
    }
    this.cancelPendingClick();
    this.clickTimer = window.setTimeout(() => {
      this.clickTimer = 0;
      if (this.destroyed || this.pointers.size > 0) {
        return;
      }
      this.turnAt(fraction);
    }, DOUBLE_TAP_MS);
  };

  private turnAt(fraction: number): void {
    const zoneFraction = this.clickZoneFraction();
    if (fraction <= zoneFraction) {
      this.options.goLeft();
    } else if (fraction >= 1 - zoneFraction) {
      this.options.goRight();
    }
  }

  private clickZoneFraction(): number {
    // На ПК с мышью/тачпадом достаточно 10% по краям; на тач-экранах — 30% под палец.
    return globalThis.matchMedia?.('(pointer: fine)').matches
      ? MOUSE_CLICK_ZONE_FRACTION
      : TOUCH_CLICK_ZONE_FRACTION;
  }

  private onDoubleClick = (event: MouseEvent): void => {
    event.preventDefault();
    event.stopPropagation();
  };

  private onWheel = (event: WheelEvent): void => {
    if (this.isControlTarget(event)) {
      return;
    }
    if (event.ctrlKey || event.metaKey) {
      if (!this.options.zoomPanEnabled()) {
        return;
      }
      event.preventDefault();
      event.stopPropagation();
      if (this.pinchStart || this.pointers.size > 1) {
        // Активный щипок уже ведёт pointer-жест — не дублируем его колесом,
        // иначе два контура зума дёргают друг друга рывками.
        return;
      }
      const rect = this.root.getBoundingClientRect();
      const delta = event.deltaMode === 1 ? event.deltaY * 16 : event.deltaY;
      this.zoomBy(Math.exp(-delta * 0.0022), { x: event.clientX - rect.left, y: event.clientY - rect.top });
      return;
    }
    if (!this.options.wheelTurn() || this.options.flow() === 'scrolled') {
      return;
    }
    const vp = this.options.viewport();
    if (vp) {
      const maxTop = vp.scrollHeight - vp.clientHeight;
      const maxLeft = vp.scrollWidth - vp.clientWidth;
      if (maxTop > EDGE_PX || maxLeft > EDGE_PX) {
        // Страница больше экрана: колесо крутит её нативно, а на краю листает дальше.
        const unit = event.deltaMode === 1 ? 16 : 1;
        const dy = event.shiftKey ? 0 : event.deltaY * unit;
        const dx = event.shiftKey ? event.deltaY * unit : event.deltaX * unit;
        const atBottom = vp.scrollTop >= maxTop - EDGE_PX;
        const atTop = vp.scrollTop <= EDGE_PX;
        const atRight = vp.scrollLeft >= maxLeft - EDGE_PX;
        const atLeft = vp.scrollLeft <= EDGE_PX;
        if ((dy > 0 && atBottom && maxTop > EDGE_PX) || (dx > 0 && atRight && maxTop <= EDGE_PX)) {
          event.preventDefault();
          this.turnWithCooldown(true);
        } else if ((dy < 0 && atTop && maxTop > EDGE_PX) || (dx < 0 && atLeft && maxTop <= EDGE_PX)) {
          event.preventDefault();
          this.turnWithCooldown(false);
        }
        return;
      }
    }
    event.preventDefault();
    event.stopPropagation();
    this.wheelAccum += event.deltaMode === 1 ? event.deltaY * 16 : event.deltaY;
    if (Math.abs(this.wheelAccum) >= WHEEL_THRESHOLD) {
      this.turnWithCooldown(this.wheelAccum > 0, true);
      this.wheelAccum = 0;
    }
  };

  private turnWithCooldown(forward: boolean, force = false): void {
    const now = Date.now();
    if (!force && now < this.wheelCooldownUntil) {
      return;
    }
    this.wheelCooldownUntil = now + WHEEL_COOLDOWN_MS;
    if (forward) {
      this.options.goRight();
    } else {
      this.options.goLeft();
    }
  }

  private onPointerDown = (event: PointerEvent): void => {
    if (this.isControlTarget(event) || (!event.isPrimary && this.pointers.size === 0)) {
      return;
    }
    if (event.pointerType === 'mouse' && event.button !== 0) {
      return;
    }
    this.lastPointerType = event.pointerType || 'mouse';
    this.setHoverZone(null);
    this.pointers.set(event.pointerId, { x: event.clientX, y: event.clientY });
    try {
      this.root.setPointerCapture?.(event.pointerId);
    } catch {
      // jsdom и старые WebView могут не поддерживать capture указателя.
    }
    if (this.pointers.size === 1) {
      this.dragging = false;
      this.dragStart = { x: event.clientX, y: event.clientY, time: Date.now() };
      return;
    }
    if (this.pointers.size === 2 && this.options.zoomPanEnabled()) {
      this.cancelPendingClick();
      this.dragging = true;
      this.dragStart = null;
      const [a, b] = Array.from(this.pointers.values());
      this.pinchStart = {
        dist: Math.max(1, Math.hypot(a.x - b.x, a.y - b.y)),
        midX: (a.x + b.x) / 2,
        midY: (a.y + b.y) / 2,
        zoom: this.zoomValue
      };
      this.pinchMidLast = { x: this.pinchStart.midX, y: this.pinchStart.midY };
      this.pinchPanX = 0;
      this.pinchPanY = 0;
    }
  };

  private onPointerMove = (event: PointerEvent): void => {
    const tracked = this.pointers.get(event.pointerId);
    if (!tracked) {
      if (event.pointerType === 'mouse') {
        this.updateHoverZone(event.clientX);
      }
      return;
    }
    const stepX = event.clientX - tracked.x;
    const stepY = event.clientY - tracked.y;
    tracked.x = event.clientX;
    tracked.y = event.clientY;
    if (this.pinchStart && this.pointers.size >= 2) {
      const [a, b] = Array.from(this.pointers.values());
      const dist = Math.max(1, Math.hypot(a.x - b.x, a.y - b.y));
      const rect = this.root.getBoundingClientRect();
      const fx = (a.x + b.x) / 2 - rect.left;
      const fy = (a.y + b.y) / 2 - rect.top;
      // Пан за серединой щипка накапливаем между кадрами: содержимое должно
      // следовать за пальцами и во время самого зума, а не только на нём.
      if (this.pinchMidLast) {
        this.pinchPanX += fx - this.pinchMidLast.x;
        this.pinchPanY += fy - this.pinchMidLast.y;
      }
      this.pinchMidLast = { x: fx, y: fy };
      const target = Math.min(COMIC_MAX_ZOOM, Math.max(COMIC_MIN_ZOOM, this.pinchStart.zoom * (dist / this.pinchStart.dist)));
      if (target !== this.zoomValue) {
        // Абсолютную цель пинча дожимаем в rAF: события указателя быстрее
        // кадров, а каждый setZoom — чтение геометрии и подстройка скролла.
        this.pendingAbsoluteZoom = { zoom: target, fx, fy };
        this.scheduleZoomFlush();
      } else {
        const vp = this.options.viewport();
        if (vp) {
          vp.scrollLeft -= stepX;
          vp.scrollTop -= stepY;
        }
      }
      return;
    }
    const start = this.dragStart;
    if (!start || this.pointers.size !== 1) {
      return;
    }
    const dx = event.clientX - start.x;
    const dy = event.clientY - start.y;
    if (!this.dragging && Math.hypot(dx, dy) >= DRAG_THRESHOLD_PX) {
      this.dragging = true;
      this.cancelPendingClick();
    }
    if (!this.dragging) {
      return;
    }
    // При выключенном режиме зума/pan страницу не двигаем — нативный вертикальный
    // скролл высоких страниц работает через touch-action: pan-y.
    if (this.options.zoomPanEnabled()) {
      const vp = this.options.viewport();
      // Тач-пан отдаём браузеру (pan-x pan-y на скроллере — композитор,
      // momentum); мышью двигаем сами: у неё нет нативного drag-pan.
      if (vp && this.lastPointerType === 'mouse') {
        vp.scrollLeft -= stepX;
        vp.scrollTop -= stepY;
      }
    }
  };

  private onPointerUp = (event: PointerEvent): void => {
    const wasPinching = this.pointers.size >= 2;
    this.pointers.delete(event.pointerId);
    if (wasPinching) {
      this.suppressNextClick();
      this.pinchMidLast = null;
      this.pinchPanX = 0;
      this.pinchPanY = 0;
      if (this.pointers.size === 1) {
        const remaining = Array.from(this.pointers.values())[0];
        this.pinchStart = null;
        this.dragStart = { x: remaining.x, y: remaining.y, time: Date.now() };
      } else {
        this.pinchStart = null;
        this.dragStart = null;
        this.dragging = false;
      }
      return;
    }
    const start = this.dragStart;
    this.dragStart = null;
    if (!start || !this.dragging) {
      return;
    }
    this.dragging = false;
    this.suppressNextClick();
    const dx = event.clientX - start.x;
    const dy = event.clientY - start.y;
    if (!this.options.swipeTurn() || this.zoomValue !== 1 || Date.now() - start.time > SWIPE_MAX_MS) {
      return;
    }
    // Свайп листает только если по горизонтали нечего прокручивать.
    const vp = this.options.viewport();
    if (vp && vp.scrollWidth > vp.clientWidth + EDGE_PX) {
      return;
    }
    if (Math.abs(dx) >= SWIPE_MIN_PX && Math.abs(dx) >= Math.abs(dy) * 1.8) {
      if (dx < 0) {
        this.options.goRight();
      } else {
        this.options.goLeft();
      }
    }
  };

  private onPointerCancel = (event: PointerEvent): void => {
    this.pointers.delete(event.pointerId);
    if (this.pointers.size === 0) {
      this.pinchStart = null;
      this.pinchMidLast = null;
      this.dragStart = null;
      this.dragging = false;
    }
  };

  private onPointerLeave = (): void => {
    this.setHoverZone(null);
  };

  private updateHoverZone(clientX: number): void {
    if (!this.options.clickTurn()) {
      this.setHoverZone(null);
      return;
    }
    const rect = this.root.getBoundingClientRect();
    if (!rect.width) {
      return;
    }
    const zoneFraction = this.clickZoneFraction();
    const fraction = (clientX - rect.left) / rect.width;
    this.setHoverZone(fraction <= zoneFraction ? 'left' : fraction >= 1 - zoneFraction ? 'right' : null);
  }

  private setHoverZone(zone: 'left' | 'right' | null): void {
    if (this.hoverZone === zone) {
      return;
    }
    this.hoverZone = zone;
    this.root.classList.toggle('comic-viewer--zone-left', zone === 'left');
    this.root.classList.toggle('comic-viewer--zone-right', zone === 'right');
  }

  private suppressNextClick(): void {
    this.suppressClick = true;
    window.setTimeout(() => {
      this.suppressClick = false;
    }, 350);
  }

  private cancelPendingClick(): void {
    if (this.clickTimer) {
      window.clearTimeout(this.clickTimer);
      this.clickTimer = 0;
    }
  }
}
