import { ChangeDetectionStrategy, Component, effect, inject, signal, untracked } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzModalModule } from 'ng-zorro-antd/modal';
import { NzResultComponent } from 'ng-zorro-antd/result';
import { NzSkeletonComponent } from 'ng-zorro-antd/skeleton';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzStatisticComponent } from 'ng-zorro-antd/statistic';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import type { catalog_LibraryStats } from '@app/api/generated/models/catalog_LibraryStats';
import { ImportsService } from '@app/api/generated/services/ImportsService';
import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import { SearchService } from '@app/api/generated/services/SearchService';
import { NetworkStatus } from '@app/services/network-status.service';
import { JobLauncher } from '../../job-launcher';
import { AdminGenerationsSection } from '../../components/generations/generations';
import { AdminIssuesSection } from '../../components/issues/issues';

/** Детальная страница библиотеки: статистика, действия, поколения импорта и ошибки сканирования. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-library',
  imports: [
    FormsModule,
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzInputDirective,
    NzModalModule,
    NzResultComponent,
    NzSkeletonComponent,
    NzSpinComponent,
    NzStatisticComponent,
    NzTagComponent,
    NzTooltipDirective,
    AdminGenerationsSection,
    AdminIssuesSection
  ],
  templateUrl: './library.html',
  styleUrl: './library.scss'
})
export class AdminLibraryPage {
  private readonly librariesService = inject(LibrariesService);
  private readonly importsService = inject(ImportsService);
  private readonly searchService = inject(SearchService);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly router = inject(Router);
  private readonly network = inject(NetworkStatus);
  protected readonly launcher = inject(JobLauncher);

  protected readonly online = this.network.online;

  protected readonly libraryId = inject(ActivatedRoute).snapshot.paramMap.get('id') ?? '';

  protected readonly library = signal<catalog_Library | null>(null);
  protected readonly loading = signal(true);
  protected readonly notFound = signal(false);
  protected readonly error = signal(false);

  protected readonly stats = signal<catalog_LibraryStats | null>(null);
  protected readonly statsLoading = signal(false);
  protected readonly statsError = signal(false);
  /** Ячейки скелетона статистики (публикации, файлы, авторы, серии, ошибки). */
  protected readonly skeletonCells = [1, 2, 3, 4, 5, 6];

  /** Фильтр секции ошибок по поколению импорта ('' — все ошибки библиотеки). */
  protected readonly issuesGenerationId = signal('');

  protected readonly deleteOpen = signal(false);
  protected readonly deleting = signal(false);
  protected deleteConfirm = '';

  constructor() {
    // Загружаем при старте и при возврате сети; без сети бэк не дёргаем.
    effect(() => {
      if (this.online()) {
        untracked(() => this.load());
      } else {
        this.loading.set(false);
        this.statsLoading.set(false);
      }
    });
  }

  protected load(): void {
    if (!this.online()) {
      this.loading.set(false);
      return;
    }
    this.loading.set(true);
    this.error.set(false);
    this.notFound.set(false);
    this.librariesService.getApiV1Libraries({}).subscribe({
      next: (response) => {
        const found = (response.items ?? []).find((item) => item.id === this.libraryId) ?? null;
        this.library.set(found);
        this.notFound.set(!found);
        this.loading.set(false);
        if (found) {
          this.loadStats();
        }
      },
      error: () => {
        this.loading.set(false);
        this.error.set(true);
      }
    });
  }

  protected loadStats(): void {
    if (!this.online()) {
      this.statsLoading.set(false);
      return;
    }
    this.statsLoading.set(true);
    this.statsError.set(false);
    this.librariesService.getApiV1LibrariesStats({ libraryId: this.libraryId }).subscribe({
      next: (stats) => {
        this.stats.set(stats);
        this.statsLoading.set(false);
      },
      error: () => {
        this.statsLoading.set(false);
        this.statsError.set(true);
      }
    });
  }

  protected startImport(): void {
    this.launcher.launch(
      `${this.libraryId}:import`,
      () => this.importsService.postApiV1LibrariesImport({ request: { libraryId: this.libraryId } }),
      'admin.libraries.importQueued'
    );
  }

  protected startReindex(): void {
    this.launcher.launch(
      `${this.libraryId}:reindex`,
      () => this.searchService.postApiV1SearchReindex({ request: { libraryId: this.libraryId } }),
      'admin.libraries.reindexQueued'
    );
  }

  protected refreshAvailability(): void {
    this.launcher.launch(
      `${this.libraryId}:availability`,
      () => this.librariesService.postApiV1LibrariesRefreshAvailability({ request: { libraryId: this.libraryId } }),
      'admin.library.availabilityQueued'
    );
  }

  /** Обогащение файлов: хэши + аннотации одной фоновой задачей library.enrich. */
  protected enrichLibrary(): void {
    this.launcher.launch(
      `${this.libraryId}:enrich`,
      () => this.librariesService.postApiV1LibrariesEnrich({ request: { libraryId: this.libraryId } }),
      'admin.library.enrichQueued'
    );
  }

  protected cleanupLibrary(): void {
    this.launcher.launch(
      `${this.libraryId}:cleanup`,
      () => this.librariesService.postApiV1LibrariesCleanup({ request: { libraryId: this.libraryId } }),
      'admin.library.cleanupQueued'
    );
  }

  protected openDelete(): void {
    if (!this.online()) {
      return;
    }
    this.deleteConfirm = '';
    this.deleteOpen.set(true);
  }

  protected closeDelete(): void {
    if (!this.deleting()) {
      this.deleteOpen.set(false);
    }
  }

  /** Backend требует подтверждение точным именем библиотеки. */
  protected canDelete(): boolean {
    return (
      this.online() &&
      this.deleteConfirm.trim() !== '' &&
      this.deleteConfirm.trim() === (this.library()?.name ?? '')
    );
  }

  protected confirmDelete(): void {
    if (!this.canDelete() || this.deleting()) {
      return;
    }
    this.deleting.set(true);
    this.librariesService
      .postApiV1LibrariesDelete({ request: { libraryId: this.libraryId, confirm: this.deleteConfirm.trim() } })
      .subscribe({
        next: () => {
          this.deleting.set(false);
          this.deleteOpen.set(false);
          this.message.success(this.transloco.translate('admin.library.deleteQueued'));
          void this.router.navigate(['/admin/jobs']);
        },
        error: () => {
          this.deleting.set(false);
          this.message.error(this.transloco.translate('admin.library.deleteFailed'));
        }
      });
  }

  protected onShowIssues(generationId: string): void {
    this.issuesGenerationId.set(generationId);
  }
}
