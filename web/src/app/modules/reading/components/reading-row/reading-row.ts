import { ChangeDetectionStrategy, Component, inject, input, output } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzProgressComponent } from 'ng-zorro-antd/progress';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { BcDatePipe } from '@app/services/i18n/date.pipe';
import { internalReturnTo } from '@app/services/navigation/return-url';
import type { ReadingRow } from '@app/services/reading/reading-cache.service';
import { AddToShelf } from '@app/ui/add-to-shelf/add-to-shelf';
import { Cover } from '@app/ui/cover/cover';
import { SaveOfflineButton } from '@app/ui/save-offline-button/save-offline-button';
import { readerLink } from '@app/modules/reader/readable-formats';
import { ReadingStatusControl } from '../reading-status-control/reading-status-control';

/**
 * Одна компактная карточка книги в лентах «Моего чтения»: обложка, описание,
 * основное действие чтения и вторичные действия одной группой. Состояние не
 * меняет — только сообщает ленте о смене статуса и завершении загрузки.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reading-row',
  host: { role: 'listitem' },
  imports: [
    BcDatePipe,
    RouterLink,
    TranslocoPipe,
    NzButtonComponent,
    NzIconDirective,
    NzProgressComponent,
    NzTooltipDirective,
    AddToShelf,
    Cover,
    SaveOfflineButton,
    ReadingStatusControl
  ],
  templateUrl: './reading-row.html',
  styleUrl: './reading-row.scss'
})
export class ReadingRowCard {
  private readonly router = inject(Router);

  readonly row = input.required<ReadingRow>();
  /** История без смены статуса и добавления на личную полку. */
  readonly history = input(false);
  readonly online = input(true);
  readonly local = input(false);
  readonly readLabelKey = input('publication.read');

  readonly statusChange = output<reading_Status>();
  readonly availabilityChange = output<void>();

  protected readLink(): { commands: string[]; queryParams: Record<string, string> } | null {
    const row = this.row();
    return readerLink(
      row.progressFileId ?? row.publication.file?.id,
      row.progressFormat ?? row.publication.file?.format,
      row.publication.id,
      this.router.url
    );
  }

  /** Источник перехода для кнопки «Назад» в карточке публикации. */
  protected returnQueryParams(): Record<string, string> {
    const returnTo = internalReturnTo(this.router.url);
    return returnTo ? { returnTo } : {};
  }

  protected authorsLine(): string {
    return (this.row().publication.authors ?? [])
      .map((author) => author.name)
      .filter(Boolean)
      .join(', ');
  }

  protected rowPercent(): number {
    const row = this.row();
    return Math.round((row.sessionFraction ?? row.fraction ?? 0) * 100);
  }
}
