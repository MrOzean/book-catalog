import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { catalog_ImportStatus } from '@app/api/generated/models/catalog_ImportStatus';
import type { jobs_Job } from '@app/api/generated/models/jobs_Job';
import type { jobs_Kind } from '@app/api/generated/models/jobs_Kind';
import type { jobs_Progress } from '@app/api/generated/models/jobs_Progress';
import type { jobs_Status } from '@app/api/generated/models/jobs_Status';
import { ImportsService } from '@app/api/generated/services/ImportsService';
import { JobsService } from '@app/api/generated/services/JobsService';
import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import { formatBytes } from '@app/services/format';
import { BcDatePipe } from '@app/services/i18n/date.pipe';
import { NetworkStatus } from '@app/services/network-status.service';
import { ViewStateService, ViewStateSnapshot } from '@app/services/navigation/view-state.service';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { DataTable } from '@app/ui/data-table/data-table';
import { FilterChipItem, FilterChips } from '@app/ui/filter-chips/filter-chips';
import { FilterDrawer } from '@app/ui/filter-drawer/filter-drawer';
import { Select } from '@app/ui/select/select';

/** Интервал опроса, пока есть активные задачи. SSE/WebSocket в backend нет — только polling. */
export const JOBS_POLL_INTERVAL_MS = 2000;

const STATUS_COLORS: Record<string, string> = {
  queued: 'default',
  running: 'processing',
  succeeded: 'green',
  failed: 'red',
  canceled: 'orange'
};

const STATUSES: jobs_Status[] = ['queued', 'running', 'succeeded', 'failed', 'canceled'];
const KINDS: jobs_Kind[] = [
  'library.import',
  'library.delete',
  'library.cleanup',
  'library.refresh_availability',
  'library.enrich',
  'search.reindex',
  'genres.remap'
];

/** Применённые фильтры журнала задач; живут в query-параметрах URL. */
export interface JobsFilters {
  status: '' | jobs_Status;
  kind: '' | jobs_Kind;
  libraryId: string;
}

const EMPTY_FILTERS: JobsFilters = { status: '', kind: '', libraryId: '' };

export function parseJobsFilters(params: { get(name: string): string | null }): JobsFilters {
  const status = params.get('status') ?? '';
  const kind = params.get('kind') ?? '';
  return {
    status: (STATUSES as string[]).includes(status) ? (status as jobs_Status) : '',
    kind: (KINDS as string[]).includes(kind) ? (kind as jobs_Kind) : '',
    libraryId: params.get('libraryId') ?? ''
  };
}

export function jobsFiltersToParams(filters: JobsFilters): Record<string, string> {
  const query: Record<string, string> = {};
  if (filters.status) {
    query['status'] = filters.status;
  }
  if (filters.kind) {
    query['kind'] = filters.kind;
  }
  if (filters.libraryId) {
    query['libraryId'] = filters.libraryId;
  }
  return query;
}

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-jobs',
  imports: [
    BcDatePipe,
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzIconDirective,
    NzOptionComponent,
    NzSelectComponent,
    NzTagComponent,
    NzTooltipDirective,
    DataTable,
    FilterChips,
    FilterDrawer,
    Select
  ],
  templateUrl: './jobs.html',
  styleUrl: './jobs.scss'
})
export class AdminJobsPage {
  private readonly jobsService = inject(JobsService);
  private readonly importsService = inject(ImportsService);
  private readonly librariesService = inject(LibrariesService);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly network = inject(NetworkStatus);
  private readonly viewState = inject(ViewStateService);

  protected readonly online = this.network.online;

  protected readonly jobs = signal<jobs_Job[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly byId = (job: jobs_Job) => job.id;
  /** Живые счётчики импорта по libraryId (только пока есть активные импорты). */
  protected readonly importProgress = signal<ReadonlyMap<string, catalog_ImportStatus>>(new Map());
  protected readonly libraryNames = signal<ReadonlyMap<string, string>>(new Map());
  protected readonly canceling = signal<ReadonlySet<string>>(new Set());

  protected readonly statuses = STATUSES;
  protected readonly kinds = KINDS;
  protected readonly libraryOptions = computed(() =>
    [...this.libraryNames()].map(([id, name]) => ({ id, name }))
  );
  protected readonly filters = signal<JobsFilters>(EMPTY_FILTERS);
  /** Черновик drawer: коммитится по «Применить», синхронизируется по открытию. */
  protected draft: JobsFilters = { ...EMPTY_FILTERS };

  protected readonly chips = computed<FilterChipItem[]>(() => {
    const filters = this.filters();
    const chips: FilterChipItem[] = [];
    if (filters.status) {
      chips.push({ id: 'status', labelKey: 'admin.jobs.colStatus', value: '', valueKey: `admin.jobs.status.${filters.status}` });
    }
    if (filters.kind) {
      chips.push({ id: 'kind', labelKey: 'admin.jobs.colKind', value: '', valueKey: `admin.jobs.kind.${filters.kind}` });
    }
    if (filters.libraryId) {
      chips.push({
        id: 'libraryId',
        labelKey: 'admin.jobs.colLibrary',
        value: this.libraryNames().get(filters.libraryId) ?? filters.libraryId
      });
    }
    return chips;
  });

  private pollTimer: ReturnType<typeof setTimeout> | null = null;
  private wasOffline = !this.online();
  private readonly locator: ViewStateLocator<JobsFilters>;

  constructor() {
    const destroyRef = inject(DestroyRef);
    this.locator = new ViewStateLocator<JobsFilters>(this.viewState, this.route, this.router, {
      key: 'admin.jobs',
      parse: parseJobsFilters,
      toParams: jobsFiltersToParams
    });
    const restored = this.locator.restoredQuery;
    if (restored) {
      this.filters.set(restored);
    }

    const cleanupScroll = this.viewState.trackScroll('admin.jobs', () => this.savedSnapshot());
    destroyRef.onDestroy(() => {
      this.clearPoll();
      cleanupScroll();
      this.saveState();
      this.locator.cancelScrollRestore();
    });
    this.loadLibraryNames();
    this.locator
      .query$()
      .pipe(takeUntilDestroyed())
      .subscribe((filters) => {
        this.filters.set(filters);
        this.refresh();
        this.saveState();
      });
    if (restored) {
      this.refresh();
      this.saveState();
    }

    // Потеря сети останавливает polling, возврат — перезагружает список и продолжает опрос.
    effect(() => {
      if (!this.online()) {
        this.wasOffline = true;
        this.clearPoll();
        this.loading.set(false);
        return;
      }
      if (this.wasOffline) {
        this.wasOffline = false;
        untracked(() => {
          this.loadLibraryNames();
          this.refresh();
        });
      }
    });
  }

  /** Ручное обновление и старт опроса. */
  protected refresh(): void {
    this.clearPoll();
    this.fetchJobs();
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

  protected syncDraft(): void {
    this.draft = { ...this.filters() };
  }

  protected applyFilters(): void {
    this.navigateFilters(this.draft);
  }

  protected resetFilters(): void {
    this.draft = { ...EMPTY_FILTERS };
    this.navigateFilters(EMPTY_FILTERS);
  }

  protected removeFilter(id: string): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: { [id]: null },
      queryParamsHandling: 'merge'
    });
  }

  protected isActive(job: jobs_Job): boolean {
    return job.status === 'queued' || job.status === 'running';
  }

  protected statusColor(job: jobs_Job): string {
    return STATUS_COLORS[job.status ?? ''] ?? 'default';
  }

  protected libraryLabel(job: jobs_Job): string {
    if (!job.libraryId) {
      return this.transloco.translate('admin.jobs.allLibraries');
    }
    return this.libraryNames().get(job.libraryId) ?? job.libraryId;
  }

  protected progressOf(job: jobs_Job): catalog_ImportStatus | null {
    if (job.kind !== 'library.import' || job.status !== 'running' || !job.libraryId) {
      return null;
    }
    return this.importProgress().get(job.libraryId) ?? null;
  }

  /** Прогресс обогащения (хэши + аннотации) из снимка задачи. */
  protected enrichProgressOf(job: jobs_Job): jobs_Progress | null {
    if (job.kind !== 'library.enrich' || job.status !== 'running') {
      return null;
    }
    return job.progress ?? null;
  }

  protected formatBytes = formatBytes;

  protected cancel(job: jobs_Job): void {
    const jobId = job.id;
    if (!jobId || !this.online() || this.canceling().has(jobId)) {
      return;
    }
    this.canceling.update((set) => new Set(set).add(jobId));
    this.jobsService.postApiV1JobsCancel({ request: { jobId } }).subscribe({
      next: (updated) => {
        this.releaseCancel(jobId);
        this.jobs.update((list) => list.map((item) => (item.id === updated.id ? { ...item, ...updated } : item)));
        this.schedulePoll();
      },
      error: () => {
        this.releaseCancel(jobId);
        this.message.error(this.transloco.translate('admin.jobs.cancelFailed'));
      }
    });
  }

  private navigateFilters(filters: JobsFilters): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: {
        status: filters.status || null,
        kind: filters.kind || null,
        libraryId: filters.libraryId || null
      },
      queryParamsHandling: 'merge'
    });
  }

  private loadLibraryNames(): void {
    if (!this.online()) {
      return;
    }
    this.librariesService.getApiV1Libraries({}).subscribe({
      next: (response) => {
        const names = new Map<string, string>();
        for (const library of response.items ?? []) {
          if (library.id) {
            names.set(library.id, library.name ?? library.id);
          }
        }
        this.libraryNames.set(names);
      },
      error: () => {
        // Без имён покажем UUID — не критично для списка задач.
      }
    });
  }

  private fetchJobs(): void {
    if (!this.online()) {
      this.clearPoll();
      this.loading.set(false);
      return;
    }
    const filters = this.filters();
    this.jobsService
      .getApiV1Jobs({
        limit: 100,
        status: filters.status || undefined,
        // В сгенерированном типе query-параметра нет library.refresh_availability,
        // хотя backend его фильтрует (jobs.Kind полный) — приводим.
        kind: (filters.kind || undefined) as 'library.import' | undefined,
        libraryId: filters.libraryId || undefined
      })
      .subscribe({
        next: (page) => {
          const items = page.items ?? [];
          this.jobs.set(items);
          this.loading.set(false);
          this.error.set(false);
          this.locator.markReady();
          this.locator.finishScrollRestore();

          if (items.some((job) => job.kind === 'library.import' && job.status === 'running')) {
            this.loadImportProgress();
          } else {
            this.importProgress.set(new Map());
          }
          if (items.some((job) => this.isActive(job))) {
            this.schedulePoll();
          }
        },
        error: () => {
          this.loading.set(false);
          this.error.set(true);
          this.locator.finishScrollRestore();
        }
      });
  }

  private loadImportProgress(): void {
    if (!this.online()) {
      return;
    }
    this.importsService.getApiV1LibrariesImportStatus({}).subscribe({
      next: (page) => {
        const latest = new Map<string, catalog_ImportStatus>();
        for (const status of page.items ?? []) {
          if (!status.libraryId) {
            continue;
          }
          const existing = latest.get(status.libraryId);
          if (!existing || (status.startedAt ?? '') > (existing.startedAt ?? '')) {
            latest.set(status.libraryId, status);
          }
        }
        this.importProgress.set(latest);
      },
      error: () => {
        // Счётчики — дополнение к списку задач; их сбой не показываем.
      }
    });
  }

  private schedulePoll(): void {
    this.clearPoll();
    if (!this.online()) {
      return;
    }
    this.pollTimer = setTimeout(() => this.fetchJobs(), JOBS_POLL_INTERVAL_MS);
  }

  private clearPoll(): void {
    if (this.pollTimer !== null) {
      clearTimeout(this.pollTimer);
      this.pollTimer = null;
    }
  }

  private releaseCancel(jobId: string): void {
    this.canceling.update((set) => {
      const next = new Set(set);
      next.delete(jobId);
      return next;
    });
  }
}
