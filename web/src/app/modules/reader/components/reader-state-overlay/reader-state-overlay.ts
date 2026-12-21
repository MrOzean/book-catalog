import { NgStyle } from '@angular/common';
import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzResultComponent } from 'ng-zorro-antd/result';

export type ReaderOverlayState = 'loading' | 'ready' | 'missing' | 'unsupported' | 'error' | 'offline';

/** Состояние загрузки книги поверх области чтения. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-state-overlay',
  imports: [NgStyle, RouterLink, TranslocoPipe, NzButtonComponent, NzResultComponent],
  templateUrl: './reader-state-overlay.html',
  styleUrl: './reader-state-overlay.scss'
})
export class ReaderStateOverlay {
  readonly state = input<ReaderOverlayState>('loading');
  /** Палитра читалки (--reader-chrome-*), чтобы оверлей совпадал с темой книги. */
  readonly chromeVars = input<Record<string, string>>({});
  /** Комиксная читалка: своя подпись при открытии большого архива/манифеста. */
  readonly comic = input(false);

  readonly retry = output<void>();
}
