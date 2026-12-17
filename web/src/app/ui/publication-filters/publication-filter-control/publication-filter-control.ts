import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputNumberComponent } from 'ng-zorro-antd/input-number';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import type { NzTreeNodeOptions } from 'ng-zorro-antd/tree';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import {
  LanguageOption,
  PublicationFilterKey,
  PublicationFilterPatch,
  PublicationFilters,
} from '@app/services/publication-filters/publication-filters';
import { GenreSelect } from '@app/ui/genre-select/genre-select';
import { NumberInput } from '@app/ui/number-input/number-input';
import { Select } from '@app/ui/select/select';
import { SuggestInput } from '@app/ui/suggest-input/suggest-input';

/** Один контрол фильтра публикаций; общий для каталога и умных списков. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-publication-filter-control',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzIconDirective,
    NzInputNumberComponent,
    NzOptionComponent,
    NzSelectComponent,
    GenreSelect,
    NumberInput,
    Select,
    SuggestInput,
  ],
  templateUrl: './publication-filter-control.html',
  styleUrl: './publication-filter-control.scss',
  host: {
    '[class.filter-control--toolbar]': 'placement() === "toolbar"',
  },
})
export class PublicationFilterControl {
  readonly kind = input.required<PublicationFilterKey>();
  readonly filters = input.required<PublicationFilters>();
  readonly placement = input<'toolbar' | 'drawer' | 'form'>('drawer');
  readonly offline = input(false);
  readonly libraries = input<catalog_Library[]>([]);
  readonly languageOptions = input<LanguageOption[]>([]);
  readonly genreNodes = input<NzTreeNodeOptions[]>([]);
  readonly facetLibraryId = input('');
  readonly offlineAuthors = input<string[]>([]);
  readonly yearRangeMode = input(false);

  readonly filtersChange = output<PublicationFilterPatch>();
  readonly yearRangeModeChange = output<boolean>();

  protected readonly anyRating = '';
  protected readonly ratingMinValue = computed(() => this.filters().ratingMin || this.anyRating);
  protected readonly ratingMinOptions: readonly number[] = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];
  protected readonly yearMinValue = computed(() => this.filters().yearMin || null);
  protected readonly yearMaxValue = computed(() => this.filters().yearMax || null);
  // Разошедшийся диапазон из старой ссылки в exact-инпут не подставляем.
  protected readonly yearExactValue = computed(() => {
    const { yearMin, yearMax } = this.filters();
    return yearMin > 0 && yearMin === yearMax ? yearMin : null;
  });

  private emit(patch: PublicationFilterPatch): void {
    this.filtersChange.emit(patch);
  }

  private updateListParam(key: string, values: string[], current: string[]): void {
    if (
      values.length === current.length &&
      values.every((value, index) => value === current[index])
    ) {
      return;
    }
    this.emit({ [key]: values.length ? values : null });
  }

  protected onLibraryChange(values: string[]): void {
    this.updateListParam('libraryId', values, this.filters().libraryIds);
  }

  protected onFormatChange(values: string[]): void {
    this.updateListParam('format', values, this.filters().formats);
  }

  protected onAvailabilityChange(value: string): void {
    this.emit({ availability: value || null });
  }

  protected onAuthorChange(values: string[]): void {
    this.updateListParam('author', values, this.filters().authors);
  }

  protected onSeriesChange(values: string[]): void {
    this.updateListParam('series', values, this.filters().series);
  }

  protected onLanguageChange(values: string[]): void {
    this.updateListParam('language', values, this.filters().languages);
  }

  protected onKeywordChange(values: string[]): void {
    this.updateListParam('keyword', values, this.filters().keywords);
  }

  protected onIsbnChange(values: string[]): void {
    this.updateListParam('isbn', values, this.filters().isbns);
  }

  protected onGenreChange(values: string[] | null): void {
    this.updateListParam('genre', values ?? [], this.filters().genres);
  }

  // Точный год: обе границы диапазона ставим в одно значение, пустой ввод
  // снимает фильтр целиком.
  protected onExactYearChange(value: number | null): void {
    const year = value ?? 0;
    const filters = this.filters();
    if (year === filters.yearMin && year === filters.yearMax) {
      return;
    }
    this.emit({ yearMin: year > 0 ? year : null, yearMax: year > 0 ? year : null });
  }

  // Сдвиг одной границы подтягивает другую: backend отклоняет yearMin > yearMax.
  protected onYearMinChange(value: number | null): void {
    const yearMin = value ?? 0;
    const filters = this.filters();
    if (yearMin === filters.yearMin) {
      return;
    }
    const patch: PublicationFilterPatch = { yearMin: yearMin > 0 ? yearMin : null };
    if (yearMin > 0 && filters.yearMax > 0 && yearMin > filters.yearMax) {
      patch['yearMax'] = yearMin;
    }
    this.emit(patch);
  }

  protected onYearMaxChange(value: number | null): void {
    const yearMax = value ?? 0;
    const filters = this.filters();
    if (yearMax === filters.yearMax) {
      return;
    }
    const patch: PublicationFilterPatch = { yearMax: yearMax > 0 ? yearMax : null };
    if (yearMax > 0 && filters.yearMin > 0 && yearMax < filters.yearMin) {
      patch['yearMin'] = yearMax;
    }
    this.emit(patch);
  }

  protected onRatingMinChange(value: number | ''): void {
    const ratingMin = value === '' ? 0 : value;
    if (ratingMin !== this.filters().ratingMin) {
      this.emit({ ratingMin: ratingMin > 0 ? ratingMin : null });
    }
  }

  protected onHideDuplicatesChange(checked: boolean): void {
    this.emit({ hideDuplicates: checked ? true : null });
  }

  protected onHideReadChange(checked: boolean): void {
    this.emit({ hideRead: checked ? true : null });
  }

  protected onReadingStatusChange(values: string[]): void {
    this.updateListParam('readingStatus', values ?? [], this.filters().readingStatuses);
  }
}
