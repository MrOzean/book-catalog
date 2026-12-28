import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzBadgeComponent } from 'ng-zorro-antd/badge';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputModule } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzModalModule } from 'ng-zorro-antd/modal';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { SmartListsStore } from '@app/services/reading/shelves.service';
import { SearchInput } from '@app/ui/search-input/search-input';
import { Select } from '@app/ui/select/select';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { ComicFilterControl } from '../comic-filter-control/comic-filter-control';
import { ComicsPrefs, type ComicQuickFilterKey } from '../../comics-prefs';
import {
  defaultComicsSort,
  ruleFromComicsQuery,
  type ComicsGroup,
  type ComicsQuery,
  type ComicsSortOrder,
} from '../../comics-query';

interface SortOption {
  value: string;
  labelKey: string;
}

const SERIES_SORT_OPTIONS: readonly SortOption[] = [
  { value: 'name:asc', labelKey: 'comics.sort.nameAsc' },
  { value: 'name:desc', labelKey: 'comics.sort.nameDesc' },
  { value: 'startingYear:desc', labelKey: 'comics.sort.startingYearDesc' },
  { value: 'startingYear:asc', labelKey: 'comics.sort.startingYearAsc' },
  { value: 'updatedAt:desc', labelKey: 'comics.sort.updatedAtDesc' },
  { value: 'updatedAt:asc', labelKey: 'comics.sort.updatedAtAsc' },
];

const ISSUES_SORT_OPTIONS: readonly SortOption[] = [
  { value: 'title:asc', labelKey: 'comics.sort.titleAsc' },
  { value: 'title:desc', labelKey: 'comics.sort.titleDesc' },
  { value: 'createdAt:desc', labelKey: 'comics.sort.createdAtDesc' },
  { value: 'createdAt:asc', labelKey: 'comics.sort.createdAtAsc' },
];

/** Поиск, переключатели режима, сортировка и настраиваемые быстрые фильтры комиксов. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comic-toolbar',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzBadgeComponent,
    NzButtonComponent,
    NzIconDirective,
    NzInputModule,
    NzModalModule,
    NzOptionComponent,
    NzSelectComponent,
    ComicFilterControl,
    SearchInput,
    Select,
    RadioGroup,
  ],
  templateUrl: './comic-toolbar.html',
  styleUrl: './comic-toolbar.scss',
})
export class ComicToolbar {
  private readonly prefs = inject(ComicsPrefs);
  private readonly device = inject(DeviceService);
  private readonly auth = inject(AuthStore);
  private readonly smartLists = inject(SmartListsStore);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);

  readonly query = input.required<ComicsQuery>();
  readonly activeFilterCount = input(0);
  readonly libraries = input<catalog_Library[]>([]);
  readonly yearRangeMode = input(false);

  readonly filtersChange = output<Partial<ComicsQuery>>();
  readonly yearRangeModeChange = output<boolean>();
  readonly openFilters = output<void>();
  readonly openPanel = output<void>();

  protected readonly canSaveList = computed(() => this.auth.state() === 'authenticated');
  protected readonly saveOpen = signal(false);
  protected readonly savingList = signal(false);
  protected saveName = '';

  protected readonly quickFilters = computed(() => this.prefs.quickFilters());
  protected readonly compactPanel = computed(() => this.prefs.compactPanel());
  /** Телефон + компактная панель: сортировка — иконка-кнопка с модалкой. */
  protected readonly sortAsButton = computed(
    () => this.device.formFactor === 'mobile' && this.compactPanel(),
  );
  protected readonly sortOpen = signal(false);
  /** Телефон + компактная панель: выбор группировки — иконка-кнопка с модалкой. */
  protected readonly groupAsButton = computed(
    () => this.device.formFactor === 'mobile' && this.compactPanel(),
  );
  protected readonly groupOpen = signal(false);

  protected readonly groupOptions = computed(() => {
    const current = this.query().group;
    return [
      { value: 'none' as ComicsGroup, labelKey: 'comics.group.none', active: current === 'none' },
      { value: 'folder' as ComicsGroup, labelKey: 'comics.group.folder', active: current === 'folder' },
      { value: 'publisher' as ComicsGroup, labelKey: 'comics.group.publisher', active: current === 'publisher' },
    ];
  });

  protected readonly sortOptions = computed<readonly SortOption[]>(() => {
    const query = this.query();
    const base = query.view === 'series' ? SERIES_SORT_OPTIONS : ISSUES_SORT_OPTIONS;
    return query.search
      ? [{ value: 'relevance:desc', labelKey: 'comics.sort.relevance' }, ...base]
      : base;
  });

  protected readonly sortValue = computed(() => {
    const query = this.query();
    const sort = query.sort || defaultComicsSort(query.view, query.search);
    const order: ComicsSortOrder = sort === 'relevance' ? 'desc' : query.order;
    return `${sort}:${order}`;
  });

  /** Сентинел над тулбаром: его уход вверх = тулбар «прилип», нужна тень. */
  private readonly toolbarSentinel = viewChild<ElementRef<HTMLElement>>('toolbarSentinel');
  protected readonly toolbarStuck = signal(false);

  constructor() {
    effect((onCleanup) => {
      const el = this.toolbarSentinel()?.nativeElement;
      if (!el || typeof IntersectionObserver === 'undefined') {
        return;
      }
      const observer = new IntersectionObserver((entries) => {
        this.toolbarStuck.set(!entries.some((entry) => entry.isIntersecting));
      });
      observer.observe(el);
      onCleanup(() => observer.disconnect());
    });
  }

  protected isSelectFilter(key: ComicQuickFilterKey): boolean {
    return key === 'library' || key === 'readingStatus' || key === 'seriesStatus' || key === 'readingDirection' || key === 'issueKind';
  }

  protected isSuggestFilter(key: ComicQuickFilterKey): boolean {
    return !this.isSelectFilter(key) && !['medium', 'year', 'hideRead', 'specialOnly'].includes(key);
  }

  protected onSearch(value: string): void {
    const search = value.trim();
    if (search !== this.query().search) {
      // Сбрасываем явную сортировку, чтобы текстовый запрос ранжировался по релевантности.
      this.filtersChange.emit({ search, sort: '', page: 1 });
    }
  }

  protected onGroupChange(group: ComicsGroup): void {
    if (group !== this.query().group) {
      this.filtersChange.emit({ group, folder: '', emptyPublisher: false, page: 1 });
    }
  }

  protected onGroupPick(group: ComicsGroup): void {
    this.groupOpen.set(false);
    this.onGroupChange(group);
  }

  protected onSortChange(value: string): void {
    const [sort, order] = value.split(':');
    if (value !== this.sortValue()) {
      this.filtersChange.emit({ sort, order: order as ComicsSortOrder, page: 1 });
    }
  }

  protected onSortPick(value: string): void {
    this.sortOpen.set(false);
    this.onSortChange(value);
  }

  protected openSaveList(): void {
    if (!this.canSaveList()) return;
    this.saveName = this.query().search;
    this.saveOpen.set(true);
  }

  protected async saveList(): Promise<void> {
    const name = this.saveName.trim() || this.query().search.trim();
    if (!name || this.savingList()) return;
    this.savingList.set(true);
    const created = await this.smartLists.create(name, ruleFromComicsQuery(this.query()));
    this.savingList.set(false);
    this.saveOpen.set(false);
    if (created) {
      this.message.success(this.transloco.translate('reading.smartLists.saved'));
    }
  }
}
