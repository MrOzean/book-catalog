import { DatePipe } from '@angular/common';
import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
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
import { internalReturnTo } from '@app/services/navigation/return-url';
import { ViewStateService, ViewStateSnapshot } from '@app/services/navigation/view-state.service';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { ReadingRow, ReadingCacheService } from '@app/services/reading/reading-cache.service';
import { ReadingStateService, ShelfStatus } from '@app/services/reading/reading.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { SyncClock } from '@app/services/sync/sync-clock.service';
import { readerLink } from '@app/modules/reader/readable-formats';
import { AddToShelf } from '@app/ui/add-to-shelf/add-to-shelf';
import { Cover } from '@app/ui/cover/cover';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { SaveOfflineButton } from '@app/ui/save-offline-button/save-offline-button';
import { DownloadsPanel } from '../../downloads-panel/downloads-panel';
import { ReadingPrefs } from '../../reading-prefs';
import { ShelvesPanel } from '../../shelves-panel/shelves-panel';
import { SmartListsPanel } from '../../smart-lists-panel/smart-lists-panel';

/** Вкладки «Моего чтения»: полки по статусам, личные полки, умные списки, история и скачанные книги. */
export type ReadingTab = ShelfStatus | 'shelves' | 'smartLists' | 'history' | 'downloads';

export const READING_TABS: readonly ReadingTab[] = [
  'reading',
  'want',
  'done',
  'shelves',
  'smartLists',
  'history',
  'downloads'
];

const PAGE_SIZE = 20;
/** Запас сентинела ленты до нижней кромки: догрузка начинается заранее. */
const SENTINEL_ROOT_MARGIN_PX = 400;

/** Состояние страницы из query-параметров (?tab=&page=&shelf=&list=) — постоянные ссылки. */
export interface ReadingQuery {
  tab: ReadingTab;
  page: number;
  /** Выбранная личная полка на вкладке shelves. */
  shelf: string;
  /** Выбранный умный список на вкладке smartLists. */
  list: string;
}

export function parseReadingQuery(params: ParamMap): ReadingQuery {
  const tab = params.get('tab') as ReadingTab | null;
  const page = Number(params.get('page'));
  const resolvedTab = tab && READING_TABS.includes(tab) ? tab : 'reading';
  return {
    tab: resolvedTab,
    page: Number.isInteger(page) && page > 0 ? page : 1,
    shelf: resolvedTab === 'shelves' ? (params.get('shelf') ?? '') : '',
    list: resolvedTab === 'smartLists' ? (params.get('list') ?? '') : ''
  };
}

export function readingQueryToParams(query: ReadingQuery): Record<string, string> {
  const params: Record<string, string> = {};
  if (query.tab !== 'reading') {
    params['tab'] = query.tab;
  }
  const pageRelevant =
    query.tab !== 'shelves' &&
    query.tab !== 'downloads' &&
    (query.tab !== 'smartLists' || !!query.list);
  if (pageRelevant && query.page > 1) {
    params['page'] = String(query.page);
  }
  if (query.tab === 'shelves' && query.shelf) {
    params['shelf'] = query.shelf;
  }
  if (query.tab === 'smartLists' && query.list) {
    params['list'] = query.list;
  }
  return params;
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
    AddToShelf,
    DownloadsPanel,
    ShelvesPanel,
    SmartListsPanel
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
  private readonly clock = inject(SyncClock);
  private readonly authStore = inject(AuthStore);
  private readonly viewState = inject(ViewStateService);

  protected readonly tabs = READING_TABS;
  protected readonly pageSize = PAGE_SIZE;
  protected readonly online = this.network.online;

  protected readonly tab = signal<ReadingTab>('reading');
  protected readonly page = signal(1);
  /** Выбранная личная полка (вкладка shelves) — синхронизируется с URL. */
  protected readonly shelf = signal('');
  /** Выбранный умный список (вкладка smartLists) — синхронизируется с URL. */
  protected readonly list = signal('');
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

  /** Восстановление сохранённого состояния страницы (query/прокрутка/порции ленты). */
  private readonly locator: ViewStateLocator<ReadingQuery>;
  private restorePagesTarget = 0;
  private restoreQueryKey = '';
  private loadedPages = 1;

  constructor() {
    void this.downloads.ready();

    this.locator = new ViewStateLocator<ReadingQuery>(
      this.viewState,
      this.route,
      this.router,
      {
        key: 'reading',
        parse: parseReadingQuery,
        toParams: readingQueryToParams,
        keyOf: (query) => this.viewStateKey(query)
      }
    );
    const restored = this.locator.restoredQuery;
    if (restored) {
      this.tab.set(restored.tab);
      this.page.set(restored.page);
      this.shelf.set(restored.shelf);
      this.list.set(restored.list);
    }
    if (this.locator.restoreKey) {
      this.restoreQueryKey = this.locator.restoreKey;
      if (this.infinite()) {
        this.restorePagesTarget = Math.max(
          1,
          Number(this.locator.extra('infinitePages')) || 1
        );
      }
    }

    this.locator
      .query$()
      .pipe(takeUntilDestroyed())
      .subscribe((query) => this.applyQueryState(query));
    if (restored) {
      this.applyQueryState(restored);
    }

    const cleanupScroll = this.viewState.trackScroll('reading', () => this.savedSnapshot());
    inject(DestroyRef).onDestroy(() => {
      cleanupScroll();
      this.saveState();
      this.locator.cancelScrollRestore();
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
      if (!this.infinite() || this.tab() === 'downloads' || this.tab() === 'shelves' || this.tab() === 'smartLists') {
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

  private viewStateKey(query: ReadingQuery): string {
    return `${query.tab}:${query.page}:${query.shelf}:${query.list}`;
  }

  private currentQuery(): ReadingQuery {
    return {
      tab: this.tab(),
      page: this.page(),
      shelf: this.shelf(),
      list: this.list()
    };
  }

  private navigateReading(query: ReadingQuery, replaceUrl = false): void {
    void this.router.navigate(['/reading'], {
      queryParams: readingQueryToParams(query),
      replaceUrl
    });
  }

  private applyQueryState(query: ReadingQuery): void {
    const key = this.viewStateKey(query);
    if (key !== this.restoreQueryKey) {
      this.locator.cancelScrollRestore();
      this.restorePagesTarget = 0;
      this.restoreQueryKey = '';
      this.loadedPages = 1;
    }
    this.tab.set(query.tab);
    this.page.set(query.page);
    this.shelf.set(query.shelf);
    this.list.set(query.list);
    this.load();
    this.saveState();
  }

  private snapshotExtras(query: ReadingQuery, existing: ViewStateSnapshot | null): Record<string, unknown> {
    const key = this.viewStateKey(query);
    const same = existing?.['queryKey'] === key;
    const feedTab = query.tab !== 'downloads' && query.tab !== 'shelves' && query.tab !== 'smartLists';
    const infinitePages =
      this.infinite() && feedTab
        ? this.locator.ready
          ? Math.max(this.loadedPages, this.restorePagesTarget || 1)
          : same
            ? existing?.['infinitePages']
            : undefined
        : undefined;
    return { infinitePages };
  }

  private savedSnapshot(): ViewStateSnapshot | null {
    const query = this.currentQuery();
    return this.locator.snapshot(query, (existing) => this.snapshotExtras(query, existing));
  }

  private saveState(): void {
    if (!this.locator.enabled) {
      return;
    }
    const query = this.currentQuery();
    this.locator.save(query, (existing) => this.snapshotExtras(query, existing));
  }

  protected selectTab(index: number): void {
    const tab = this.tabs[index] ?? 'reading';
    if (tab !== this.tab()) {
      this.navigateReading({ tab, page: 1, shelf: '', list: '' });
    }
  }

  protected selectPage(page: number): void {
    this.navigateReading({
      ...this.currentQuery(),
      page: page > 0 ? page : 1
    });
  }

  /** Выбор полки/списка из панели: состояние храним в URL (назад/ссылки/обновление). */
  protected onShelfChange(event: { id: string; replace: boolean }): void {
    this.navigateReading({ tab: 'shelves', page: 1, shelf: event.id, list: '' }, event.replace);
  }

  protected onSmartListChange(event: { id: string; page: number; replace: boolean }): void {
    this.navigateReading(
      { tab: 'smartLists', page: event.page > 0 ? event.page : 1, shelf: '', list: event.id },
      event.replace
    );
  }

  /** Содержимое полки/списка отрисовано — можно применять сохранённую прокрутку. */
  protected onPanelReady(): void {
    this.locator.finishScrollRestore();
  }

  protected load(): void {
    this.activeRequest?.unsubscribe();
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set(false);
    this.nextCursor = '';
    this.loadedPages = 1;
    if (this.tab() === 'downloads' || this.tab() === 'shelves' || this.tab() === 'smartLists') {
      this.loading.set(false);
      this.pageRows.set([]);
      this.accumulated.set([]);
      this.locator.markReady();
      this.restorePagesTarget = 0;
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
    if (!this.infinite() || this.tab() === 'downloads' || this.tab() === 'shelves' || this.tab() === 'smartLists' || this.loading() || this.loadingMore() || !this.hasMore()) {
      return;
    }
    this.moreError.set(false);
    this.loadingMore.set(true);
    this.request(0, this.nextCursor);
  }

  private request(page: number, cursor: string): void {
    const tab = this.tab();
    if (tab === 'downloads' || tab === 'shelves' || tab === 'smartLists') {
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
        this.loadedPages += 1;
      } else {
        this.pageRows.set(rows);
        this.accumulated.set(rows);
        this.total.set(response.total ?? 0);
        this.loading.set(false);
        this.loadedPages = 1;
        // Кэшируем первую страницу полки для живого офлайн-режима.
        void this.cache.save(this.userId(), tab, rows);
      }
      this.nextCursor = response.nextCursor ?? '';
      this.hasMoreSignal.set(response.hasMore ?? false);
      this.locator.markReady();
      if (this.infinite() && this.restorePagesTarget > 1) {
        if (
          this.loadedPages < this.restorePagesTarget &&
          (response.hasMore ?? false) &&
          this.nextCursor
        ) {
          if (cursor) {
            this.loadMore();
            return;
          }
        } else {
          this.restorePagesTarget = 0;
          this.restoreQueryKey = '';
          this.locator.finishScrollRestore();
        }
      } else if (!cursor) {
        this.restorePagesTarget = 0;
        this.restoreQueryKey = '';
        this.locator.finishScrollRestore();
      }
      this.saveState();
      if (!cursor && this.infinite() && this.restorePagesTarget > 1) {
        this.loadMore();
      }
    };

    this.activeRequest =
      tab === 'history'
        ? this.reading.history(page || 1, PAGE_SIZE, cursor || undefined).subscribe({ next: onNext, error: onError })
        : this.reading.shelf(tab, page || 1, PAGE_SIZE, cursor || undefined).subscribe({ next: onNext, error: onError });
  }

  private async loadFromCache(): Promise<void> {
    const tab = this.tab();
    if (tab === 'downloads' || tab === 'shelves' || tab === 'smartLists') {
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
    this.locator.markReady();
    this.restorePagesTarget = 0;
    this.locator.finishScrollRestore();
    this.saveState();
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

  /** Источник перехода для кнопки «Назад» в карточке публикации. */
  protected returnQueryParams(): Record<string, string> {
    const returnTo = internalReturnTo(this.router.url);
    return returnTo ? { returnTo } : {};
  }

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
      const stamp = this.clock.stamp();
      void this.cache.removeFromShelves(this.userId(), publicationId);
      void this.sync.enqueue({
        entityType: 'status',
        entityId: publicationId,
        operation: 'upsert',
        updatedAt: stamp.updatedAt,
        hlc: stamp.hlc,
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
