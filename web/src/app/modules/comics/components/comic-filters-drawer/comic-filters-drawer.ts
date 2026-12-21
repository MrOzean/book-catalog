import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { ComicFilterControl } from '../comic-filter-control/comic-filter-control';
import type { ComicQuickFilterKey } from '../../comics-prefs';
import {
  type ComicsQuery,
  type ComicsView,
  resetComicsFiltersPatch
} from '../../comics-query';

/** Дровер фильтров комиксов: изменения применяются сразу через URL. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comic-filters-drawer',
  imports: [TranslocoPipe, NzButtonComponent, NzDrawerModule, ComicFilterControl],
  templateUrl: './comic-filters-drawer.html',
  styleUrl: './comic-filters-drawer.scss'
})
export class ComicFiltersDrawer {
  readonly open = input(false);
  readonly view = input<ComicsView>('series');
  readonly query = input.required<ComicsQuery>();
  readonly activeFilterCount = input(0);
  readonly libraries = input<catalog_Library[]>([]);
  readonly yearRangeMode = input(false);

  readonly openChange = output<boolean>();
  readonly filtersChange = output<Partial<ComicsQuery>>();
  readonly yearRangeModeChange = output<boolean>();

  protected readonly metadataFilters: readonly ComicQuickFilterKey[] = [
    'publisher',
    'imprint',
    'ageRating',
    'comicFormat',
    'storyArc',
    'readingDirection',
    'issueKind',
  ];

  protected readonly creditFilters: readonly ComicQuickFilterKey[] = [
    'writer',
    'artist',
    'inker',
    'colorist',
    'letterer',
    'editor',
    'translator',
    'character',
    'team',
    'location',
  ];

  protected resetAllFilters(): void {
    this.filtersChange.emit(resetComicsFiltersPatch());
  }
}
