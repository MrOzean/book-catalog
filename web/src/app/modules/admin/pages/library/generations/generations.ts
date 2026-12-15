import { DatePipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, effect, inject, input, output, signal, untracked } from '@angular/core';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzPopconfirmDirective } from 'ng-zorro-antd/popconfirm';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { catalog_ImportGeneration } from '@app/api/generated/models/catalog_ImportGeneration';
import { ImportsService } from '@app/api/generated/services/ImportsService';
import { NetworkStatus } from '@app/services/network-status.service';
import { DataTable } from '@app/ui/data-table/data-table';

const PAGE_SIZE = 10;

const STATUS_COLORS: Record<string, string> = {
  staging: 'processing',
  published: 'green',
  failed: 'red',
  archived: 'default'
};

/** История поколений импорта библиотеки с пагинацией и очисткой архивных. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-generations',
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
  templateUrl: './generations.html',
  styleUrl: './generations.scss'
})
export class AdminGenerationsSection {
  readonly libraryId = input.required<string>();
  /** Пользователь запросил ошибки сканирования конкретного поколения. */
  readonly showIssues = output<string>();

  private readonly importsService = inject(ImportsService);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);

  protected readonly online = inject(NetworkStatus).online;

  protected readonly items = signal<catalog_ImportGeneration[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly cleaning = signal(false);
  protected readonly page = signal(1);
  protected readonly hasMore = signal(false);
  protected readonly total = signal<number | null>(null);
  protected readonly pageSize = PAGE_SIZE;

  protected readonly byId = (generation: catalog_ImportGeneration) => generation.id;

  /** Счётчик запросов: ответы на устаревшие запросы (смена libraryId/страницы) игнорируются. */
  private requestSeq = 0;

  constructor() {
    effect(() => {
      this.libraryId();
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

  protected statusColor(generation: catalog_ImportGeneration): string {
    return STATUS_COLORS[generation.status ?? ''] ?? 'default';
  }

  protected cleanup(): void {
    if (!this.online() || this.cleaning()) {
      return;
    }
    this.cleaning.set(true);
    this.importsService
      .postApiV1LibrariesGenerationsCleanup({ request: { libraryId: this.libraryId() } })
      .subscribe({
        next: (result) => {
          this.cleaning.set(false);
          this.message.success(
            this.transloco.translate('admin.generations.cleaned', { count: result['removed'] ?? 0 })
          );
          this.page.set(1);
          this.fetch();
        },
        error: () => {
          this.cleaning.set(false);
          this.message.error(this.transloco.translate('admin.generations.cleanupFailed'));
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
      .getApiV1LibrariesGenerations({ libraryId: this.libraryId(), page: this.page(), pageSize: PAGE_SIZE })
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
