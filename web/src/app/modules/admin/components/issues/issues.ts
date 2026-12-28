import { ChangeDetectionStrategy, Component, computed, effect, inject, input, output, signal, untracked } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { catalog_ScanIssue } from '@app/api/generated/models/catalog_ScanIssue';
import { ImportsService } from '@app/api/generated/services/ImportsService';
import { BcDatePipe } from '@app/services/i18n/date.pipe';
import { NetworkStatus } from '@app/services/network-status.service';
import { Confirm } from '@app/ui/confirm/confirm';
import { DataTable } from '@app/ui/data-table/data-table';

const PAGE_SIZE = 10;

const KNOWN_ISSUE_CODES = new Set([
  'file_info_error',
  'file_read_error',
  'metadata_parse_error',
  'inpx_parse_error',
  'archive_missing',
  'duplicate_record',
  'root_level_file',
  'parallel_series_directory',
  'multiple_series_in_directory',
  'metadata_directory_conflict',
  'metadata_value_conflict',
  'unparsed_filename',
  'duplicate_issue_number',
  'missing_issue_number',
  'archive_read_error',
  'comicinfo_parse_error',
  'no_pages'
]);

const ERROR_CODES = new Set([
  'file_info_error',
  'file_read_error',
  'metadata_parse_error',
  'inpx_parse_error',
  'archive_missing',
  'archive_read_error',
  'comicinfo_parse_error',
  'no_pages'
]);

const WARNING_CODES = new Set([
  'duplicate_record',
  'duplicate_issue_number',
  'root_level_file',
  'parallel_series_directory',
  'multiple_series_in_directory',
  'metadata_directory_conflict',
  'metadata_value_conflict'
]);

/** Цвет тега кода проблемы по серьёзности (красный — ошибка, оранжевый — конфликт/дубль). */
export function issueCodeColor(code: string): string {
  if (ERROR_CODES.has(code)) {
    return 'red';
  }
  if (WARNING_CODES.has(code)) {
    return 'orange';
  }
  return 'gold';
}

export interface IssueCodeCount {
  code: string;
  count: number;
  color: string;
}

/** Ошибки сканирования библиотеки; generationId — необязательный фильтр по поколению импорта. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-issues',
  imports: [
    FormsModule,
    BcDatePipe,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzIconDirective,
    NzTagComponent,
    NzTooltipDirective,
    Confirm,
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
  protected readonly byCode = signal<Record<string, number>>({});
  protected readonly selectedCode = signal('');
  protected readonly activeOnly = signal(true);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly cleaning = signal(false);
  protected readonly page = signal(1);
  protected readonly hasMore = signal(false);
  protected readonly total = signal<number | null>(null);
  protected readonly pageSize = PAGE_SIZE;

  protected readonly byId = (issue: catalog_ScanIssue) => issue.id;

  protected readonly codeCounts = computed<IssueCodeCount[]>(() =>
    Object.entries(this.byCode())
      .filter(([, count]) => count > 0)
      .map(([code, count]) => ({ code, count, color: issueCodeColor(code) }))
      .sort((a, b) => b.count - a.count || a.code.localeCompare(b.code))
  );

  /** Когда выбран конкретный поколением фильтр, active=true не нужен; очистка без id активного поколения неоднозначна. */
  protected readonly cleanupBlockedByActiveOnly = computed(() => this.activeOnly() && !this.generationId());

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

  protected toggleCodeFilter(code: string): void {
    this.selectedCode.set(this.selectedCode() === code ? '' : code);
    this.page.set(1);
    this.fetch();
  }

  protected clearCodeFilter(): void {
    if (!this.selectedCode()) {
      return;
    }
    this.selectedCode.set('');
    this.page.set(1);
    this.fetch();
  }

  protected toggleActiveOnly(value: boolean): void {
    this.activeOnly.set(value);
    this.page.set(1);
    this.fetch();
  }

  protected readonly codeColor = issueCodeColor;

  protected codeLabelKey(code: string): string {
    return KNOWN_ISSUE_CODES.has(code) ? `admin.issues.codeLabels.${code}` : '';
  }

  protected codeHintKey(code: string): string {
    return KNOWN_ISSUE_CODES.has(code) ? `admin.issues.codeHints.${code}` : '';
  }

  protected cleanup(): void {
    if (!this.online() || this.cleaning() || this.cleanupBlockedByActiveOnly()) {
      return;
    }
    this.cleaning.set(true);
    const selectedCode = this.selectedCode();
    this.importsService
      .postApiV1LibrariesIssuesCleanup({
        request: {
          libraryId: this.libraryId(),
          generationId: this.generationId() || undefined,
          codes: selectedCode ? [selectedCode] : undefined
        }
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
    const selectedCode = this.selectedCode();
    const generationId = this.generationId();
    this.importsService
      .getApiV1LibrariesIssues({
        libraryId: this.libraryId(),
        generationId: generationId || undefined,
        code: selectedCode ? [selectedCode] : undefined,
        active: !generationId && this.activeOnly() ? true : undefined,
        page: this.page(),
        pageSize: PAGE_SIZE
      })
      .subscribe({
        next: (result) => {
          if (seq !== this.requestSeq) {
            return;
          }
          this.items.set(result.items ?? []);
          this.byCode.set(result.byCode ?? {});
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
