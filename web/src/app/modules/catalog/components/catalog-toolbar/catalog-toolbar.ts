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
import type { NzTreeNodeOptions } from 'ng-zorro-antd/tree';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import {
  LanguageOption,
  PublicationFilterPatch,
} from '@app/services/publication-filters/publication-filters';
import { SmartListsStore } from '@app/services/reading/shelves.service';
import { ruleFromCatalogQuery } from '@app/services/reading/smart-list-rule';
import { PublicationFilterControl } from '@app/ui/publication-filters/publication-filter-control/publication-filter-control';
import { SearchInput } from '@app/ui/search-input/search-input';
import { Select } from '@app/ui/select/select';
import { CatalogParamsPatch, CatalogQuery } from '../../catalog-query';
import { CatalogPrefs, QuickFilterKey } from '../../catalog-prefs';

const SORT_OPTIONS = [
  { value: 'relevance:desc', labelKey: 'catalog.sort.relevance' },
  { value: 'title:asc', labelKey: 'catalog.sort.titleAsc' },
  { value: 'title:desc', labelKey: 'catalog.sort.titleDesc' },
  { value: 'createdAt:desc', labelKey: 'catalog.sort.newest' },
  { value: 'createdAt:asc', labelKey: 'catalog.sort.oldest' },
] as const;

/** Поиск, сортировка и настраиваемые быстрые фильтры каталога. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-catalog-toolbar',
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
    SearchInput,
    Select,
    PublicationFilterControl,
  ],
  templateUrl: './catalog-toolbar.html',
  styleUrl: './catalog-toolbar.scss',
})
export class CatalogToolbar {
  private readonly prefs = inject(CatalogPrefs);
  private readonly device = inject(DeviceService);
  private readonly auth = inject(AuthStore);
  private readonly smartLists = inject(SmartListsStore);
  private readonly message = inject(NzMessageService);

  protected readonly canSaveList = computed(() => this.auth.state() === 'authenticated');
  protected readonly saveOpen = signal(false);
  protected readonly savingList = signal(false);
  protected saveName = '';

  readonly query = input.required<CatalogQuery>();
  readonly activeFilterCount = input(0);
  readonly offline = input(false);
  readonly libraries = input<catalog_Library[]>([]);
  readonly languageOptions = input<LanguageOption[]>([]);
  readonly genreNodes = input<NzTreeNodeOptions[]>([]);
  readonly facetLibraryId = input('');
  readonly offlineAuthors = input<string[]>([]);
  readonly yearRangeMode = input(false);

  readonly paramsChange = output<CatalogParamsPatch>();
  readonly yearRangeModeChange = output<boolean>();
  readonly openFilters = output<void>();
  readonly openPanel = output<void>();

  protected readonly sortOptions = SORT_OPTIONS;
  protected readonly quickFilters = computed(() => this.prefs.quickFilters());
  protected readonly compactPanel = computed(() => this.prefs.compactPanel());
  protected readonly sortValue = computed(() => `${this.query().sort}:${this.query().order}`);
  /** Телефон + компактная панель: сортировка — иконка-кнопка с модалкой. */
  protected readonly sortAsButton = computed(
    () => this.device.formFactor === 'mobile' && this.compactPanel(),
  );
  protected readonly sortOpen = signal(false);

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

  protected isSelectFilter(key: QuickFilterKey): boolean {
    return ['library', 'format', 'availability', 'language', 'genre', 'rating', 'readingStatus'].includes(key);
  }

  protected isSuggestFilter(key: QuickFilterKey): boolean {
    return ['author', 'series', 'keyword', 'isbn'].includes(key);
  }

  protected onSearch(value: string): void {
    if (value.trim() !== this.query().q) {
      this.paramsChange.emit({ q: value.trim() || null, page: null });
    }
  }

  protected onSortChange(value: string): void {
    const [sort, order] = value.split(':');
    this.paramsChange.emit({ sort, order, page: null });
  }

  protected onSortPick(value: string): void {
    this.sortOpen.set(false);
    if (value !== this.sortValue()) {
      this.onSortChange(value);
    }
  }

  /** Смена фильтра сбрасывает страницу каталога. */
  protected onFiltersChange(patch: PublicationFilterPatch): void {
    this.paramsChange.emit({ ...patch, page: null });
  }

  protected openSaveList(): void {
    if (!this.canSaveList()) return;
    this.saveName = this.query().q || '';
    this.saveOpen.set(true);
  }

  protected async saveList(): Promise<void> {
    const name = this.saveName.trim() || this.query().q.trim();
    if (!name || this.savingList()) return;
    this.savingList.set(true);
    const created = await this.smartLists.create(name, ruleFromCatalogQuery(this.query()));
    this.savingList.set(false);
    this.saveOpen.set(false);
    if (created) {
      this.message.success(this.transloco.translate('reading.smartLists.saved'));
    }
  }

  private readonly transloco = inject(TranslocoService);
}
