import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, DestroyRef, effect, inject, signal } from '@angular/core';
import { Router, RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCardComponent } from 'ng-zorro-antd/card';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzProgressComponent } from 'ng-zorro-antd/progress';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { LibrariesService } from '@app/api/generated/services/LibrariesService';
import { SearchService } from '@app/api/generated/services/SearchService';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { LIBRARY_KIND_BOOKS, LIBRARY_KIND_COMICS } from '@app/services/library-kind';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingRow, ReadingCacheService } from '@app/services/reading/reading-cache.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { readerLink } from '@app/modules/reader/readable-formats';
import { Cover } from '@app/ui/cover/cover';
import { PublicationCard } from '@app/ui/publication-card/publication-card';

const RECENT_PAGE_SIZE = 12;
const CONTINUE_PAGE_SIZE = 12;
/** Дебаунс живого обновления «Продолжить чтение» при входящем sync прогресса. */
export const CONTINUE_LIVE_DEBOUNCE_MS = 2500;

/**
 * Главная — дашборд: свежие поступления каталога и компактный список
 * библиотек. «Продолжить чтение» кэшируется в IndexedDB: офлайн блок
 * остаётся живым, а нескачанные книги блокируются для чтения.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-home',
  imports: [
    NgTemplateOutlet,
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCardComponent,
    NzEmptyComponent,
    NzProgressComponent,
    NzSpinComponent,
    NzTagComponent,
    Cover,
    PublicationCard
  ],
  templateUrl: './home.html',
  styleUrl: './home.scss'
})
export class HomePage {
  private readonly router = inject(Router);
  private readonly librariesService = inject(LibrariesService);
  private readonly searchService = inject(SearchService);
  private readonly reading = inject(ReadingStateService);
  private readonly network = inject(NetworkStatus);
  private readonly cache = inject(ReadingCacheService);
  private readonly downloads = inject(DownloadManager);
  private readonly authStore = inject(AuthStore);
  private readonly sync = inject(SyncGateway);
  private continueRefreshTimer: ReturnType<typeof setTimeout> | null = null;

  protected readonly online = this.network.online;

  protected readonly libraries = signal<catalog_Library[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);

  protected readonly recent = signal<catalog_Publication[]>([]);
  protected readonly recentLoading = signal(true);
  protected readonly recentError = signal(false);

  protected readonly readingEnabled = this.reading.enabled;
  protected readonly continueItems = signal<ReadingRow[]>([]);
  protected readonly continueLoading = signal(true);
  protected readonly continueError = signal(false);
  protected readonly continueFromCache = signal(false);
  protected readonly availableIds = signal<ReadonlySet<string>>(new Set());
  private availabilitySeq = 0;

  constructor() {
    void this.downloads.ready();

    const unsubscribeSync = this.sync.onDidApply((event) => {
      if ((event.entityType !== 'progress' && event.entityType !== 'status') || !this.reading.enabled()) {
        return;
      }
      if (this.continueRefreshTimer !== null) {
        clearTimeout(this.continueRefreshTimer);
      }
      this.continueRefreshTimer = setTimeout(() => {
        this.continueRefreshTimer = null;
        if (this.online()) {
          this.loadContinue(true);
        }
      }, CONTINUE_LIVE_DEBOUNCE_MS);
    });
    inject(DestroyRef).onDestroy(() => {
      unsubscribeSync();
      if (this.continueRefreshTimer !== null) {
        clearTimeout(this.continueRefreshTimer);
      }
    });

    effect(() => {
      const online = this.online();
      if (!online) {
        this.loading.set(false);
        this.recentLoading.set(false);
        this.continueLoading.set(false);
        void this.loadContinueFromCache();
        return;
      }
      this.loadLibraries();
      this.loadRecent();
      if (this.reading.enabled()) {
        this.loadContinue();
      }
    });

    effect(() => {
      const list = this.continueItems();
      const seq = ++this.availabilitySeq;
      const files = list
        .map((row) => ({
          fileId: row.progressFileId ?? row.publication.file?.id ?? '',
          format: row.progressFormat ?? row.publication.file?.format ?? 'fb2'
        }))
        .filter((file) => !!file.fileId);
      void this.downloads.checkLocal(files).then((available) => {
        if (seq === this.availabilitySeq) {
          this.availableIds.set(available);
        }
      });
    });
  }

  protected loadContinue(quiet = false): void {
    if (!this.online()) {
      if (!quiet) {
        void this.loadContinueFromCache();
      }
      return;
    }
    if (!quiet) {
      this.continueLoading.set(true);
    }
    this.continueError.set(false);
    this.reading.continueReading(1, CONTINUE_PAGE_SIZE).subscribe({
      next: (response) => {
        this.continueFromCache.set(false);
        const rows: ReadingRow[] = (response.items ?? [])
          .filter((item) => !!item.publication)
          .map((item) => ({
            key: `c:${item.publication?.id}`,
            publication: item.publication!,
            status: 'reading',
            fraction: item.progress?.fraction,
            progressFileId: item.progress?.fileId,
            progressFormat: item.progress?.format
          }));
        this.continueItems.set(rows);
        this.continueLoading.set(false);
        void this.cache.save(this.authStore.user()?.id ?? '', 'continue', rows);
      },
      error: () => {
        if (!quiet) {
          void this.loadContinueFromCache();
        }
      }
    });
  }

  private async loadContinueFromCache(): Promise<void> {
    const snapshot = await this.cache.get(this.authStore.user()?.id ?? '', 'continue');
    const rows = snapshot?.rows ?? [];
    this.continueItems.set(rows);
    this.continueFromCache.set(!this.online() || rows.length > 0);
    this.continueError.set(this.online() && rows.length === 0);
    this.continueLoading.set(false);
  }

  protected continueLink(row: ReadingRow): { commands: string[]; queryParams: Record<string, string> } | null {
    return readerLink(
      row.progressFileId ?? row.publication.file?.id,
      row.progressFormat ?? row.publication.file?.format,
      row.publication.id,
      this.router.url
    );
  }

  protected continuePercent(row: ReadingRow): number {
    return Math.round((row.fraction ?? 0) * 100);
  }

  protected isLocal(row: ReadingRow): boolean {
    return this.availableIds().has(row.progressFileId ?? row.publication.file?.id ?? '');
  }

  protected loadLibraries(): void {
    if (!this.online()) {
      this.loading.set(false);
      return;
    }
    this.loading.set(true);
    this.error.set(false);
    this.librariesService.getApiV1Libraries({}).subscribe({
      next: (response) => {
        this.libraries.set(response.items ?? []);
        this.loading.set(false);
      },
      error: () => {
        this.error.set(!this.online() ? false : true);
        this.loading.set(false);
      }
    });
  }

  protected loadRecent(): void {
    if (!this.online()) {
      this.recentLoading.set(false);
      return;
    }
    this.recentLoading.set(true);
    this.recentError.set(false);
    this.searchService
      .getApiV1SearchPublications({
        kind: LIBRARY_KIND_BOOKS,
        page: 1,
        pageSize: RECENT_PAGE_SIZE,
        sort: 'createdAt',
        order: 'desc'
      })
      .subscribe({
        next: (page) => {
          this.recent.set(page.items ?? []);
          this.recentLoading.set(false);
        },
        error: () => {
          this.recentError.set(this.online());
          this.recentLoading.set(false);
        }
      });
  }

  /** Книжная библиотека ведёт в /catalog, комиксная/манговая — в /comics (серии с фильтром по библиотеке). */
  protected libraryLink(library: catalog_Library): string[] {
    return library.kind === LIBRARY_KIND_COMICS ? ['/comics'] : ['/catalog'];
  }

  protected kindKey(library: catalog_Library): string {
    return library.kind === LIBRARY_KIND_COMICS ? 'library.kind.comics' : 'library.kind.books';
  }

  protected sourceKey(library: catalog_Library): string {
    return library.sourceType === 'inpx' ? 'library.source.inpx' : 'library.source.folder';
  }
}
