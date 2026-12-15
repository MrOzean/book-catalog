import type { ReaderPrefs } from '../../reader-prefs';
import type { ReaderRendererRelocateDetail } from '../../reader-contract';

const CLICK_ZONE_FRACTION = 0.25;
const WHEEL_THRESHOLD = 50;
const WHEEL_COOLDOWN_MS = 200;
const SWIPE_MIN_PX = 60;
const SWIPE_MAX_MS = 600;
const SWIPE_DOMINANCE = 1.5;
const SWIPE_FLICK_MS = 300;

interface FoliateInputOptions {
  prefs: () => ReaderPrefs;
  stage: () => HTMLElement | undefined;
  goLeft: () => void;
  goRight: () => void;
  next: () => void;
  prev: () => void;
  scrollBy: (delta: number) => void;
  onSelectionChange: (doc: Document) => void;
  onDocumentClick: () => void;
}

/** Ввод внутри iframe Foliate и по внешним полям stage. */
export class FoliateInputController {
  private wheelAccum = 0;
  private wheelCooldownUntil = 0;
  private edges = { atStart: false, atEnd: false };
  private swipeStart: { x: number; y: number; time: number } | null = null;
  private suppressClick = false;

  constructor(private readonly options: FoliateInputOptions) {}

  onRendererRelocate(detail: ReaderRendererRelocateDetail): void {
    if (detail.atStart !== undefined) {
      this.edges.atStart = detail.atStart;
    }
    if (detail.atEnd !== undefined) {
      this.edges.atEnd = detail.atEnd;
    }
  }

  attach(doc: Document): void {
    doc.addEventListener('click', (event) => this.onDocClick(doc, event));
    doc.addEventListener('wheel', (event) => this.onDocWheel(event), { passive: false });
    doc.addEventListener('pointerdown', (event) => this.onDocPointerDown(event));
    doc.addEventListener('pointerup', (event) => this.onDocPointerUp(doc, event));
    doc.addEventListener('selectionchange', () => this.options.onSelectionChange(doc));
    doc.addEventListener('pointercancel', () => {
      this.swipeStart = null;
    });
  }

  onStageClick(event: MouseEvent): void {
    if (this.suppressClick) {
      this.suppressClick = false;
      return;
    }
    if (!this.options.prefs().clickTurn) {
      return;
    }
    const rect = this.options.stage()?.getBoundingClientRect();
    if (!rect || !rect.width) {
      return;
    }
    const x = (event.clientX - rect.left) / rect.width;
    if (x <= CLICK_ZONE_FRACTION) {
      this.options.goLeft();
    } else if (x >= 1 - CLICK_ZONE_FRACTION) {
      this.options.goRight();
    }
  }

  private onDocClick(doc: Document, event: MouseEvent): void {
    this.options.onDocumentClick();
    if (this.suppressClick) {
      this.suppressClick = false;
      return;
    }
    if (!this.options.prefs().clickTurn) {
      return;
    }
    const target = event.target as HTMLElement | null;
    if (target?.closest('a')) {
      return;
    }
    const selection = doc.defaultView?.getSelection();
    if (selection && !selection.isCollapsed) {
      return;
    }
    // В paginated iframe шириной со всю ленту: переводим clientX во viewport родителя.
    const frame = doc.defaultView?.frameElement;
    const width = doc.defaultView?.parent?.innerWidth ?? 0;
    if (!frame || !width) {
      return;
    }
    const x = (event.clientX + frame.getBoundingClientRect().left) / width;
    if (x <= CLICK_ZONE_FRACTION) {
      this.options.goLeft();
    } else if (x >= 1 - CLICK_ZONE_FRACTION) {
      this.options.goRight();
    }
  }

  private onDocPointerDown(event: PointerEvent): void {
    const prefs = this.options.prefs();
    if (!prefs.swipeTurn || !event.isPrimary) {
      return;
    }
    if (event.pointerType === 'touch' && prefs.flow === 'paginated') {
      return;
    }
    if ((event.target as HTMLElement | null)?.closest('a')) {
      return;
    }
    this.swipeStart = { x: event.clientX, y: event.clientY, time: Date.now() };
  }

  private onDocPointerUp(doc: Document, event: PointerEvent): void {
    const start = this.swipeStart;
    this.swipeStart = null;
    if (!start || !this.options.prefs().swipeTurn) {
      return;
    }
    const dx = event.clientX - start.x;
    const dy = event.clientY - start.y;
    if (Date.now() - start.time > SWIPE_MAX_MS) {
      return;
    }
    const horizontal = Math.abs(dx) >= SWIPE_MIN_PX && Math.abs(dx) >= Math.abs(dy) * SWIPE_DOMINANCE;
    const vertical = Math.abs(dy) >= SWIPE_MIN_PX && Math.abs(dy) >= Math.abs(dx) * SWIPE_DOMINANCE;
    if (!horizontal && !vertical) {
      return;
    }
    const selection = doc.defaultView?.getSelection();
    if (selection && !selection.isCollapsed) {
      if (Date.now() - start.time > SWIPE_FLICK_MS) {
        return;
      }
      selection.removeAllRanges();
    }
    this.suppressClick = true;
    setTimeout(() => {
      this.suppressClick = false;
    }, 0);
    if (horizontal) {
      if (dx < 0) {
        this.options.goRight();
      } else {
        this.options.goLeft();
      }
      return;
    }
    if (this.options.prefs().flow === 'scrolled') {
      if (dy < 0 && this.edges.atEnd) {
        this.options.next();
      } else if (dy > 0 && this.edges.atStart) {
        this.options.prev();
      }
    }
  }

  private onDocWheel(event: WheelEvent): void {
    if (event.ctrlKey || !this.options.prefs().wheelTurn) {
      return;
    }
    event.preventDefault();
    const delta = event.deltaMode === 1 ? event.deltaY * 16 : event.deltaY;
    if (this.options.prefs().flow === 'scrolled') {
      const atEdge = delta > 0 ? this.edges.atEnd : this.edges.atStart;
      if (atEdge) {
        const now = Date.now();
        if (now < this.wheelCooldownUntil) {
          return;
        }
        this.wheelCooldownUntil = now + WHEEL_COOLDOWN_MS;
        if (delta > 0) {
          this.options.next();
        } else {
          this.options.prev();
        }
        return;
      }
      this.options.scrollBy(delta);
      return;
    }
    const now = Date.now();
    if (now < this.wheelCooldownUntil) {
      return;
    }
    this.wheelAccum += delta;
    if (Math.abs(this.wheelAccum) >= WHEEL_THRESHOLD) {
      if (this.wheelAccum > 0) {
        this.options.next();
      } else {
        this.options.prev();
      }
      this.wheelAccum = 0;
      this.wheelCooldownUntil = now + WHEEL_COOLDOWN_MS;
    }
  }
}
