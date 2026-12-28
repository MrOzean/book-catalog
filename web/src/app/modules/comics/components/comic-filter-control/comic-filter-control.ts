import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputNumberComponent } from 'ng-zorro-antd/input-number';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { LIBRARY_KIND_COMICS } from '@app/services/library-kind';
import { NumberInput } from '@app/ui/number-input/number-input';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { Select } from '@app/ui/select/select';
import { SuggestInput } from '@app/ui/suggest-input/suggest-input';
import type { ComicQuickFilterKey } from '../../comics-prefs';
import {
  COMIC_LIST_FILTER_MAP,
  COMIC_SUGGEST_FIELD_MAP,
  type ComicListFilterKey,
  type ComicListParamKey,
  type ComicMedium,
  type ComicSeriesStatus,
  type ComicsQuery,
  type ComicsView,
} from '../../comics-query';

const ISSUE_KINDS = ['regular', 'special', 'annual', 'one_shot', 'tpb', 'omnibus', 'extra', 'artbook'] as const;

/** Один контрол фильтра комиксов; общий для панели и дровера фильтров. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comic-filter-control',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzIconDirective,
    NzInputNumberComponent,
    NzOptionComponent,
    NzSelectComponent,
    NumberInput,
    RadioGroup,
    Select,
    SuggestInput,
  ],
  templateUrl: './comic-filter-control.html',
  styleUrl: './comic-filter-control.scss',
  host: {
    '[class.filter-control--toolbar]': 'placement() === "toolbar"',
  },
})
export class ComicFilterControl {
  readonly kind = input.required<ComicQuickFilterKey>();
  readonly query = input.required<ComicsQuery>();
  readonly placement = input<'toolbar' | 'drawer'>('drawer');
  readonly libraries = input<catalog_Library[]>([]);
  readonly view = input<ComicsView>('series');
  readonly yearRangeMode = input(false);

  readonly filtersChange = output<Partial<ComicsQuery>>();
  readonly yearRangeModeChange = output<boolean>();

  protected readonly issueKinds = ISSUE_KINDS;
  protected readonly comicLibraries = computed(() =>
    this.libraries().filter((library) => library.kind === LIBRARY_KIND_COMICS),
  );

  /** Поле автодополнения ComicInfo для текущего фильтра (null — не suggest-контрол). */
  protected readonly suggestField = computed(
    () => COMIC_SUGGEST_FIELD_MAP[this.kind() as ComicListParamKey] ?? null,
  );
  private readonly listStateKey = computed(
    () => COMIC_LIST_FILTER_MAP[this.kind() as ComicListParamKey] ?? null,
  );
  protected readonly listValues = computed(() => {
    const key = this.listStateKey();
    return key ? this.query()[key] : [];
  });

  protected readonly yearMinValue = computed(() => this.query().yearMin || null);
  protected readonly yearMaxValue = computed(() => this.query().yearMax || null);
  // Разошедшийся диапазон из старой ссылки в exact-инпут не подставляем.
  protected readonly yearExactValue = computed(() => {
    const { yearMin, yearMax } = this.query();
    return yearMin > 0 && yearMin === yearMax ? yearMin : null;
  });

  protected onListValuesChange(values: string[]): void {
    const key: ComicListFilterKey | null = this.listStateKey();
    if (!key) {
      return;
    }
    this.filtersChange.emit({ [key]: values, page: 1 } as Partial<ComicsQuery>);
  }

  protected onLibraryChange(libraryId: string | null): void {
    const next = libraryId ?? '';
    if (next !== this.query().libraryId) {
      this.filtersChange.emit({ libraryId: next, page: 1 });
    }
  }

  protected onMediumChange(medium: string): void {
    const next: ComicMedium = medium === 'comic' || medium === 'manga' ? medium : '';
    if (next !== this.query().medium) {
      this.filtersChange.emit({ medium: next, page: 1 });
    }
  }

  protected onSeriesStatusChange(raw: string | null): void {
    const next: ComicSeriesStatus =
      raw === 'want' || raw === 'reading' || raw === 'done' ? raw : '';
    if (next !== this.query().seriesStatus) {
      this.filtersChange.emit({ seriesStatus: next, page: 1 });
    }
  }

  protected onReadingStatusesChange(readingStatuses: string[]): void {
    this.filtersChange.emit({
      readingStatuses: readingStatuses as ComicsQuery['readingStatuses'],
      page: 1,
    });
  }

  protected onHideReadChange(hideRead: boolean): void {
    this.filtersChange.emit({ hideRead, page: 1 });
  }

  protected onSpecialOnlyChange(specialOnly: boolean): void {
    this.filtersChange.emit({ specialOnly, page: 1 });
  }

  // Точный год: обе границы диапазона ставим в одно значение, пустой ввод
  // снимает фильтр целиком.
  protected onExactYearChange(value: number | null): void {
    const year = value && value > 0 ? Math.floor(value) : 0;
    const query = this.query();
    if (year === query.yearMin && year === query.yearMax) {
      return;
    }
    this.filtersChange.emit({ yearMin: year, yearMax: year, page: 1 });
  }

  // Сдвиг одной границы подтягивает другую: backend отклоняет yearMin > yearMax.
  protected onYearMinChange(value: number | null): void {
    const yearMin = value && value > 0 ? Math.floor(value) : 0;
    const query = this.query();
    if (yearMin === query.yearMin) {
      return;
    }
    const patch: Partial<ComicsQuery> = { yearMin, page: 1 };
    if (yearMin > 0 && query.yearMax > 0 && yearMin > query.yearMax) {
      patch.yearMax = yearMin;
    }
    this.filtersChange.emit(patch);
  }

  protected onYearMaxChange(value: number | null): void {
    const yearMax = value && value > 0 ? Math.floor(value) : 0;
    const query = this.query();
    if (yearMax === query.yearMax) {
      return;
    }
    const patch: Partial<ComicsQuery> = { yearMax, page: 1 };
    if (yearMax > 0 && query.yearMin > 0 && yearMax < query.yearMin) {
      patch.yearMin = yearMax;
    }
    this.filtersChange.emit(patch);
  }
}
