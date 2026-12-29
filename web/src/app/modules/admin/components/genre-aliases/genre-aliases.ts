import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, ParamMap, Router } from '@angular/router';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { firstValueFrom } from 'rxjs';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzSwitchComponent } from 'ng-zorro-antd/switch';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import type { genres_Alias } from '@app/api/generated/models/genres_Alias';
import { GenresService } from '@app/api/generated/services/GenresService';
import { NetworkStatus } from '@app/services/network-status.service';
import { ViewStateService, ViewStateSnapshot } from '@app/services/navigation/view-state.service';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { Confirm } from '@app/ui/confirm/confirm';
import { DataTable } from '@app/ui/data-table/data-table';
import { FilterChipItem, FilterChips } from '@app/ui/filter-chips/filter-chips';
import { FilterDrawer } from '@app/ui/filter-drawer/filter-drawer';
import { Input } from '@app/ui/input/input';
import { Select } from '@app/ui/select/select';

import { GenrePicker } from '../genre-picker/genre-picker';
import { GenresAdminStore } from '../../pages/genres/genres-admin-store';
import { describeGenreError } from '../../pages/genres/genre-admin-utils';

const PAGE_SIZE = 50;

/** Применённые фильтры алиасов; живут в query-параметрах URL. */
export interface AliasFilters {
  search: string;
  genreId: string;
  origin: '' | 'builtin' | 'custom';
  enabled: '' | 'true' | 'false';
  page: number;
}

export function parseAliasFilters(params: ParamMap): AliasFilters {
  const origin = params.get('aliasOrigin');
  const enabled = params.get('aliasEnabled');
  const page = Number(params.get('aliasPage'));
  return {
    search: params.get('aliasSearch') ?? '',
    genreId: params.get('aliasGenreId') ?? '',
    origin: origin === 'builtin' || origin === 'custom' ? origin : '',
    enabled: enabled === 'true' || enabled === 'false' ? enabled : '',
    page: Number.isInteger(page) && page > 0 ? page : 1
  };
}

export function aliasFiltersToParams(filters: AliasFilters): Record<string, string> {
  const query: Record<string, string> = {};
  if (filters.search) {
    query['aliasSearch'] = filters.search;
  }
  if (filters.genreId) {
    query['aliasGenreId'] = filters.genreId;
  }
  if (filters.origin) {
    query['aliasOrigin'] = filters.origin;
  }
  if (filters.enabled) {
    query['aliasEnabled'] = filters.enabled;
  }
  if (filters.page > 1) {
    query['aliasPage'] = String(filters.page);
  }
  return query;
}

const EMPTY_FILTERS: AliasFilters = { search: '', genreId: '', origin: '', enabled: '', page: 1 };

interface AliasForm {
  id: string;
  alias: string;
  genreId: string;
}

/** Вкладка «Алиасы»: список, создание/правка, включение и удаление сопоставлений. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-genre-aliases',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzDrawerModule,
    NzIconDirective,
    NzInputDirective,
    NzOptionComponent,
    NzSelectComponent,
    NzSwitchComponent,
    NzTagComponent,
    Confirm,
    DataTable,
    FilterChips,
    FilterDrawer,
    Input,
    Select,
    GenrePicker
  ],
  templateUrl: './genre-aliases.html',
  styleUrl: './genre-aliases.scss'
})
export class GenreAliases {
  private readonly service = inject(GenresService);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly network = inject(NetworkStatus);
  private readonly viewState = inject(ViewStateService);
  protected readonly store = inject(GenresAdminStore);

  protected readonly online = this.network.online;

  protected readonly items = signal<genres_Alias[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly total = signal<number | null>(null);
  protected readonly page = signal(1);
  protected readonly pageSize = PAGE_SIZE;
  protected readonly byId = (alias: genres_Alias) => alias.id;

  protected readonly filters = signal<AliasFilters>(EMPTY_FILTERS);
  protected draft: AliasFilters = { ...EMPTY_FILTERS };
  protected readonly busyIds = signal<ReadonlySet<string>>(new Set());

  protected readonly origins: Array<'' | 'builtin' | 'custom'> = ['', 'builtin', 'custom'];
  protected readonly enabledOptions: Array<'' | 'true' | 'false'> = ['', 'true', 'false'];

  protected readonly chips = computed<FilterChipItem[]>(() => {
    const filters = this.filters();
    const chips: FilterChipItem[] = [];
    if (filters.search) {
      chips.push({ id: 'aliasSearch', labelKey: 'admin.genres.aliases.colAlias', value: filters.search });
    }
    if (filters.genreId) {
      chips.push({
        id: 'aliasGenreId',
        labelKey: 'admin.genres.aliases.colGenre',
        value: this.store.genreLabel(filters.genreId)
      });
    }
    if (filters.origin) {
      chips.push({
        id: 'aliasOrigin',
        labelKey: 'admin.genres.aliases.colOrigin',
        value: '',
        valueKey: `admin.genres.origin.${filters.origin}`
      });
    }
    if (filters.enabled) {
      chips.push({
        id: 'aliasEnabled',
        labelKey: 'admin.genres.aliases.colEnabled',
        value: '',
        valueKey: filters.enabled === 'true' ? 'admin.genres.aliases.enabledOn' : 'admin.genres.aliases.enabledOff'
      });
    }
    return chips;
  });

  protected readonly drawerOpen = signal(false);
  protected readonly editingId = signal<string | null>(null);
  protected readonly saving = signal(false);
  protected readonly saveError = signal('');
  protected form: AliasForm = { id: '', alias: '', genreId: '' };

  private wasOffline = !this.online();
  private readonly locator: ViewStateLocator<AliasFilters>;

  constructor() {
    this.locator = new ViewStateLocator<AliasFilters>(this.viewState, this.route, this.router, {
      key: 'admin.genres.aliases',
      parse: parseAliasFilters,
      toParams: aliasFiltersToParams
    });
    const restoredFilters = this.locator.restoredQuery;

    const cleanupScroll = this.viewState.trackScroll('admin.genres.aliases', () => this.savedSnapshot());
    inject(DestroyRef).onDestroy(() => {
      cleanupScroll();
      this.saveState();
      this.locator.cancelScrollRestore();
    });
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
        untracked(() => this.load(this.filters()));
      }
    });
  }

  private applyQueryFilters(filters: AliasFilters): void {
    this.filters.set(filters);
    this.page.set(filters.page);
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

  protected load(filters: AliasFilters = this.filters()): void {
    if (!this.online()) {
      this.loading.set(false);
      this.locator.finishScrollRestore();
      return;
    }
    this.loading.set(true);
    this.error.set(false);
    this.service
      .getApiV1GenresAliases({
        search: filters.search || undefined,
        genreId: filters.genreId || undefined,
        origin: filters.origin || undefined,
        enabled: filters.enabled === '' ? undefined : filters.enabled === 'true',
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
    this.navigate({
      search: this.draft.search.trim(),
      genreId: this.draft.genreId,
      origin: this.draft.origin,
      enabled: this.draft.enabled,
      page: 1
    });
  }

  protected resetFilters(): void {
    this.draft = { ...EMPTY_FILTERS };
    this.navigate(EMPTY_FILTERS);
  }

  protected removeFilter(id: string): void {
    if (id === 'aliasSearch') {
      this.navigate({ ...this.filters(), search: '', page: 1 });
    } else if (id === 'aliasGenreId') {
      this.navigate({ ...this.filters(), genreId: '', page: 1 });
    } else if (id === 'aliasOrigin') {
      this.navigate({ ...this.filters(), origin: '', page: 1 });
    } else if (id === 'aliasEnabled') {
      this.navigate({ ...this.filters(), enabled: '', page: 1 });
    }
  }

  protected changePage(page: number): void {
    this.navigate({ ...this.filters(), page });
  }

  protected openCreate(): void {
    if (!this.online()) {
      return;
    }
    this.form = { id: '', alias: '', genreId: '' };
    this.editingId.set(null);
    this.saveError.set('');
    this.drawerOpen.set(true);
  }

  protected openEdit(alias: genres_Alias): void {
    if (!this.online() || !alias.id) {
      return;
    }
    this.form = { id: alias.id, alias: alias.alias ?? '', genreId: alias.genreId ?? '' };
    this.editingId.set(alias.id);
    this.saveError.set('');
    this.drawerOpen.set(true);
  }

  protected closeDrawer(): void {
    if (!this.saving()) {
      this.drawerOpen.set(false);
    }
  }

  protected canSave(): boolean {
    return this.online() && this.form.alias.trim().length > 0 && this.form.genreId.trim().length > 0;
  }

  protected async save(): Promise<void> {
    if (!this.canSave() || this.saving()) {
      return;
    }
    this.saving.set(true);
    this.saveError.set('');
    try {
      const editing = this.editingId();
      if (editing) {
        await firstValueFrom(
          this.service.patchApiV1GenresAliases({
            request: { id: editing, alias: this.form.alias.trim(), genreId: this.form.genreId.trim() }
          })
        );
      } else {
        await firstValueFrom(
          this.service.postApiV1GenresAliases({
            request: { alias: this.form.alias.trim(), genreId: this.form.genreId.trim() }
          })
        );
      }
      this.drawerOpen.set(false);
      this.message.success(this.transloco.translate('admin.genres.aliases.saved'));
      this.load();
    } catch (err: unknown) {
      this.saveError.set(
        describeGenreError(err, this.transloco.translate('admin.genres.aliases.saveFailed'))
      );
    } finally {
      this.saving.set(false);
    }
  }

  protected isBusy(key: string): boolean {
    return this.busyIds().has(key);
  }

  protected toggleEnabled(alias: genres_Alias, enabled: boolean): void {
    if (!alias.id || !this.online() || this.isBusy(`toggle:${alias.id}`)) {
      return;
    }
    const key = `toggle:${alias.id}`;
    this.markBusy(key, true);
    this.service.patchApiV1GenresAliases({ request: { id: alias.id, enabled } }).subscribe({
      next: (response) => {
        this.markBusy(key, false);
        this.items.update((list) =>
          list.map((item) => (item.id === alias.id ? response.alias ?? { ...item, enabled } : item))
        );
        this.message.success(
          this.transloco.translate(
            enabled ? 'admin.genres.aliases.enabledDone' : 'admin.genres.aliases.disabledDone'
          )
        );
      },
      error: (err: unknown) => {
        this.markBusy(key, false);
        this.message.error(
          describeGenreError(err, this.transloco.translate('admin.genres.aliases.toggleFailed'))
        );
        this.load();
      }
    });
  }

  protected async remove(alias: genres_Alias): Promise<void> {
    if (!alias.id || !this.online() || this.isBusy(`delete:${alias.id}`)) {
      return;
    }
    const key = `delete:${alias.id}`;
    this.markBusy(key, true);
    try {
      await firstValueFrom(this.service.postApiV1GenresAliasesDelete({ request: { id: alias.id } }));
      this.message.success(
        this.transloco.translate(
          alias.origin === 'builtin' ? 'admin.genres.aliases.disabledDone' : 'admin.genres.aliases.deleted'
        )
      );
      this.load();
    } catch (err: unknown) {
      this.message.error(
        describeGenreError(err, this.transloco.translate('admin.genres.aliases.deleteFailed'))
      );
    } finally {
      this.markBusy(key, false);
    }
  }

  protected confirmKey(alias: genres_Alias): string {
    return alias.origin === 'builtin'
      ? 'admin.genres.aliases.disableConfirm'
      : 'admin.genres.aliases.deleteConfirm';
  }

  private markBusy(key: string, busy: boolean): void {
    this.busyIds.update((set) => {
      const next = new Set(set);
      if (busy) {
        next.add(key);
      } else {
        next.delete(key);
      }
      return next;
    });
  }

  private navigate(filters: AliasFilters): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: {
        aliasSearch: filters.search || null,
        aliasGenreId: filters.genreId || null,
        aliasOrigin: filters.origin || null,
        aliasEnabled: filters.enabled || null,
        aliasPage: filters.page > 1 ? filters.page : null
      },
      queryParamsHandling: 'merge'
    });
  }
}
