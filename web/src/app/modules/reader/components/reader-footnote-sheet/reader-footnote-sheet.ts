import { NgStyle } from '@angular/common';
import { ChangeDetectionStrategy, Component, ElementRef, input, output, viewChild } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';

import type { ReaderFootnoteDetail, ReaderFootnoteView } from '../../reader-contract';

/** Нижний лист сноски. Остаётся в DOM: detached popup-view движка не загружается. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-footnote-sheet',
  imports: [NgStyle, TranslocoPipe, NzButtonComponent, NzIconDirective],
  templateUrl: './reader-footnote-sheet.html',
  styleUrl: './reader-footnote-sheet.scss'
})
export class ReaderFootnoteSheet {
  readonly footnote = input<ReaderFootnoteDetail | null>(null);
  readonly vars = input<Record<string, string>>({});
  readonly closed = output<void>();
  readonly goTo = output<ReaderFootnoteDetail>();

  private readonly footnoteHost = viewChild.required<ElementRef<HTMLElement>>('footnoteHost');

  appendView(view: ReaderFootnoteView): void {
    this.footnoteHost().nativeElement.append(view);
  }
}
