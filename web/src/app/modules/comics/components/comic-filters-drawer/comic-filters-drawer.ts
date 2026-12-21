import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzBadgeModule } from 'ng-zorro-antd/badge';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzInputNumberComponent } from 'ng-zorro-antd/input-number';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { NumberInput } from '@app/ui/number-input/number-input';
import { Select } from '@app/ui/select/select';
import { SuggestInput, type ComicSuggestField } from '@app/ui/suggest-input/suggest-input';
import {
  COMIC_LIST_FILTER_MAP,
  ComicListFilterKey,
  ComicListParamKey,
  ComicsQuery,
  ComicsView,
  resetComicsFiltersPatch
} from '../../comics-query';

interface ComicSuggestFilter {
  paramKey: ComicListParamKey;
  field: ComicSuggestField;
}

/** Дровер фильтров комиксов: изменения применяются сразу через URL. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comic-filters-drawer',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzBadgeModule,
    NzButtonComponent,
    NzCheckboxComponent,
    NzDrawerModule,
    NzInputNumberComponent,
    NzOptionComponent,
    NzSelectComponent,
    NumberInput,
    Select,
    SuggestInput
  ],
  templateUrl: './comic-filters-drawer.html',
  styleUrl: './comic-filters-drawer.scss'
})
export class ComicFiltersDrawer {
  readonly open = input(false);
  readonly view = input<ComicsView>('series');
  readonly query = input.required<ComicsQuery>();
  readonly activeFilterCount = input(0);
  readonly libraries = input<catalog_Library[]>([]);

  readonly openChange = output<boolean>();
  readonly filtersChange = output<Partial<ComicsQuery>>();

  protected readonly facetLibraryId = computed(() => this.query().libraryId);
  protected readonly creditActiveCount = computed(() =>
    this.creditFilters.reduce((sum, item) => sum + (this.query()[COMIC_LIST_FILTER_MAP[item.paramKey]].length > 0 ? 1 : 0), 0)
  );

  protected readonly metadataFilters: readonly ComicSuggestFilter[] = [
    { paramKey: 'publisher', field: 'comicPublishers' },
    { paramKey: 'imprint', field: 'comicImprints' },
    { paramKey: 'ageRating', field: 'comicAgeRatings' },
    { paramKey: 'comicFormat', field: 'comicFormats' },
    { paramKey: 'storyArc', field: 'comicStoryArcs' }
  ];

  protected readonly creditFilters: readonly ComicSuggestFilter[] = [
    { paramKey: 'writer', field: 'comicWriters' },
    { paramKey: 'artist', field: 'comicArtists' },
    { paramKey: 'inker', field: 'comicInkers' },
    { paramKey: 'colorist', field: 'comicColorists' },
    { paramKey: 'letterer', field: 'comicLetterers' },
    { paramKey: 'editor', field: 'comicEditors' },
    { paramKey: 'translator', field: 'comicTranslators' },
    { paramKey: 'character', field: 'comicCharacters' },
    { paramKey: 'team', field: 'comicTeams' },
    { paramKey: 'location', field: 'comicLocations' }
  ];

  protected stateKeyOf(paramKey: ComicListParamKey): ComicListFilterKey {
    return COMIC_LIST_FILTER_MAP[paramKey];
  }

  protected valuesOf(key: ComicListFilterKey): string[] {
    return this.query()[key];
  }

  protected onValuesChange(key: ComicListFilterKey, values: string[]): void {
    this.filtersChange.emit({ [key]: values, page: 1 } as Partial<ComicsQuery>);
  }

  protected onLibraryChange(libraryId: string | null): void {
    this.filtersChange.emit({ libraryId: libraryId ?? '', page: 1 });
  }

  protected onYearChange(bound: 'yearMin' | 'yearMax', value: number | null): void {
    const year = value && value > 0 ? Math.floor(value) : 0;
    this.filtersChange.emit({ [bound]: year, page: 1 } as Partial<ComicsQuery>);
  }

  protected resetAllFilters(): void {
    this.filtersChange.emit(resetComicsFiltersPatch());
  }
}
