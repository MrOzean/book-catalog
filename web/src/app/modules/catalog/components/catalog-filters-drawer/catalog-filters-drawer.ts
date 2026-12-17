import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import type { NzTreeNodeOptions } from 'ng-zorro-antd/tree';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import {
  LanguageOption,
  PublicationFilterPatch,
} from '@app/services/publication-filters/publication-filters';
import { PublicationFilterControl } from '@app/ui/publication-filters/publication-filter-control/publication-filter-control';
import { CatalogParamsPatch, CatalogQuery, RESET_CATALOG_FILTERS_PATCH } from '../../catalog-query';
import { QuickFilterKey } from '../../catalog-prefs';

/** Дровер со всеми фильтрами; изменения применяются сразу через URL. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-catalog-filters-drawer',
  imports: [
    NgTemplateOutlet,
    TranslocoPipe,
    NzButtonComponent,
    NzDrawerModule,
    PublicationFilterControl,
  ],
  templateUrl: './catalog-filters-drawer.html',
  styleUrl: './catalog-filters-drawer.scss',
})
export class CatalogFiltersDrawer {
  readonly open = input(false);
  readonly query = input.required<CatalogQuery>();
  readonly activeFilterCount = input(0);
  readonly offline = input(false);
  readonly libraries = input<catalog_Library[]>([]);
  readonly languageOptions = input<LanguageOption[]>([]);
  readonly genreNodes = input<NzTreeNodeOptions[]>([]);
  readonly facetLibraryId = input('');
  readonly offlineAuthors = input<string[]>([]);
  readonly yearRangeMode = input(false);

  readonly openChange = output<boolean>();
  readonly paramsChange = output<CatalogParamsPatch>();
  readonly yearRangeModeChange = output<boolean>();

  protected readonly mainFilters: readonly QuickFilterKey[] = [
    'library',
    'availability',
    'language',
    'format',
    'hideDuplicates',
    'hideRead',
    'readingStatus',
  ];
  protected readonly metadataFilters: readonly QuickFilterKey[] = [
    'author',
    'series',
    'genre',
    'keyword',
    'isbn',
  ];
  protected readonly parameterFilters: readonly QuickFilterKey[] = ['year', 'rating'];

  protected resetAllFilters(): void {
    this.paramsChange.emit({ ...RESET_CATALOG_FILTERS_PATCH });
  }

  /** Смена фильтра сбрасывает страницу каталога. */
  protected onFiltersChange(patch: PublicationFilterPatch): void {
    this.paramsChange.emit({ ...patch, page: null });
  }
}
