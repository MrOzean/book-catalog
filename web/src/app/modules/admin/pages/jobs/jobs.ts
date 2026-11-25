import { DatePipe } from '@angular/common';
import { Component, DestroyRef, inject, signal } from '@angular/core';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzTableModule } from 'ng-zorro-antd/table';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import type { catalog_ImportStatus } from '@app/api/generated/models/catalog_ImportStatus';
import type { jobs_Job } from '@app/api/generated/models/jobs_Job';
import { ImportsService } from '@app/api/generated/services/ImportsService';
import { JobsService } from '@app/api/generated/services/JobsService';
import { LibrariesService } from '@app/api/generated/services/LibrariesService';

/** Интервал опроса, пока есть активные задачи. SSE/WebSocket в backend нет — только polling. */
export const JOBS_POLL_INTERVAL_MS = 2000;

const STATUS_COLORS: Record<string, string> = {
  queued: 'default',
  running: 'processing',
  succeeded: 'green',
  failed: 'red',
  canceled: 'orange'
};

@Component({
  selector: 'app-admin-jobs',
  imports: [
    DatePipe,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzTableModule,
    NzTagComponent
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

  protected readonly jobs = signal<jobs_Job[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  /** Живые счётчики импорта по libraryId (только пока есть активные импорты). */
  protected readonly importProgress = signal<ReadonlyMap<string, catalog_ImportStatus>>(new Map());
  protected readonly libraryNames = signal<ReadonlyMap<string, string>>(new Map());
  protected readonly canceling = signal<ReadonlySet<string>>(new Set());

  private pollTimer: ReturnType<typeof setTimeout> | null = null;

  constructor() {
    inject(DestroyRef).onDestroy(() => this.clearPoll());
    this.loadLibraryNames();
    this.refresh();
  }

  /** Ручное обновление и старт опроса. */
  protected refresh(): void {
    this.clearPoll();
    this.fetchJobs();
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

  protected cancel(job: jobs_Job): void {
    const jobId = job.id;
    if (!jobId || this.canceling().has(jobId)) {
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

  private loadLibraryNames(): void {
    this.librariesService.getApiV1Libraries().subscribe({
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
    this.jobsService.getApiV1Jobs({ limit: 100 }).subscribe({
      next: (page) => {
        const items = page.items ?? [];
        this.jobs.set(items);
        this.loading.set(false);
        this.error.set(false);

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
      }
    });
  }

  private loadImportProgress(): void {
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
