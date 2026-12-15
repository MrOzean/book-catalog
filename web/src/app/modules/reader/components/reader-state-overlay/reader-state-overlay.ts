import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzResultComponent } from 'ng-zorro-antd/result';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

export type ReaderOverlayState = 'loading' | 'ready' | 'missing' | 'unsupported' | 'error' | 'offline';

/** Состояние загрузки книги поверх области чтения. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-state-overlay',
  imports: [RouterLink, TranslocoPipe, NzButtonComponent, NzResultComponent, NzSpinComponent],
  templateUrl: './reader-state-overlay.html',
  styleUrl: './reader-state-overlay.scss'
})
export class ReaderStateOverlay {
  readonly state = input<ReaderOverlayState>('loading');

  readonly retry = output<void>();
}
