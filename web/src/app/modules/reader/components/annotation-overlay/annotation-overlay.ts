import { NgStyle, NgTemplateOutlet } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  effect,
  inject,
  input,
  output,
  viewChild
} from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';

import { HIGHLIGHT_COLORS, ReaderAnnotationItem, ReaderAnnotationPeek, ReaderSelectionDraft } from '../../annotation-types';
import { computePopupLayout } from '../../popup-layout';

/** Плавающие popup'ы и нижний лист аннотаций, включая измерение и clamp позиции. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-annotation-overlay',
  imports: [NgStyle, NgTemplateOutlet, TranslocoPipe, NzButtonComponent, NzIconDirective],
  templateUrl: './annotation-overlay.html',
  styleUrl: './annotation-overlay.scss',
  host: { '(window:resize)': 'scheduleLayout()' }
})
export class ReaderAnnotationOverlay {
  readonly mode = input<'floating' | 'bottom'>('floating');
  readonly selection = input<ReaderSelectionDraft | null>(null);
  readonly peek = input<ReaderAnnotationPeek | null>(null);
  readonly customColor = input('#c58af9');
  readonly sheetVars = input<Record<string, string>>({});
  readonly topInset = input(0);

  readonly selectionChange = output<ReaderSelectionDraft | null>();
  readonly peekChange = output<ReaderAnnotationPeek | null>();
  readonly colorSelected = output<{ color: string; target: 'selection' | 'peek' }>();
  readonly note = output<void>();
  readonly edit = output<ReaderAnnotationItem>();
  readonly remove = output<ReaderAnnotationItem>();
  readonly dismissed = output<void>();

  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly selectionPopup = viewChild<ElementRef<HTMLElement>>('selectionPopup');
  private readonly peekPopup = viewChild<ElementRef<HTMLElement>>('peekPopup');
  private layoutFrame = 0;

  protected readonly highlightColors = HIGHLIGHT_COLORS;

  constructor() {
    effect(() => {
      this.selection();
      this.peek();
      this.mode();
      this.topInset();
      this.scheduleLayout();
    });
    inject(DestroyRef).onDestroy(() => {
      if (this.layoutFrame) {
        cancelAnimationFrame(this.layoutFrame);
      }
    });
  }

  protected chooseColor(color: string, target: 'selection' | 'peek'): void {
    this.colorSelected.emit({ color, target });
  }

  protected customColorChanged(event: Event, target: 'selection' | 'peek'): void {
    const color = (event.target as HTMLInputElement).value;
    if (color) {
      this.chooseColor(color, target);
    }
  }

  protected scheduleLayout(): void {
    if (this.layoutFrame || this.mode() !== 'floating') {
      return;
    }
    if (typeof requestAnimationFrame === 'undefined') {
      this.positionPopups();
      return;
    }
    this.layoutFrame = requestAnimationFrame(() => {
      this.layoutFrame = 0;
      this.positionPopups();
    });
  }

  private positionPopups(): void {
    const wrap = this.host.nativeElement.parentElement;
    if (!wrap || this.mode() !== 'floating') {
      return;
    }
    const rect = wrap.getBoundingClientRect();
    if (!rect.width || !rect.height) {
      return;
    }
    const viewport = { width: rect.width, height: rect.height, topInset: this.topInset() };

    const draft = this.selection();
    const draftEl = this.selectionPopup()?.nativeElement;
    if (draft?.anchor && draftEl) {
      const layout = computePopupLayout(
        draft.anchor,
        { width: draftEl.offsetWidth, height: draftEl.offsetHeight },
        viewport
      );
      if (draft.x !== layout.left || draft.y !== layout.top || draft.above !== !layout.below) {
        this.selectionChange.emit({ ...draft, x: layout.left, y: layout.top, above: !layout.below });
      }
    }

    const peek = this.peek();
    const peekEl = this.peekPopup()?.nativeElement;
    if (peek?.anchor && peekEl) {
      const layout = computePopupLayout(
        peek.anchor,
        { width: peekEl.offsetWidth, height: peekEl.offsetHeight },
        viewport
      );
      if (peek.x !== layout.left || peek.y !== layout.top || peek.above !== !layout.below) {
        this.peekChange.emit({ ...peek, x: layout.left, y: layout.top, above: !layout.below });
      }
    }
  }
}
