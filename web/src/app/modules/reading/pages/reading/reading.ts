import { DatePipe } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  signal,
  viewChild
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, ParamMap, Router, RouterLink } from '@angular/router';
import { Subscription } from 'rxjs';
import { map } from 'rxjs/operators';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzPaginationComponent } from 'ng-zorro-antd/pagination';
import { NzProgressComponent } from 'ng-zorro-antd/progress';
import { NzSpinComponent } from 'ng-zorro-antd/spin';
import { NzTabsComponent, NzTabComponent } from 'ng-zorro-antd/tabs';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { httpserver_ReadingHistoryItem } from '@app/api/generated/models/httpserver_ReadingHistoryItem';
import type { httpserver_ReadingStatusShelfItem } from '@app/api/generated/models/httpserver_ReadingStatusShelfItem';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { AuthStore } from '@app/services/auth/auth-store';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingRow, ReadingCacheService } from '@app/services/reading/reading-cache.service';
import { ReadingStateService, ShelfStatus } from '@app/services/reading/reading.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { readerLink } from '@app/modules/reader/readable-formats';
import { Cover } from '@app/ui/cover/cover';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { SaveOfflineButton } from '@app/ui/save-offline-button/save-offline-button';
import { DownloadsPanel } from '../../downloads-panel/downloads-panel';
import { ReadingPrefs } from '../../reading-prefs';

/** Вкладки «Моего чтения»: полки по статусам, история и скачанные книги. */
export type ReadingTab = ShelfStatus | 'history' | 'downloads';

export const READING_TABS: readonly ReadingTab[] = ['reading', 'want', 'done', 'history', 'downloads'];

const PAGE_SIZE = 20;
/** Запас сентинела ленты до нижней кромки: догрузка начинается заранее. */
const SENTINEL_ROOT_MARGIN_PX = 400;

/** Состояние страницы из query-параметров (?tab=&page=) — постоянные ссылки. */
export function parseReadingQuery(params: ParamMap): { tab: ReadingTab; page: number } {
  const tab = params.get('tab') as ReadingTab | null;
  const page = Number(params.get('page'));
  return {
    tab: tab && READING_TABS.includes(tab) ? tab : 'reading',
    page: Number.isInteger(page) && page > 0 ? page : 1
  };
}

function shelfRow(item: httpserver_ReadingStatusShelfItem): ReadingRow | null {
  if (!item.publication) {
    return null;
  }
  return {
    key: `s:${item.status?.publicationId ?? item.publication.id}`,
    publication: item.publication,
    status: item.status?.status ?? 'none',
    statusUpdatedAt: item.status?.updatedAt,
    fraction: item.progress?.fraction,
    progressFileId: item.progress?.fileId,
    progressFormat: item.progress?.format
  };
}

function historyRow(item: httpserver_ReadingHistoryItem): ReadingRow | null {
  if (!item.publication) {
    return null;
  }
  return {
    key: `h:${item.event?.id ?? item.publication.id}`,
    publication: item.publication,
    status: 'none',
    sessionAt: item.event?.updatedAt,
    sessionFraction: item.event?.endFraction
  };
}

/**
 * «Моё чтение» (/reading): полки «Читаю/Хочу прочитать/Прочитано», история
 * и вкладка «На устройстве». Списки полок кэшируются в IndexedDB: без сети
 * они остаются живыми, а книги, которых нет в OPFS, блокируются для чтения.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reading',
  imports: [
    DatePipe,
    RouterLink,
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzPaginationComponent,
    NzProgressComponent,
    NzSpinComponent,
    NzTabsComponent,
    NzTabComponent,
    NzTooltipDirective,
    Cover,
    RadioGroup,
    SaveOfflineButton,
    DownloadsPanel
  ],
  templateUrl: './reading.html',
  styleUrl: './reading.scss'
})
export class ReadingPage {
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly reading = inject(ReadingStateService);
  private readonly prefs = inject(ReadingPrefs);
  private readonly network = inject(NetworkStatus);
  private readonly cache = inject(ReadingCacheService);
  private readonly downloads = inject(DownloadManager);
  private readonly sync = inject(SyncGateway);
  private readonly authStore = inject(AuthStore);

  protected readonly tabs = READING_TABS;
  protected readonly pageSize = PAGE_SIZE;
  protected readonly online = this.network.online;

  protected readonly tab = signal<ReadingTab>('reading');
  protected readonly page = signal(1);
  protected readonly total = signal(0);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  /** Список показан из локального снимка (без сети или при сбое сети). */
  protected readonly fromCache = signal(false);
  /** Файлы текущих строк, доступные локально без сети. */
  protected readonly availableIds = signal<ReadonlySet<string>>(new Set());

  protected readonly infinite = this.prefs.infiniteScroll;

  private readonly pageRows = signal<ReadingRow[]>([]);
  private readonly accumulated = signal<ReadingRow[]>([]);
  protected readonly loadingMore = signal(false);
  protected readonly moreError = signal(false);
  private readonly hasMoreSignal = signal(false);
  protected readonly hasMore = this.hasMoreSignal.asReadonly();
  private nextCursor = '';

  protected readonly rows = computed<ReadingRow[]>(() =>
    this.infinite() ? this.accumulated() : this.pageRows()
  );

  private activeRequest?: Subscription;
  private availabilitySeq = 0;
  private readonly sentinel = viewChild<ElementRef<HTMLElement>>('sentinel');

  constructor() {
    void this.downloads.ready();

    this.route.queryParamMap
      .pipe(
        map((params) => parseReadingQuery(params)),
        takeUntilDestroyed()
      )
      .subscribe(({ tab, page }) => {
        this.tab.set(tab);
        this.page.set(page);
        this.load();
      });

    // При возврате сети обновляем онлайн-вкладку свежими данными сервера.
    effect(() => {
      if (this.online() && this.tab() !== 'downloads' && this.fromCache()) {
        this.load();
      }
    });

    // Проверяем локальное наличие файлов для кнопок чтения/скачивания.
    effect(() => {
      const list = this.rows();
      // Перепроверяем и при изменении манифестов загрузок (книга докачалась).
      this.downloads.items();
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

    effect((onCleanup) => {
      if (!this.infinite() || this.tab() === 'downloads') {
        return;
      }
      const el = this.sentinel()?.nativeElement;
      if (!el || typeof IntersectionObserver === 'undefined') {
        return;
      }
      const observer = new IntersectionObserver(
        (entries) => {
          if (entries.some((entry) => entry.isIntersecting)) {
            this.loadMore();
          }
        },
        { rootMargin: `${SENTINEL_ROOT_MARGIN_PX}px` }
      );
      observer.observe(el);
      onCleanup(() => observer.disconnect());
    });

    effect((onCleanup) => {
      if (
        !this.infinite() ||
        this.tab() === 'downloads' ||
        this.loading() ||
        this.loadingMore() ||
        this.moreError() ||
        !this.hasMore()
      ) {
        return;
      }
      const el = this.sentinel()?.nativeElement;
      if (!el || typeof IntersectionObserver === 'undefined') {
        return;
      }
      const frame = requestAnimationFrame(() => {
        if (el.getBoundingClientRect().top <= window.innerHeight + SENTINEL_ROOT_MARGIN_PX) {
          this.loadMore();
        }
      });
      onCleanup(() => cancelAnimationFrame(frame));
    });
  }

  protected selectTab(index: number): void {
    const tab = this.tabs[index] ?? 'reading';
    if (tab !== this.tab()) {
      void this.router.navigate(['/reading'], { queryParams: { tab, page: null } });
    }
  }

  protected selectPage(page: number): void {
    void this.router.navigate(['/reading'], {
      queryParams: { tab: this.tab(), page: page > 1 ? page : null }
    });
  }

  protected load(): void {
    this.activeRequest?.unsubscribe();
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set(false);
    this.nextCursor = '';
    if (this.tab() === 'downloads') {
      this.loading.set(false);
      this.pageRows.set([]);
      this.accumulated.set([]);
      return;
    }
    if (!this.online()) {
      this.loading.set(false);
      void this.loadFromCache();
      return;
    }
    this.loading.set(true);
    this.accumulated.set([]);
    this.request(this.infinite() ? 1 : this.page(), '');
  }

  protected loadMore(): void {
    if (!this.infinite() || this.tab() === 'downloads' || this.loading() || this.loadingMore() || !this.hasMore()) {
      return;
    }
    this.moreError.set(false);
    this.loadingMore.set(true);
    this.request(0, this.nextCursor);
  }

  private request(page: number, cursor: string): void {
    const tab = this.tab();
    if (tab === 'downloads') {
      return;
    }
    const onError = (err: unknown) => {
      const offlineFailure = !this.online() || (err as { status?: number })?.status === 0;
      if (cursor) {
        this.loadingMore.set(false);
        this.moreError.set(true);
        return;
      }
      if (offlineFailure) {
        this.loading.set(false);
        void this.loadFromCache();
        return;
      }
      this.error.set(true);
      this.loading.set(false);
    };
    const onNext = (response: {
      items?: (httpserver_ReadingStatusShelfItem | httpserver_ReadingHistoryItem)[];
      total?: number;
      hasMore?: boolean;
      nextCursor?: string;
    }) => {
      const rows = (response.items ?? [])
        .map((item) => ('event' in item ? historyRow(item) : shelfRow(item)))
        .filter((row): row is ReadingRow => row !== null);
      this.fromCache.set(false);
      if (cursor) {
        this.accumulated.update((items) => [...items, ...rows]);
        this.loadingMore.set(false);
      } else {
        this.pageRows.set(rows);
        this.accumulated.set(rows);
        this.total.set(response.total ?? 0);
        this.loading.set(false);
        // Кэшируем первую страницу полки для живого офлайн-режима.
        void this.cache.save(this.userId(), tab, rows);
      }
      this.nextCursor = response.nextCursor ?? '';
      this.hasMoreSignal.set(response.hasMore ?? false);
    };

    this.activeRequest =
      tab === 'history'
        ? this.reading.history(page || 1, PAGE_SIZE, cursor || undefined).subscribe({ next: onNext, error: onError })
        : this.reading.shelf(tab, page || 1, PAGE_SIZE, cursor || undefined).subscribe({ next: onNext, error: onError });
  }

  private async loadFromCache(): Promise<void> {
    const tab = this.tab();
    if (tab === 'downloads') {
      return;
    }
    const snapshot = await this.cache.get(this.userId(), tab);
    // Пока читали IndexedDB, сеть могла вернуться и запустить свежий запрос.
    if (this.online() || this.tab() !== tab) {
      return;
    }
    const rows = snapshot?.rows ?? [];
    this.pageRows.set(rows);
    this.accumulated.set(rows);
    this.total.set(rows.length);
    this.hasMoreSignal.set(false);
    this.fromCache.set(true);
    this.error.set(false);
  }

  protected readLink(row: ReadingRow): { commands: string[]; queryParams: Record<string, string> } | null {
    return readerLink(
      row.progressFileId ?? row.publication.file?.id,
      row.progressFormat ?? row.publication.file?.format,
      row.publication.id,
      this.router.url
    );
  }

  protected fileIdOf(row: ReadingRow): string {
    return row.progressFileId ?? row.publication.file?.id ?? '';
  }

  protected isLocal(row: ReadingRow): boolean {
    return this.availableIds().has(this.fileIdOf(row));
  }

  protected refreshAvailability(): void {
    const files = this.rows()
      .map((row) => ({
        fileId: this.fileIdOf(row),
        format: row.progressFormat ?? row.publication.file?.format ?? 'fb2'
      }))
      .filter((file) => !!file.fileId);
    void this.downloads.checkLocal(files).then((available) => this.availableIds.set(available));
  }

  protected readonly readLabelKey = computed(() =>
    this.tab() === 'reading' ? 'reading.continueTitle' : 'publication.read'
  );

  protected authorsLine(row: ReadingRow): string {
    return (row.publication.authors ?? [])
      .map((author) => author.name)
      .filter(Boolean)
      .join(', ');
  }

  protected rowPercent(row: ReadingRow): number {
    return Math.round((row.sessionFraction ?? row.fraction ?? 0) * 100);
  }

  protected setStatus(row: ReadingRow, status: reading_Status): void {
    const publicationId = row.publication.id;
    if (!publicationId || status === row.status) {
      return;
    }
    if (!this.online()) {
      // Офлайн-правка полки: убираем из кэшированной полки и ставим status
      // в outbox SyncGateway — он применит изменение при возврате сети.
      void this.cache.removeFromShelves(this.userId(), publicationId);
      void this.sync.enqueue({
        entityType: 'status',
        entityId: publicationId,
        operation: 'upsert',
        updatedAt: new Date().toISOString(),
        data: { status }
      });
      this.pageRows.update((rows) => rows.filter((candidate) => candidate.key !== row.key));
      this.accumulated.update((rows) => rows.filter((candidate) => candidate.key !== row.key));
      this.total.update((total) => Math.max(0, total - 1));
      return;
    }
    void this.reading.putStatus(publicationId, status).then((saved) => {
      if (saved === null) {
        this.pageRows.set([...this.pageRows()]);
        this.accumulated.set([...this.accumulated()]);
        return;
      }
      void this.cache.removeFromShelves(this.userId(), publicationId);
      this.pageRows.update((rows) => rows.filter((candidate) => candidate.key !== row.key));
      this.accumulated.update((rows) => rows.filter((candidate) => candidate.key !== row.key));
      this.total.update((total) => Math.max(0, total - 1));
    });
  }

  private userId(): string {
    return this.authStore.user()?.id ?? '';
  }
}

export type { ReadingRow };
