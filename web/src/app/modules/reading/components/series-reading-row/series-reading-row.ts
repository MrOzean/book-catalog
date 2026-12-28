import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzProgressComponent } from 'ng-zorro-antd/progress';

import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import type { catalog_ComicSeriesDetail } from '@app/api/generated/models/catalog_ComicSeriesDetail';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { BcDatePipe } from '@app/services/i18n/date.pipe';
import { internalReturnTo } from '@app/services/navigation/return-url';
import type { SeriesStatusDoc } from '@app/services/reading/series-status.service';
import { AddToShelf } from '@app/ui/add-to-shelf/add-to-shelf';
import { Cover } from '@app/ui/cover/cover';
import { readerLink } from '@app/modules/reader/readable-formats';
import { ReadingStatusControl } from '../reading-status-control/reading-status-control';

/**
 * Серийная карточка на полках «Моего чтения» — по визуальному паттерну bc-reading-row
 * (общие CSS-классы и SCSS из reading-row), но для серии и без кнопки скачивания
 * всего архива серии (десятки гигабайт за один жест).
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-series-reading-row',
  host: { role: 'listitem' },
  imports: [
    BcDatePipe,
    RouterLink,
    TranslocoPipe,
    NzButtonComponent,
    NzIconDirective,
    NzProgressComponent,
    AddToShelf,
    Cover,
    ReadingStatusControl
  ],
  templateUrl: './series-reading-row.html',
  styleUrl: './series-reading-row.scss'
})
export class SeriesReadingRow {
  private readonly router = inject(Router);

  readonly doc = input.required<SeriesStatusDoc>();
  readonly series = input<catalog_ComicSeries | null>(null);
  readonly detail = input<catalog_ComicSeriesDetail | null>(null);
  readonly online = input(true);

  readonly statusChange = output<reading_Status>();

  protected readonly seriesId = computed(() => this.doc().seriesId);
  protected readonly title = computed(() => this.series()?.name || this.doc().seriesName || '');
  protected readonly coverFileId = computed(() => this.series()?.coverFileId);
  protected readonly status = computed<reading_Status>(() => this.doc().status);

  /** Прогресс серии (по страницам, при их отсутствии — по доле прочитанных доступных выпусков); null — неизвестен. */
  protected readonly fraction = computed<number | null>(() => {
    const d = this.detail();
    if (!d) {
      return null;
    }
    if ((d.totalPages ?? 0) > 0) {
      return Math.min(1, Math.max(0, (d.readPages ?? 0) / (d.totalPages ?? 1)));
    }
    const available = (d.issues ?? []).filter((i) => i.publication?.file && i.publication.file.availability !== 'missing');
    if (!available.length) {
      return 0;
    }
    const read = available.filter((i) => i.progress?.isRead).length;
    return read / available.length;
  });

  protected readonly percent = computed(() => Math.round((this.fraction() ?? 0) * 100));
  protected readonly readLabelKey = computed(() => {
    const f = this.fraction();
    return f !== null && f > 0 ? 'reading.continueTitle' : 'publication.read';
  });

  /** Онлайн — сразу в читалку (следующий непрочитанный или первый выпуск); офлайн/без детали — на страницу серии. */
  protected readonly readLink = computed(() => {
    const id = this.seriesId();
    const d = this.online() ? this.detail() : null;
    if (d) {
      const issues = d.issues ?? [];
      const target =
        (d.nextUnreadFileId
          ? issues.find((i) => i.publication?.file?.id === d.nextUnreadFileId)
          : undefined) ??
        issues.find((i) => i.publication?.file?.id && i.publication.file.availability !== 'missing');
      const file = target?.publication?.file;
      const pubId = target?.publication?.id;
      if (file?.id) {
        const link = readerLink(file.id, file.format, pubId, this.router.url);
        if (link) {
          return link;
        }
      }
    }
    return { commands: ['/comics', 'series', id], queryParams: this.returnQueryParams() };
  });

  protected returnQueryParams(): Record<string, string> {
    const returnTo = internalReturnTo(this.router.url);
    return returnTo ? { returnTo } : {};
  }

}
