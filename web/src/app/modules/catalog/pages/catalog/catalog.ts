import { Component, computed, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import { Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzPaginationComponent } from 'ng-zorro-antd/pagination';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import { PublicationsService } from '@app/api/generated/services/PublicationsService';
import { SearchService } from '@app/api/generated/services/SearchService';
import type { catalog_PublicationPage } from '@app/api/generated/models/catalog_PublicationPage';
import { FilterChipItem, FilterChips } from '@app/ui/filter-chips/filter-chips';
import { PublicationCard } from '@app/ui/publication-card/publication-card';
import { SearchInput } from '@app/ui/search-input/search-input';
import { activeFilterChips, parseCatalogQuery, CatalogQuery } from '../../catalog-query';

const PAGE_SIZE = 24;

const SORT_OPTIONS = [
  { value: 'title:asc', labelKey: 'catalog.sort.titleAsc' },
  { value: 'title:desc', labelKey: 'catalog.sort.titleDesc' },
  { value: 'createdAt:desc', labelKey: 'catalog.sort.newest' },
  { value: 'createdAt:asc', labelKey: 'catalog.sort.oldest' }
] as const;

type CatalogError = 'search' | 'load' | '';

@Component({
  selector: 'app-catalog',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzCheckboxComponent,
    NzEmptyComponent,
    NzPaginationComponent,
    NzSelectComponent,
    NzOptionComponent,
    NzSpinComponent,
    FilterChips,
    PublicationCard,
    SearchInput
  ],
  templateUrl: './catalog.html',
  styleUrl: './catalog.scss'
})
export class CatalogPage {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly publicationsService = inject(PublicationsService);
  private readonly searchService = inject(SearchService);

  protected readonly query = signal<CatalogQuery>(parseCatalogQuery(this.route.snapshot.queryParamMap));
  protected readonly page = signal<catalog_PublicationPage | null>(null);
  protected readonly loading = signal(true);
  protected readonly error = signal<CatalogError>('');
  protected readonly sortOptions = SORT_OPTIONS;

  protected readonly chips = computed<FilterChipItem[]>(() =>
    activeFilterChips(this.query()).map((chip) => ({
      id: chip.key,
      labelKey: `filter.${chip.key}`,
      value: chip.value
    }))
  );
  protected readonly sortValue = computed(() => `${this.query().sort}:${this.query().order}`);
  protected readonly pageSize = PAGE_SIZE;

  // API не возвращает общее число записей, только hasMore — имитируем total для nz-pagination.
  protected readonly total = computed(() => {
    const page = this.page();
    if (!page) {
      return 0;
    }
    const current = page.page ?? this.query().page;
    const items = page.items?.length ?? 0;
    return page.hasMore ? current * PAGE_SIZE + 1 : (current - 1) * PAGE_SIZE + items;
  });

  private activeRequest?: Subscription;

  constructor() {
    this.route.queryParamMap.pipe(takeUntilDestroyed()).subscribe((params) => {
      const query = parseCatalogQuery(params);
      this.query.set(query);
      this.load(query);
    });
  }

  protected updateParams(patch: Record<string, string | number | boolean | null>): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: patch,
      queryParamsHandling: 'merge'
    });
  }

  protected onSearch(value: string): void {
    if (value.trim() !== this.query().q) {
      this.updateParams({ q: value.trim() || null, page: null });
    }
  }

  protected onSortChange(value: string): void {
    const [sort, order] = value.split(':');
    this.updateParams({ sort, order, page: null });
  }

  protected onFormatChange(value: string): void {
    this.updateParams({ format: value || null, page: null });
  }

  protected onAvailabilityChange(value: string): void {
    this.updateParams({ availability: value || null, page: null });
  }

  protected onHideDuplicatesChange(checked: boolean): void {
    this.updateParams({ hideDuplicates: checked ? true : null, page: null });
  }

  protected removeChip(id: string): void {
    this.updateParams({ [id]: null, page: null });
  }

  protected goToPage(page: number): void {
    if (page >= 1) {
      this.updateParams({ page: page > 1 ? page : null });
    }
  }

  private load(query: CatalogQuery): void {
    this.activeRequest?.unsubscribe();
    this.loading.set(true);
    this.error.set('');

    const filters = {
      libraryId: query.libraryId || undefined,
      page: query.page,
      pageSize: PAGE_SIZE,
      format: (query.format || undefined) as 'fb2' | 'epub' | undefined,
      availability: (query.availability || undefined) as 'available' | 'missing' | undefined,
      // API поиска типизирует язык как 'ru' | 'en', листинг принимает любую строку.
      language: (query.language || undefined) as 'ru' | 'en' | undefined,
      author: query.author || undefined,
      series: query.series || undefined,
      genre: query.genre || undefined,
      sort: query.sort,
      order: query.order
    };

    // Полнотекстовый поиск — через Bleve; обычный листинг — напрямую из SQLite.
    const request$ = query.q
      ? this.searchService.getApiV1SearchPublications({
          ...filters,
          query: query.q,
          hideDuplicates: query.hideDuplicates || undefined
        })
      : this.publicationsService.getApiV1LibrariesPublications(filters);

    this.activeRequest = request$.subscribe({
      next: (page) => {
        this.page.set(page);
        this.loading.set(false);
      },
      error: () => {
        this.page.set(null);
        this.error.set(query.q ? 'search' : 'load');
        this.loading.set(false);
      }
    });
  }
}
