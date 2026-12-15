import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, effect, inject, input, output, signal, untracked } from '@angular/core';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzPopconfirmDirective } from 'ng-zorro-antd/popconfirm';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { catalog_ScanIssue } from '@app/api/generated/models/catalog_ScanIssue';
import { ImportsService } from '@app/api/generated/services/ImportsService';
import { NetworkStatus } from '@app/services/network-status.service';
import { DataTable } from '@app/ui/data-table/data-table';

const PAGE_SIZE = 10;

/** Ошибки сканирования библиотеки; generationId — необязательный фильтр по поколению импорта. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-issues',
  imports: [
    DatePipe,
    TranslocoPipe,
    NzButtonComponent,
    NzIconDirective,
    NzPopconfirmDirective,
    NzTagComponent,
    NzTooltipDirective,
    DataTable
  ],
  templateUrl: './issues.html',
  styleUrl: './issues.scss'
})
export class AdminIssuesSection {
  readonly libraryId = input.required<string>();
  readonly generationId = input('');
  /** Пользователь снял фильтр по поколению. */
  readonly clearFilter = output<void>();

  private readonly importsService = inject(ImportsService);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);

  protected readonly online = inject(NetworkStatus).online;

  protected readonly items = signal<catalog_ScanIssue[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly cleaning = signal(false);
  protected readonly page = signal(1);
  protected readonly hasMore = signal(false);
  protected readonly total = signal<number | null>(null);
  protected readonly pageSize = PAGE_SIZE;

  protected readonly byId = (issue: catalog_ScanIssue) => issue.id;

  /** Счётчик запросов: ответы на устаревшие запросы (смена фильтра/страницы) игнорируются. */
  private requestSeq = 0;

  constructor() {
    effect(() => {
      this.libraryId();
      this.generationId();
      // Возврат сети перезагружает первую страницу.
      this.online();
      // untracked: fetch читает page(), иначе переход по страницам сбрасывал бы себя.
      untracked(() => {
        this.page.set(1);
        this.fetch();
      });
    });
  }

  /** Повторяет запрос текущей страницы. */
  protected reload(): void {
    this.fetch();
  }

  protected goToPage(page: number): void {
    if (page === this.page()) {
      return;
    }
    this.page.set(page);
    this.fetch();
  }

  protected cleanup(): void {
    if (!this.online() || this.cleaning()) {
      return;
    }
    this.cleaning.set(true);
    this.importsService
      .postApiV1LibrariesIssuesCleanup({
        request: { libraryId: this.libraryId(), generationId: this.generationId() || undefined }
      })
      .subscribe({
        next: (result) => {
          this.cleaning.set(false);
          this.message.success(
            this.transloco.translate('admin.issues.cleaned', { count: result['removed'] ?? 0 })
          );
          this.page.set(1);
          this.fetch();
        },
        error: () => {
          this.cleaning.set(false);
          this.message.error(this.transloco.translate('admin.issues.cleanupFailed'));
        }
      });
  }

  private fetch(): void {
    const seq = ++this.requestSeq;
    if (!this.online()) {
      this.loading.set(false);
      this.error.set(false);
      return;
    }
    this.loading.set(true);
    this.importsService
      .getApiV1LibrariesIssues({
        libraryId: this.libraryId(),
        generationId: this.generationId() || undefined,
        page: this.page(),
        pageSize: PAGE_SIZE
      })
      .subscribe({
        next: (result) => {
          if (seq !== this.requestSeq) {
            return;
          }
          this.items.set(result.items ?? []);
          this.hasMore.set(result.hasMore === true);
          this.total.set(result.total ?? null);
          this.loading.set(false);
          this.error.set(false);
        },
        error: () => {
          if (seq !== this.requestSeq) {
            return;
          }
          this.loading.set(false);
          this.error.set(true);
        }
      });
  }
}
