import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

import type { NzTreeNodeOptions } from 'ng-zorro-antd/tree';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import {
  LanguageOption,
  PublicationFilterKey,
  PublicationFilterPatch,
  PublicationFilters,
} from '@app/services/publication-filters/publication-filters';
import { PublicationFilterControl } from '../publication-filter-control/publication-filter-control';

/**
 * Подмножество контролов фильтров публикаций в адаптивной сетке.
 * Состав и порядок задаёт потребитель (форма умного списка, группы дровера).
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-publication-filter-fields',
  imports: [PublicationFilterControl],
  templateUrl: './publication-filter-fields.html',
  styleUrl: './publication-filter-fields.scss',
})
export class PublicationFilterFields {
  readonly kinds = input.required<readonly PublicationFilterKey[]>();
  readonly filters = input.required<PublicationFilters>();
  readonly placement = input<'toolbar' | 'drawer' | 'form'>('form');
  readonly offline = input(false);
  readonly libraries = input<catalog_Library[]>([]);
  readonly languageOptions = input<LanguageOption[]>([]);
  readonly genreNodes = input<NzTreeNodeOptions[]>([]);
  readonly facetLibraryId = input('');
  readonly offlineAuthors = input<string[]>([]);
  readonly yearRangeMode = input(false);

  readonly filtersChange = output<PublicationFilterPatch>();
  readonly yearRangeModeChange = output<boolean>();
}
