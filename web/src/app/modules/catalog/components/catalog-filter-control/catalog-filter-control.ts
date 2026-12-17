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
import { NumberInput } from '@app/ui/number-input/number-input';
import { Select } from '@app/ui/select/select';
import { SuggestInput } from '@app/ui/suggest-input/suggest-input';
import { CatalogParamsPatch, CatalogQuery } from '../../catalog-query';
import { QuickFilterKey } from '../../catalog-prefs';
import { GenreSelect } from '../genre-select/genre-select';

export interface CatalogLanguageOption {
  code: string;
  label: string;
}

/** Один фильтр каталога; используется и на тулбаре, и в дровере. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-catalog-filter-control',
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
  templateUrl: './catalog-filter-control.html',
  styleUrl: './catalog-filter-control.scss',
  host: {
    '[class.filter-control--toolbar]': 'placement() === "toolbar"',
  },
})
export class CatalogFilterControl {
  readonly kind = input.required<QuickFilterKey>();
  readonly query = input.required<CatalogQuery>();
  readonly placement = input<'toolbar' | 'drawer'>('drawer');
  readonly offline = input(false);
  readonly libraries = input<catalog_Library[]>([]);
  readonly languageOptions = input<CatalogLanguageOption[]>([]);
  readonly genreNodes = input<NzTreeNodeOptions[]>([]);
  readonly facetLibraryId = input('');
  readonly offlineAuthors = input<string[]>([]);
  readonly yearRangeMode = input(false);

  readonly paramsChange = output<CatalogParamsPatch>();
  readonly yearRangeModeChange = output<boolean>();

  protected readonly anyRating = '';
  protected readonly ratingMinValue = computed(() => this.query().ratingMin || this.anyRating);
  protected readonly ratingMinOptions: readonly number[] = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];
  protected readonly yearMinValue = computed(() => this.query().yearMin || null);
  protected readonly yearMaxValue = computed(() => this.query().yearMax || null);
  // Разошедшийся диапазон из старой ссылки в exact-инпут не подставляем.
  protected readonly yearExactValue = computed(() => {
    const { yearMin, yearMax } = this.query();
    return yearMin > 0 && yearMin === yearMax ? yearMin : null;
  });

  private emit(patch: CatalogParamsPatch): void {
    this.paramsChange.emit({ ...patch, page: null });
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
    this.updateListParam('libraryId', values, this.query().libraryIds);
  }

  protected onFormatChange(values: string[]): void {
    this.updateListParam('format', values, this.query().formats);
  }

  protected onAvailabilityChange(value: string): void {
    this.emit({ availability: value || null });
  }

  protected onAuthorChange(values: string[]): void {
    this.updateListParam('author', values, this.query().authors);
  }

  protected onSeriesChange(values: string[]): void {
    this.updateListParam('series', values, this.query().series);
  }

  protected onLanguageChange(values: string[]): void {
    this.updateListParam('language', values, this.query().languages);
  }

  protected onKeywordChange(values: string[]): void {
    this.updateListParam('keyword', values, this.query().keywords);
  }

  protected onIsbnChange(values: string[]): void {
    this.updateListParam('isbn', values, this.query().isbns);
  }

  protected onGenreChange(values: string[] | null): void {
    this.updateListParam('genre', values ?? [], this.query().genres);
  }

  // Точный год: обе границы диапазона ставим в одно значение, пустой ввод
  // снимает фильтр целиком.
  protected onExactYearChange(value: number | null): void {
    const year = value ?? 0;
    const query = this.query();
    if (year === query.yearMin && year === query.yearMax) {
      return;
    }
    this.emit({ yearMin: year > 0 ? year : null, yearMax: year > 0 ? year : null });
  }

  // Сдвиг одной границы подтягивает другую: backend отклоняет yearMin > yearMax.
  protected onYearMinChange(value: number | null): void {
    const yearMin = value ?? 0;
    if (yearMin === this.query().yearMin) {
      return;
    }
    const patch: CatalogParamsPatch = { yearMin: yearMin > 0 ? yearMin : null };
    if (yearMin > 0 && this.query().yearMax > 0 && yearMin > this.query().yearMax) {
      patch['yearMax'] = yearMin;
    }
    this.emit(patch);
  }

  protected onYearMaxChange(value: number | null): void {
    const yearMax = value ?? 0;
    if (yearMax === this.query().yearMax) {
      return;
    }
    const patch: CatalogParamsPatch = { yearMax: yearMax > 0 ? yearMax : null };
    if (yearMax > 0 && this.query().yearMin > 0 && yearMax < this.query().yearMin) {
      patch['yearMin'] = yearMax;
    }
    this.emit(patch);
  }

  protected onRatingMinChange(value: number | ''): void {
    const ratingMin = value === '' ? 0 : value;
    if (ratingMin !== this.query().ratingMin) {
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
    this.updateListParam('readingStatus', values ?? [], this.query().readingStatuses);
  }
}
