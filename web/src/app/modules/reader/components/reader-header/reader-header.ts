import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { RouterLink, UrlTree } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

export type ReaderHeaderMode = 'full' | 'compact' | 'hidden';
export type ReaderHeaderFooterMode = 'full' | 'bar' | 'off';

/** Верхняя панель читалки: навигация, прогресс и действия с книгой. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-header',
  imports: [NgTemplateOutlet, RouterLink, TranslocoPipe, NzButtonComponent, NzIconDirective, NzTooltipDirective],
  templateUrl: './reader-header.html',
  styleUrl: './reader-header.scss'
})
export class ReaderHeader {
  readonly headerMode = input<ReaderHeaderMode>('full');
  readonly footerMode = input<ReaderHeaderFooterMode>('full');
  readonly title = input('');
  readonly progress = input(0);
  /** Постраничная подпись позиции; если пусто — показывается процент. */
  readonly positionLabel = input('');
  readonly backLink = input<string | readonly unknown[] | UrlTree>('/catalog');
  readonly canGoBack = input(false);
  readonly canGoForward = input(false);
  readonly annotationsEnabled = input(false);
  readonly bookmarked = input(false);
  readonly searchAvailable = input(false);
  readonly tocAvailable = input(false);
  readonly previousIssueAvailable = input(false);
  readonly nextIssueAvailable = input(false);
  readonly zoomPanAvailable = input(false);
  readonly zoomPanEnabled = input(true);
  readonly headerPeek = input(false);

  readonly historyBack = output<void>();
  readonly historyForward = output<void>();
  readonly search = output<void>();
  readonly bookmark = output<void>();
  readonly annotations = output<void>();
  readonly toc = output<void>();
  readonly previousIssue = output<void>();
  readonly nextIssue = output<void>();
  readonly toggleZoomPan = output<void>();
  readonly settings = output<void>();
  readonly headerPeekChange = output<boolean>();

  protected progressText(): string {
    return this.positionLabel() || `${this.progress()}%`;
  }
}
