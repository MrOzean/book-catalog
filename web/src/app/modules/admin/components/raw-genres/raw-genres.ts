import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, ParamMap, Router } from '@angular/router';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { firstValueFrom } from 'rxjs';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import type { genres_RawGenre } from '@app/api/generated/models/genres_RawGenre';
import { GenresService } from '@app/api/generated/services/GenresService';
import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import { NetworkStatus } from '@app/services/network-status.service';
import { ViewStateService, ViewStateSnapshot } from '@app/services/navigation/view-state.service';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { DataTable } from '@app/ui/data-table/data-table';
import { FilterChipItem, FilterChips } from '@app/ui/filter-chips/filter-chips';
import { FilterDrawer } from '@app/ui/filter-drawer/filter-drawer';
import { Input } from '@app/ui/input/input';
import { Select } from '@app/ui/select/select';

import { GenrePicker } from '../genre-picker/genre-picker';
import { describeGenreError } from '../../pages/genres/genre-admin-utils';

const PAGE_SIZE = 50;

/** Применённые фильтры сырых жанров; живут в query-параметрах URL. */
export interface RawGenreFilters {
  search: string;
  libraryId: string;
  page: number;
}

export function parseRawGenreFilters(params: ParamMap): RawGenreFilters {
  const page = Number(params.get('rawPage'));
  return {
    search: params.get('rawSearch') ?? '',
    libraryId: params.get('rawLibraryId') ?? '',
    page: Number.isInteger(page) && page > 0 ? page : 1
  };
}

export function rawGenreFiltersToParams(filters: RawGenreFilters): Record<string, string> {
  const query: Record<string, string> = {};
  if (filters.search) {
    query['rawSearch'] = filters.search;
  }
  if (filters.libraryId) {
    query['rawLibraryId'] = filters.libraryId;
  }
  if (filters.page > 1) {
    query['rawPage'] = String(filters.page);
  }
  return query;
}

const EMPTY_FILTERS: RawGenreFilters = { search: '', libraryId: '', page: 1 };

/** Вкладка «Сырые значения»: поиск, фильтр по библиотеке, пакетное назначение жанра. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-raw-genres',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCheckboxComponent,
    NzDrawerModule,
    NzIconDirective,
    NzInputDirective,
    NzOptionComponent,
    NzSelectComponent,
    DataTable,
    FilterChips,
    FilterDrawer,
    Input,
    Select,
    GenrePicker
  ],
  templateUrl: './raw-genres.html',
  styleUrl: './raw-genres.scss'
})
export class RawGenres {
  private readonly service = inject(GenresService);
  private readonly librariesService = inject(LibrariesService);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly network = inject(NetworkStatus);
  private readonly viewState = inject(ViewStateService);

  protected readonly online = this.network.online;

  protected readonly items = signal<genres_RawGenre[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly total = signal<number | null>(null);
  protected readonly page = signal(1);
  protected readonly pageSize = PAGE_SIZE;
  protected readonly byId = (item: genres_RawGenre) => item.id;

  protected readonly filters = signal<RawGenreFilters>(EMPTY_FILTERS);
  protected draft: RawGenreFilters = { ...EMPTY_FILTERS };

  protected readonly libraries = signal<catalog_Library[]>([]);
  protected readonly libraryNames = computed(() => {
    const map = new Map<string, string>();
    for (const library of this.libraries()) {
      if (library.id) {
        map.set(library.id, library.name || library.id);
      }
    }
    return map;
  });

  protected readonly chips = computed<FilterChipItem[]>(() => {
    const filters = this.filters();
    const chips: FilterChipItem[] = [];
    if (filters.search) {
      chips.push({
        id: 'rawSearch',
        labelKey: 'admin.genres.raw.colDisplay',
        value: filters.search
      });
    }
    if (filters.libraryId) {
      chips.push({
        id: 'rawLibraryId',
        labelKey: 'admin.genres.raw.colLibrary',
        value: this.libraryNames().get(filters.libraryId) ?? filters.libraryId
      });
    }
    return chips;
  });

  protected readonly selected = signal<ReadonlySet<number>>(new Set());
  protected readonly selectedIds = computed(() => [...this.selected()]);
  protected readonly allSelected = computed(() => {
    const items = this.items();
    return items.length > 0 && items.every((item) => item.id !== undefined && this.selected().has(item.id));
  });

  protected readonly assignOpen = signal(false);
  protected readonly assignGenreId = signal('');
  protected readonly assigning = signal(false);
  protected readonly assignError = signal('');

  private wasOffline = !this.online();
  private readonly locator: ViewStateLocator<RawGenreFilters>;

  constructor() {
    this.locator = new ViewStateLocator<RawGenreFilters>(this.viewState, this.route, this.router, {
      key: 'admin.genres.raw',
      parse: parseRawGenreFilters,
      toParams: rawGenreFiltersToParams
    });
    const restoredFilters = this.locator.restoredQuery;

    const cleanupScroll = this.viewState.trackScroll('admin.genres.raw', () => this.savedSnapshot());
    inject(DestroyRef).onDestroy(() => {
      cleanupScroll();
      this.saveState();
      this.locator.cancelScrollRestore();
    });
    this.loadLibraries();
    this.locator
      .query$()
      .pipe(takeUntilDestroyed())
      .subscribe((filters) => this.applyQueryFilters(filters));
    if (restoredFilters) {
      this.applyQueryFilters(restoredFilters);
    }

    effect(() => {
      if (!this.online()) {
        this.wasOffline = true;
        this.loading.set(false);
        return;
      }
      if (this.wasOffline) {
        this.wasOffline = false;
        untracked(() => {
          this.loadLibraries();
          this.load(this.filters());
        });
      }
    });
  }

  private applyQueryFilters(filters: RawGenreFilters): void {
    this.filters.set(filters);
    this.page.set(filters.page);
    this.selected.set(new Set());
    this.load(filters);
    this.saveState();
  }

  private savedSnapshot(): ViewStateSnapshot | null {
    return this.locator.snapshot(this.filters());
  }

  private saveState(): void {
    if (!this.locator.enabled) {
      return;
    }
    this.locator.save(this.filters());
  }

  protected load(filters: RawGenreFilters = this.filters()): void {
    if (!this.online()) {
      this.loading.set(false);
      this.locator.finishScrollRestore();
      return;
    }
    this.loading.set(true);
    this.error.set(false);
    this.service
      .getApiV1GenresRaw({
        search: filters.search || undefined,
        libraryId: filters.libraryId || undefined,
        page: filters.page,
        pageSize: PAGE_SIZE
      })
      .subscribe({
        next: (response) => {
          this.items.set(response.items ?? []);
          this.total.set(response.total ?? null);
          this.loading.set(false);
          this.locator.markReady();
          this.locator.finishScrollRestore();
        },
        error: () => {
          this.error.set(true);
          this.loading.set(false);
          this.locator.finishScrollRestore();
        }
      });
  }

  protected syncDraft(): void {
    this.draft = { ...this.filters() };
  }

  protected applyFilters(): void {
    this.navigate({ search: this.draft.search.trim(), libraryId: this.draft.libraryId, page: 1 });
  }

  protected resetFilters(): void {
    this.draft = { ...EMPTY_FILTERS };
    this.navigate(EMPTY_FILTERS);
  }

  protected removeFilter(id: string): void {
    if (id === 'rawSearch') {
      this.navigate({ ...this.filters(), search: '', page: 1 });
    } else if (id === 'rawLibraryId') {
      this.navigate({ ...this.filters(), libraryId: '', page: 1 });
    }
  }

  protected changePage(page: number): void {
    this.navigate({ ...this.filters(), page });
  }

  protected isSelected(id: number | undefined): boolean {
    return id !== undefined && this.selected().has(id);
  }

  protected toggleItem(id: number | undefined, checked: boolean): void {
    if (id === undefined) {
      return;
    }
    this.selected.update((set) => {
      const next = new Set(set);
      if (checked) {
        next.add(id);
      } else {
        next.delete(id);
      }
      return next;
    });
  }

  protected toggleAll(checked: boolean): void {
    this.selected.set(
      checked ? new Set(this.items().map((item) => item.id).filter((id): id is number => id !== undefined)) : new Set()
    );
  }

  protected openAssign(): void {
    if (!this.online() || this.selected().size === 0) {
      return;
    }
    this.assignGenreId.set('');
    this.assignError.set('');
    this.assignOpen.set(true);
  }

  protected closeAssign(): void {
    if (!this.assigning()) {
      this.assignOpen.set(false);
    }
  }

  protected canAssign(): boolean {
    return this.online() && this.selected().size > 0 && this.assignGenreId().trim().length > 0;
  }

  protected async assign(): Promise<void> {
    if (!this.canAssign() || this.assigning()) {
      return;
    }
    this.assigning.set(true);
    this.assignError.set('');
    try {
      const response = await firstValueFrom(
        this.service.postApiV1GenresRawAssign({
          request: { rawIds: this.selectedIds(), genreId: this.assignGenreId().trim() }
        })
      );
      this.assignOpen.set(false);
      this.selected.set(new Set());
      this.message.success(
        this.transloco.translate('admin.genres.rawAssigned', { count: response.assigned ?? 0 })
      );
      this.load();
    } catch (err: unknown) {
      this.assignError.set(
        describeGenreError(err, this.transloco.translate('admin.genres.assignFailed'))
      );
    } finally {
      this.assigning.set(false);
    }
  }

  private navigate(filters: RawGenreFilters): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: {
        rawSearch: filters.search || null,
        rawLibraryId: filters.libraryId || null,
        rawPage: filters.page > 1 ? filters.page : null
      },
      queryParamsHandling: 'merge'
    });
  }

  private loadLibraries(): void {
    if (!this.online()) {
      return;
    }
    this.librariesService.getApiV1Libraries({}).subscribe({
      next: (response) => this.libraries.set(response.items ?? []),
      error: () => this.libraries.set([])
    });
  }
}
