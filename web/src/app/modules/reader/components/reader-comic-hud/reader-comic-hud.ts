import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';

/** Плавающий HUD комиксной читалки: масштаб и переходы между выпусками серии. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-comic-hud',
  imports: [TranslocoPipe, NzButtonComponent, NzIconDirective],
  templateUrl: './reader-comic-hud.html',
  styleUrl: './reader-comic-hud.scss'
})
export class ReaderComicHud {
  readonly zoomVisible = input(false);
  readonly zoom = input(1);
  readonly previousIssueVisible = input(false);
  readonly nextIssueVisible = input(false);

  readonly zoomIn = output<void>();
  readonly zoomOut = output<void>();
  readonly zoomReset = output<void>();
  readonly previousIssue = output<void>();
  readonly nextIssue = output<void>();

  protected readonly zoomPercent = computed(() => Math.round(this.zoom() * 100));
}
