import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzBadgeModule } from 'ng-zorro-antd/badge';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconModule } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzPaginationComponent } from 'ng-zorro-antd/pagination';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { ComicsService } from '@app/api/generated/services/ComicsService';
import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { NetworkStatus } from '@app/services/network-status.service';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { ViewStateService } from '@app/services/navigation/view-state.service';
import { PublicationFacetValues } from '@app/services/publication-filters/publication-facet-values';
import { Cover } from '@app/ui/cover/cover';
import { FilterChips, type FilterChipItem } from '@app/ui/filter-chips/filter-chips';
import { PublicationCard } from '@app/ui/publication-card/publication-card';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { SearchInput } from '@app/ui/search-input/search-input';
import { Select } from '@app/ui/select/select';
import { backendErrorMessage } from '@app/modules/catalog/pages/catalog/catalog-search';
import {
  COMICS_PAGE_SIZE,
  ComicsQuery,
  ComicsSortOrder,
  ComicsView,
  EMPTY_COMICS_QUERY,
  activeComicFilterChips,
  comicsQueryToParams,
  defaultComicsSort,
  issuesRequestParams,
  parseComicsQuery,
  removeComicFilterChip,
  seriesRequestParams
} from '../../comics-query';
import { ComicFiltersDrawer } from '../../components/comic-filters-drawer/comic-filters-drawer';

/** Каталог комиксов и манги (/comics): серии и выпуски с фильтрами ComicInfo в URL. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comics',
  imports: [
    FormsModule,
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzBadgeModule,
    NzButtonComponent,
    NzCheckboxComponent,
    NzEmptyComponent,
    NzIconModule,
    NzOptionComponent,
    NzSelectComponent,
    NzPaginationComponent,
    NzSpinComponent,
    NzTagComponent,
    ComicFiltersDrawer,
    Cover,
    FilterChips,
    PublicationCard,
    RadioGroup,
    SearchInput,
    Select
  ],
  templateUrl: './comics.html',
  styleUrl: './comics.scss'
})
export class ComicsPage {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly comicsService = inject(ComicsService);
  private readonly facets = inject(PublicationFacetValues);
  private readonly network = inject(NetworkStatus);
  private readonly viewState = inject(ViewStateService);
  private readonly messages = inject(NzMessageService);

  protected readonly online = this.network.online;
  protected readonly query = signal<ComicsQuery>(parseComicsQuery(this.route.snapshot.queryParamMap));
  protected readonly seriesItems = signal<catalog_ComicSeries[]>([]);
  protected readonly issueItems = signal<catalog_Publication[]>([]);
  protected readonly total = signal(0);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly libraries = signal<catalog_Library[]>([]);
  protected readonly filtersOpen = signal(false);

  protected readonly hasComicsLibraries = computed(() => this.libraries().some((lib) => lib.kind === 'comics'));
  protected readonly pageSize = COMICS_PAGE_SIZE;
  protected readonly returnUrl = computed(() => this.router.url);
  protected readonly chips = computed<FilterChipItem[]>(() => activeComicFilterChips(this.query()));
  protected readonly activeSort = computed(() => {
    const query = this.query();
    return query.sort || defaultComicsSort(query.view, query.search);
  });

  private requestSub?: Subscription;
  private readonly locator: ViewStateLocator<ComicsQuery>;

  constructor() {
    void this.facets.libraries().then((libraries) => this.libraries.set(libraries));

    this.locator = new ViewStateLocator<ComicsQuery>(this.viewState, this.route, this.router, {
      key: 'comics',
      parse: parseComicsQuery,
      toParams: comicsQueryToParams
    });
    const restored = this.locator.restoredQuery;
    if (restored) {
      this.query.set(restored);
    }

    this.locator.query$().pipe(takeUntilDestroyed()).subscribe((next) => {
      this.query.set(next);
      this.saveState();
    });

    effect(() => {
      this.online();
      const query = this.query();
      this.load(query);
    });

    const cleanupScroll = this.viewState.trackScroll('comics', () => this.locator.snapshot(this.query()));
    inject(DestroyRef).onDestroy(() => {
      cleanupScroll();
      this.saveState();
      this.locator.cancelScrollRestore();
      this.requestSub?.unsubscribe();
    });
  }

  protected onSearch(search: string): void {
    // Сбрасываем явную сортировку, чтобы текстовый запрос ранжировался по релевантности.
    this.patch({ search, sort: '', page: 1 });
  }

  protected onViewChange(view: ComicsView): void {
    if (view !== this.query().view) {
      this.patch({ view, sort: '', page: 1 });
    }
  }

  protected onMediumChange(medium: '' | 'comic' | 'manga'): void {
    this.patch({ medium, page: 1 });
  }

  protected onSortChange(sort: string): void {
    this.patch({ sort, page: 1 });
  }

  protected onOrderChange(order: ComicsSortOrder): void {
    this.patch({ order, page: 1 });
  }

  protected onHideReadChange(hideRead: boolean): void {
    this.patch({ hideRead, page: 1 });
  }

  protected onPageChange(page: number): void {
    this.patch({ page });
  }

  protected removeChip(id: string): void {
    this.patch(removeComicFilterChip(this.query(), id));
  }

  protected retry(): void {
    this.load(this.query());
  }

  private saveState(): void {
    if (this.locator.enabled) {
      this.locator.save(this.query());
    }
  }

  private patch(patch: Partial<ComicsQuery>): void {
    const next = { ...this.query(), ...patch };
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: comicsQueryToParams(next),
      replaceUrl: !patch.page || patch.page <= 1
    });
  }

  private load(query: ComicsQuery): void {
    this.requestSub?.unsubscribe();
    if (!this.online()) {
      this.seriesItems.set([]);
      this.issueItems.set([]);
      this.total.set(0);
      this.loading.set(false);
      return;
    }
    this.loading.set(true);
    this.error.set(false);
    const onError = (err: unknown): void => {
      const message = backendErrorMessage(err);
      if (message) {
        this.messages.warning(message);
      }
      this.error.set(true);
      this.loading.set(false);
    };
    const onLoaded = (): void => {
      this.total.set(this.query().view === 'issues' ? this.issueItems().length : this.seriesItems().length);
      this.loading.set(false);
      if (!this.locator.ready) {
        this.locator.markReady();
        this.locator.finishScrollRestore();
      }
    };
    if (query.view === 'issues') {
      this.requestSub = this.comicsService.getApiV1ComicsIssues(issuesRequestParams(query)).subscribe({
        next: (page) => {
          this.issueItems.set(page.items ?? []);
          this.total.set(page.total ?? 0);
          onLoaded();
        },
        error: onError
      });
    } else {
      this.requestSub = this.comicsService.getApiV1ComicsSeries(seriesRequestParams(query)).subscribe({
        next: (page) => {
          this.seriesItems.set(page.items ?? []);
          this.total.set(page.total ?? 0);
          onLoaded();
        },
        error: onError
      });
    }
  }
}
