import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import type { catalog_ComicSeriesIssue } from '@app/api/generated/models/catalog_ComicSeriesIssue';
import { formatBytes } from '@app/services/format';
import { AddToShelf } from '@app/ui/add-to-shelf/add-to-shelf';
import { Cover } from '@app/ui/cover/cover';
import { SaveOfflineButton } from '@app/ui/save-offline-button/save-offline-button';
import { readerLink } from '@app/modules/reader/readable-formats';

/**
 * Строка выпуска на странице серии. Стабильный DOM в обоих режимах:
 * переключение «выбор» меняет только класс хоста (CSS показывает оверлей
 * выбора и прячет кнопку сохранения), а не пересоздаёт карточку — иначе
 * сотня строк со съёмом/монтированием bc-cover давала секундную перерисовку.
 * Состояние выбран — примитивный input: при тапе перерисовываются только
 * затронутые строки, а не весь список.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comic-series-issue-row',
  imports: [
    RouterLink,
    TranslocoPipe,
    NzIconDirective,
    NzTagComponent,
    AddToShelf,
    Cover,
    SaveOfflineButton,
  ],
  templateUrl: './comic-series-issue-row.html',
  styleUrl: './comic-series-issue-row.scss',
  host: {
    class: 'series__issue-row-host',
    '[class.series__issue-row-host--selecting]': 'selecting()',
    '[class.series__issue-row-host--on]': 'selected()',
  },
})
export class ComicSeriesIssueRow {
  private readonly router = inject(Router);

  readonly issue = input.required<catalog_ComicSeriesIssue>();
  /** Подпись выпуска (глава/том+номер) — считается родителем с transloco. */
  readonly label = input.required<string>();
  readonly selected = input(false);
  readonly selecting = input(false);
  readonly pick = output<void>();

  /** Ссылка в читалку; null — файл недоступен (missing). */
  protected readonly link = computed(() => {
    const publication = this.issue().publication;
    const file = publication?.file;
    return file && file.availability !== 'missing'
      ? readerLink(file.id, file.format, publication?.id, this.router.url)
      : null;
  });

  protected readonly formatBytes = formatBytes;
}
