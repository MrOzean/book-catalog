import { ChangeDetectionStrategy, Component, inject, input } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';

import { ReadingStateService } from '@app/services/reading/reading.service';
import { AddToShelfDrawerState } from './add-to-shelf-state';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';

/**
 * Компактная кнопка «Добавить на полку». Сам дровер один на приложение
 * (bc-add-to-shelf-drawer в корне), поэтому карточки каталога не тащат
 * собственные overlay-компоненты и не дёргают IndexedDB на каждую строку.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-add-to-shelf',
  imports: [TranslocoPipe, NzButtonComponent, NzIconDirective ],
  templateUrl: './add-to-shelf.html',
  styleUrl: './add-to-shelf.scss',
})
export class AddToShelf {
  readonly publicationId = input<string | undefined>(undefined);
  readonly seriesId = input<string | undefined>(undefined);

  private readonly reading = inject(ReadingStateService);
  private readonly drawer = inject(AddToShelfDrawerState);

  protected readonly enabled = this.reading.enabled;

  protected openDrawer(): void {
    const seriesId = this.seriesId()?.trim();
    if (seriesId) {
      this.drawer.openForSeries(seriesId);
      return;
    }
    const publicationId = this.publicationId()?.trim();
    if (!publicationId) return;
    this.drawer.openFor(publicationId);
  }
}
