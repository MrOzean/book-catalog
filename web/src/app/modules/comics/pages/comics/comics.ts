import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  computed,
  effect,
  inject,
  signal,
  untracked,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { map, type Observable, Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzMessageService } from 'ng-zorro-antd/message';

import { ComicsService } from '@app/api/generated/services/ComicsService';
import type { catalog_ComicFolderItem } from '@app/api/generated/models/catalog_ComicFolderItem';
import type { catalog_ComicFolderPage } from '@app/api/generated/models/catalog_ComicFolderPage';
import type { catalog_ComicLibraryFolderSummary } from '@app/api/generated/models/catalog_ComicLibraryFolderSummary';
import type { catalog_ComicPublisherFacet } from '@app/api/generated/models/catalog_ComicPublisherFacet';
import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import type { catalog_ComicSeriesPage } from '@app/api/generated/models/catalog_ComicSeriesPage';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { catalog_PublicationPage } from '@app/api/generated/models/catalog_PublicationPage';
import type { httpserver_ComicPublishersResponse } from '@app/api/generated/models/httpserver_ComicPublishersResponse';
import { COMIC_SOURCE_FORMATS } from '@app/services/books/book-source-resolver';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { downloadToPublication } from '@app/services/books/download-publication';
import { NetworkStatus } from '@app/services/network-status.service';
import { LIBRARY_KIND_COMICS } from '@app/services/library-kind';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { ViewStateService, ViewStateSnapshot } from '@app/services/navigation/view-state.service';
import { PublicationFacetValues } from '@app/services/publication-filters/publication-facet-values';
import { SeriesStatusStore, type SeriesStatusValue } from '@app/services/reading/series-status.service';
import { CoverLoader } from '@app/ui/cover/cover-loader';
import { PublicationCard } from '@app/ui/publication-card/publication-card';
import { FilterChips, type FilterChipItem } from '@app/ui/filter-chips/filter-chips';
import { backendErrorMessage } from '@app/modules/catalog/pages/catalog/catalog-search';
import { ComicFeedCache } from '../../comic-feed-cache';
import { ComicsPrefs } from '../../comics-prefs';
import {
  COMICS_PAGE_SIZE,
  COMICS_RESTORE_PAGE_SIZE,
  activeComicFilterChips,
  comicsQueryToParams,
  foldersRequestParams,
  issuesRequestParams,
  parseComicsQuery,
  removeComicFilterChip,
  seriesRequestParams,
  type ComicsQuery,
  type ComicsView,
} from '../../comics-query';
import { ComicFiltersDrawer } from '../../components/comic-filters-drawer/comic-filters-drawer';
import { ComicHierarchyNav } from '../../components/comic-hierarchy-nav/comic-hierarchy-nav';
import { ComicPanelDrawer } from '../../components/comic-panel-drawer/comic-panel-drawer';
import { ComicResults } from '../../components/comic-results/comic-results';
import { ComicToolbar } from '../../components/comic-toolbar/comic-toolbar';

/** Сохранённое состояние каталога комиксов: query + прокрутка и порции ленты. */
interface ComicsSavedState extends ViewStateSnapshot {
  query?: Record<string, string | string[]>;
  queryKey?: string;
  scrollY?: number;
  infiniteItems?: number;
  anchorId?: string;
  anchorOffset?: number;
}

/** Сколько кадров ждём появления карточки-якоря после обновления сигналов списка. */
const ANCHOR_WAIT_MAX_FRAMES = 15;

/**
 * На SQLite-browse публикаций (выпуски комиксов) backend не присылает total
 * (без тяжёлого COUNT(*)) — подставляем оценку по странице, чтобы пейджер знал
 * о следующей странице и список не выглядел пустым при непустых items.
 */
export function pageTotalOrEstimate(
  total: number | undefined,
  page: number,
  pageSize: number,
  itemCount: number,
  hasMore: boolean
): number {
  if (total !== undefined && total !== null) {
    return total;
  }
  const startOfPage = (Math.max(1, page) - 1) * pageSize;
  return hasMore ? startOfPage + pageSize + 1 : startOfPage + itemCount;
}

interface FeedChunkOptions {
  pageNumber: number;
  cursor: string;
  pageSize: number;
  initial: boolean;
}

/** Нормализованная порция серий/выпусков независимо от эндпоинта (series / folders / publishers). */
interface NormalizedChunk {
  items: Array<catalog_ComicSeries | catalog_Publication>;
  total: number;
  hasMore: boolean;
  nextCursor: string;
  meta?: {
    libraries: catalog_ComicLibraryFolderSummary[];
    folders: catalog_ComicFolderItem[];
  };
  publishers?: catalog_ComicPublisherFacet[];
}

/** Каталог комиксов и манги (/comics): серии и выпуски с фильтрами ComicInfo в URL. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-comics',
  imports: [
    TranslocoPipe,
    NzAlertComponent,
    NzEmptyComponent,
    PublicationCard,
    ComicFiltersDrawer,
    ComicHierarchyNav,
    ComicPanelDrawer,
    ComicResults,
    ComicToolbar,
    FilterChips,
  ],
  templateUrl: './comics.html',
  styleUrl: './comics.scss'
})
export class ComicsPage {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly comicsService = inject(ComicsService);
  private readonly facets = inject(PublicationFacetValues);
  private readonly network = inject(NetworkStatus);
  private readonly downloads = inject(DownloadManager);
  private readonly viewState = inject(ViewStateService);
  private readonly messages = inject(NzMessageService);
  private readonly coverLoader = inject(CoverLoader);
  private readonly feedCache = inject(ComicFeedCache);
  protected readonly seriesStatusStore = inject(SeriesStatusStore);
  protected readonly prefs = inject(ComicsPrefs);

  protected readonly online = this.network.online;
  /** Режим списка задаётся маршрутом (/comics — серии, /comics/issues — выпуски). */
  private readonly view: ComicsView = this.route.snapshot.data['view'] === 'issues' ? 'issues' : 'series';
  private readonly stateKey = this.view === 'issues' ? 'comics:issues' : 'comics:series';
  protected readonly query = signal<ComicsQuery>(
    parseComicsQuery(this.route.snapshot.queryParamMap, this.view),
  );
  protected readonly seriesItems = signal<catalog_ComicSeries[]>([]);
  protected readonly issueItems = signal<catalog_Publication[]>([]);
  protected readonly folderItems = signal<catalog_ComicFolderItem[]>([]);
  protected readonly librarySummaries = signal<catalog_ComicLibraryFolderSummary[]>([]);
  protected readonly publisherItems = signal<catalog_ComicPublisherFacet[]>([]);
  protected readonly total = signal(0);
  protected readonly hasMore = signal(false);
  protected readonly loading = signal(true);
  protected readonly loadingMore = signal(false);
  protected readonly moreError = signal(false);
  protected readonly error = signal(false);
  protected readonly libraries = signal<catalog_Library[]>([]);
  protected readonly filtersOpen = signal(false);
  protected readonly panelOpen = signal(false);

  // Общий режим контрола года на тулбаре и в дровере.
  protected readonly yearRangeMode = signal(false);

  protected readonly pageSize = COMICS_PAGE_SIZE;
  protected readonly infinite = computed(() => this.prefs.infiniteScroll());
  protected readonly cardLayout = computed(() => this.prefs.cardLayout());
  protected readonly returnUrl = computed(() => this.router.url);
  protected readonly seriesStatusEnabled = computed(() => this.seriesStatusStore.enabled());
  protected readonly seriesStatusMap = computed<ReadonlyMap<string, 'want' | 'reading' | 'done' | 'none'>>(() => {
    const map = new Map<string, 'want' | 'reading' | 'done' | 'none'>();
    for (const [id, doc] of this.seriesStatusStore.bySeriesId()) {
      map.set(id, doc.status);
    }
    return map;
  });
  protected readonly libraryName = computed(
    () => this.libraries().find((lib) => lib.id === this.query().libraryId)?.name ?? ''
  );
  /** Корень режима папок/издателей: показываем только карточки библиотек или издателей. */
  protected readonly hierarchyOnly = computed(() => {
    if (this.view !== 'series') {
      return false;
    }
    const query = this.query();
    return (
      (query.group === 'folder' && !query.libraryId) ||
      (query.group === 'publisher' && query.publishers.length === 0 && !query.emptyPublisher)
    );
  });
  protected readonly hasHierarchyCards = computed(
    () =>
      this.librarySummaries().length > 0 ||
      this.folderItems().length > 0 ||
      this.publisherItems().length > 0
  );
  protected readonly chips = computed<FilterChipItem[]>(() => {
    const libraryName = this.libraryName();
    return activeComicFilterChips(this.query()).map((chip) =>
      chip.id === 'libraryId' && libraryName ? { ...chip, value: libraryName } : chip
    );
  });

  /** Офлайн-витрина выпусков из готовых манифестов загрузок (локальный поиск по тексту). */
  protected readonly offlineIssues = computed<catalog_Publication[]>(() => {
    if (this.online()) {
      return [];
    }
    const needle = this.query().search.trim().toLowerCase();
    return this.downloads
      .items()
      .filter((doc) => doc.state === 'ready')
      .filter((doc) => doc.kind === 'comics' || COMIC_SOURCE_FORMATS.includes(doc.format.toLowerCase()))
      .filter((doc) => {
        if (!needle) {
          return true;
        }
        const haystack = [doc.title, ...(doc.authors ?? []), doc.seriesName ?? ''].join(' ').toLowerCase();
        return haystack.includes(needle);
      })
      .map(downloadToPublication);
  });

  private requestSub?: Subscription;
  private wasOnline = this.online();
  private readonly locator: ViewStateLocator<ComicsQuery>;
  private activeQueryKey = '';
  private loadedQueryKey = '';
  private feedNextCursor = '';
  private feedPageLoaded = 0;
  private restoreItemsTarget = 0;
  private restoreQueryKey = '';
  private restoreAnchor: { id: string; offset: number } | null = null;

  constructor() {
    void this.facets.libraries(LIBRARY_KIND_COMICS).then((libraries) => this.libraries.set(libraries));
    void this.downloads.ready();
    // При смене сети (офлайн ↔ онлайн) переключаем витрину без лишних запросов в офлайне.
    effect(() => {
      const online = this.online();
      if (online !== this.wasOnline) {
        this.wasOnline = online;
        untracked(() => this.load(this.query()));
      }
    });

    this.locator = new ViewStateLocator<ComicsQuery>(this.viewState, this.route, this.router, {
      key: this.stateKey,
      parse: (params) => parseComicsQuery(params, this.view),
      toParams: comicsQueryToParams,
      keyOf: (query) => this.queryKeyOf(query)
    });
    const restored = this.locator.restoredQuery;
    if (restored) {
      this.query.set(restored);
    }
    if (this.locator.restoreKey) {
      this.restoreQueryKey = this.locator.restoreKey;
      if (this.infinite()) {
        const savedItems = this.locator.extra<number>('infiniteItems');
        if (typeof savedItems === 'number' && Number.isFinite(savedItems) && savedItems > 0) {
          this.restoreItemsTarget = Math.max(1, Math.round(savedItems));
        }
      }
      const anchorId = this.locator.extra<string>('anchorId');
      const anchorOffset = this.locator.extra<number>('anchorOffset');
      if (typeof anchorId === 'string' && anchorId && typeof anchorOffset === 'number') {
        this.restoreAnchor = { id: anchorId, offset: anchorOffset };
      }
    }

    const initial = this.query();
    this.yearRangeMode.set(
      initial.yearMin > 0 && initial.yearMax > 0 && initial.yearMin !== initial.yearMax
    );

    this.locator.query$().pipe(takeUntilDestroyed()).subscribe((next) => {
      this.applyQuery(next);
    });
    if (restored) {
      this.applyQuery(restored);
    }

    const cleanupScroll = this.viewState.trackScroll(this.stateKey, () => this.savedSnapshot());
    inject(DestroyRef).onDestroy(() => {
      cleanupScroll();
      this.saveState();
      this.locator.cancelScrollRestore();
      this.requestSub?.unsubscribe();
    });
  }

  protected patch(patch: Partial<ComicsQuery>): void {
    const next = { ...this.query(), ...patch };
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: comicsQueryToParams(next),
      replaceUrl: !patch.page || patch.page <= 1
    });
  }

  protected onSearch(search: string): void {
    this.patch({ search, sort: '', page: 1 });
  }

  protected onMediumChange(medium: ComicsQuery['medium']): void {
    this.patch({ medium, page: 1 });
  }

  protected removeChip(id: string): void {
    this.patch(removeComicFilterChip(this.query(), id));
  }

  protected goToPage(page: number): void {
    if (page >= 1) {
      this.patch({ page });
    }
  }

  protected retry(): void {
    this.load(this.query());
  }

  protected async onSeriesStatusChange(event: {
    seriesId: string;
    status: SeriesStatusValue | 'none';
    seriesName?: string;
  }): Promise<void> {
    await this.seriesStatusStore.setStatus(event.seriesId, event.status, event.seriesName);
    const active = this.query().seriesStatus;
    if (active && event.status !== active) {
      // Серверная фильтрация по seriesStatus: карточка должна уйти/появиться в выдаче.
      this.retry();
    }
  }

  /** Догрузка следующей порции в режиме бесконечной ленты. */
  protected loadMore(): void {
    if (!this.infinite() || this.loading() || this.loadingMore() || !this.hasMore()) {
      return;
    }
    const query = this.query();
    this.requestFeedChunk(query, {
      pageNumber: this.feedPageLoaded + 1,
      cursor: this.feedNextCursor,
      pageSize: COMICS_PAGE_SIZE,
      initial: false
    });
  }

  private queryKeyOf(query: ComicsQuery): string {
    return JSON.stringify({ ...query, page: 0 });
  }

  private applyQuery(query: ComicsQuery): void {
    const queryKey = this.queryKeyOf(query);
    if (queryKey !== this.activeQueryKey) {
      this.activeQueryKey = queryKey;
      this.feedNextCursor = '';
      this.feedPageLoaded = 0;
    }
    this.query.set(query);
    if (queryKey !== this.restoreQueryKey) {
      this.locator.cancelScrollRestore();
      this.restoreItemsTarget = 0;
      this.restoreQueryKey = '';
      this.restoreAnchor = null;
    }
    this.load(query);
    this.saveState();
  }

  private snapshotExtras(query: ComicsQuery, existing: ComicsSavedState | null): Record<string, unknown> {
    const queryKey = this.queryKeyOf(query);
    const sameAsExisting = existing?.queryKey === queryKey;
    const loaded = this.loadedQueryKey === queryKey;
    const count = query.view === 'issues' ? this.issueItems().length : this.seriesItems().length;
    const infiniteItems = !this.infinite()
      ? undefined
      : loaded
        ? Math.max(1, count, this.restoreItemsTarget > 0 ? this.restoreItemsTarget : 0)
        : sameAsExisting
          ? existing?.infiniteItems
          : undefined;

    let anchorId = sameAsExisting ? existing?.anchorId : undefined;
    let anchorOffset = sameAsExisting ? existing?.anchorOffset : undefined;
    // Во время восстановления якорь не пересчитываем с верхней позиции окна.
    if (loaded && !this.locator.restoring) {
      const captured = this.captureAnchor();
      if (captured) {
        anchorId = captured.id;
        anchorOffset = captured.offset;
      }
    }
    const extras: Record<string, unknown> = { infiniteItems };
    if (typeof anchorId === 'string' && anchorId && typeof anchorOffset === 'number') {
      extras['anchorId'] = anchorId;
      extras['anchorOffset'] = anchorOffset;
    }
    return extras;
  }

  /** Первая видимая карточка выдачи и её top относительно вьюпорта. */
  private captureAnchor(): { id: string; offset: number } | null {
    if (typeof window === 'undefined' || (!this.seriesItems().length && !this.issueItems().length)) {
      return null;
    }
    const currentIds = new Set(
      this.query().view === 'issues'
        ? this.issueItems().map((item) => item.id)
        : this.seriesItems().map((item) => item.id)
    );
    const nodes = this.host.nativeElement.querySelectorAll<HTMLElement>('[data-series-id], [data-publication-id]');
    for (const node of nodes) {
      const rect = node.getBoundingClientRect();
      if (rect.bottom > 0 && rect.top < window.innerHeight) {
        const id = node.dataset['seriesId'] ?? node.dataset['publicationId'];
        if (id && currentIds.has(id)) {
          return { id, offset: Math.round(rect.top) };
        }
      }
    }
    return null;
  }

  private savedSnapshot(): ViewStateSnapshot {
    const query = this.query();
    return this.locator.snapshot(query, (existing) =>
      this.snapshotExtras(query, existing as ComicsSavedState | null)
    );
  }

  private saveState(): void {
    if (!this.locator.enabled) {
      return;
    }
    const query = this.query();
    this.locator.save(query, (existing) =>
      this.snapshotExtras(query, existing as ComicsSavedState | null)
    );
  }

  private requestFeedChunk(query: ComicsQuery, options: FeedChunkOptions): void {
    this.requestSub?.unsubscribe();
    const queryKey = this.queryKeyOf(query);
    if (options.initial) {
      this.loading.set(true);
    } else {
      this.loadingMore.set(true);
    }
    this.moreError.set(false);
    this.error.set(false);

    const onNext = (chunk: NormalizedChunk): void => {
      const { items, hasMore, nextCursor } = chunk;
      this.applyChunkMeta(chunk);
      this.feedCache.appendFeedChunk(query.view, queryKey, {
        items,
        hasMore,
        nextCursor,
        page: options.pageNumber,
        meta: chunk.meta
      });
      this.feedNextCursor = nextCursor;
      this.feedPageLoaded = options.pageNumber;
      if (query.view === 'issues') {
        if (options.initial) {
          this.issueItems.set(items as catalog_Publication[]);
          this.loading.set(false);
        } else {
          this.issueItems.update((current) => [...current, ...(items as catalog_Publication[])]);
          this.loadingMore.set(false);
        }
      } else if (options.initial) {
        this.seriesItems.set(items as catalog_ComicSeries[]);
        this.loading.set(false);
      } else {
        this.seriesItems.update((current) => [...current, ...(items as catalog_ComicSeries[])]);
        this.loadingMore.set(false);
      }
      this.hasMore.set(hasMore);
      this.total.set(chunk.total);
      this.loadedQueryKey = queryKey;
      this.locator.markReady();
      this.afterChunkLoaded(query, queryKey, hasMore, nextCursor);
    };

    const onError = (err: unknown): void => {
      const backendMessage = backendErrorMessage(err);
      if (backendMessage) {
        this.messages.warning(backendMessage);
      }
      if (options.initial) {
        this.loading.set(false);
        this.restoreItemsTarget = 0;
        this.restoreAnchor = null;
        this.locator.cancelScrollRestore();
        this.restoreQueryKey = '';
        // 400 валидации фильтров: показываем сообщение бэкенда тостом,
        // прежнюю выдачу оставляем на месте.
        if (backendMessage) {
          return;
        }
        this.seriesItems.set([]);
        this.issueItems.set([]);
        this.applyChunkMeta({});
        this.total.set(0);
        this.hasMore.set(false);
        this.error.set(true);
        return;
      }
      // Список на экране оставляем как есть — под ним кнопка повтора.
      this.loadingMore.set(false);
      this.moreError.set(true);
      if (this.restoreItemsTarget > 0) {
        this.restoreItemsTarget = 0;
        this.finishScrollRestore();
      }
      this.saveState();
    };

    this.requestSub = this.fetchChunk(query, options).subscribe({
      next: ({ chunk }) => onNext(chunk),
      error: onError
    });
  }

  private afterChunkLoaded(query: ComicsQuery, queryKey: string, hasMore: boolean, nextCursor: string): void {
    const loadedCount = query.view === 'issues' ? this.issueItems().length : this.seriesItems().length;
    const canLoadMore = query.view === 'issues' ? !!nextCursor : hasMore;
    const shouldContinueRestore =
      this.infinite() &&
      this.restoreItemsTarget > 0 &&
      loadedCount < this.restoreItemsTarget &&
      hasMore &&
      canLoadMore;
    if (shouldContinueRestore) {
      const remaining = Math.max(1, this.restoreItemsTarget - loadedCount);
      this.requestFeedChunk(query, {
        pageNumber: this.feedPageLoaded + 1,
        cursor: nextCursor,
        pageSize: Math.min(COMICS_RESTORE_PAGE_SIZE, remaining),
        initial: false
      });
      this.saveState();
      return;
    }
    if (this.restoreItemsTarget > 0) {
      this.restoreItemsTarget = 0;
      this.restoreQueryKey = '';
      this.finishScrollRestore();
    }
    this.saveState();
  }

  /** Восстанавливает бесконечную ленту из памяти без сетевых запросов. */
  private restoreFromCachedFeed(query: ComicsQuery): boolean {
    const queryKey = this.queryKeyOf(query);
    const cached =
      query.view === 'issues'
        ? this.feedCache.getFeed<catalog_Publication>('issues', queryKey)
        : this.feedCache.getFeed<catalog_ComicSeries>('series', queryKey);
    if (!cached) {
      return false;
    }
    this.feedNextCursor = cached.nextCursor;
    this.feedPageLoaded = cached.lastPage;
    this.applyChunkMeta({ meta: cached.meta as NormalizedChunk['meta'] });
    if (query.view === 'issues') {
      this.issueItems.set(cached.items as catalog_Publication[]);
    } else {
      this.seriesItems.set(cached.items as catalog_ComicSeries[]);
    }
    this.hasMore.set(cached.hasMore);
    this.total.set(cached.items.length);
    this.loading.set(false);
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set(false);
    this.loadedQueryKey = queryKey;
    this.locator.markReady();
    this.afterChunkLoaded(query, queryKey, cached.hasMore, cached.nextCursor);
    return true;
  }

  private load(query: ComicsQuery): void {
    this.requestSub?.unsubscribe();
    this.coverLoader.cancelPending();
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set(false);
    if (!this.online()) {
      this.seriesItems.set([]);
      this.issueItems.set([]);
      this.applyChunkMeta({});
      this.total.set(0);
      this.hasMore.set(false);
      this.loading.set(false);
      return;
    }

    const queryKey = this.queryKeyOf(query);
    this.activeQueryKey = queryKey;

    if (this.infinite() && !this.hierarchyOnly()) {
      if (this.restoreFromCachedFeed(query)) {
        return;
      }
      this.feedNextCursor = '';
      this.feedPageLoaded = 0;
      const firstPageSize =
        this.restoreItemsTarget > 1
          ? Math.min(COMICS_RESTORE_PAGE_SIZE, Math.max(COMICS_PAGE_SIZE, this.restoreItemsTarget))
          : COMICS_PAGE_SIZE;
      this.requestFeedChunk(query, {
        pageNumber: 1,
        cursor: '',
        pageSize: firstPageSize,
        initial: true
      });
      return;
    }

    const cachedRaw = this.feedCache.getPage<unknown>(query.view, queryKey, query.page);
    if (cachedRaw) {
      this.applyPageResponse(query, queryKey, this.normalizeCachedPage(query, cachedRaw));
      return;
    }

    this.loading.set(true);
    this.requestSub = this.fetchChunk(query, { pageNumber: query.page, cursor: '', pageSize: COMICS_PAGE_SIZE }).subscribe({
      next: ({ chunk, raw }) => {
        this.feedCache.putPage(query.view, queryKey, query.page, raw);
        this.applyPageResponse(query, queryKey, chunk);
      },
      error: (err) => this.onPageError(err, query)
    });
  }

  private fetchChunk(
    query: ComicsQuery,
    options: { pageNumber: number; cursor: string; pageSize: number }
  ): Observable<{ chunk: NormalizedChunk; raw: unknown }> {
    if (query.view === 'issues') {
      return this.comicsService
        .getApiV1ComicsIssues({
          ...issuesRequestParams(query),
          page: options.cursor ? undefined : options.pageNumber,
          cursor: options.cursor || undefined,
          pageSize: options.pageSize
        })
        .pipe(
          map((page) => {
            const items = page.items ?? [];
            const hasMore = page.hasMore ?? false;
            return {
              chunk: {
                items,
                total: pageTotalOrEstimate(page.total, options.pageNumber, options.pageSize, items.length, hasMore),
                hasMore,
                nextCursor: page.nextCursor ?? ''
              },
              raw: page
            };
          })
        );
    }
    if (query.group === 'folder') {
      return this.comicsService
        .getApiV1ComicsFolders({
          ...foldersRequestParams(query),
          page: options.pageNumber,
          pageSize: options.pageSize
        })
        .pipe(map((page) => ({ chunk: this.normalizeFolderPage(page), raw: page })));
    }
    if (query.group === 'publisher' && query.publishers.length === 0 && !query.emptyPublisher) {
      return this.comicsService.getApiV1ComicsPublishers({ libraryId: query.libraryId || undefined }).pipe(
        map((page) => ({
          chunk: {
            items: [],
            total: 0,
            hasMore: false,
            nextCursor: '',
            publishers: page.items ?? []
          },
          raw: page
        }))
      );
    }
    return this.comicsService
      .getApiV1ComicsSeries({
        ...seriesRequestParams(query),
        page: options.pageNumber,
        pageSize: options.pageSize
      })
      .pipe(
        map((page) => {
          const items = page.items ?? [];
          const hasMore = page.hasMore ?? false;
          return {
            chunk: {
              items,
              total: pageTotalOrEstimate(page.total, options.pageNumber, options.pageSize, items.length, hasMore),
              hasMore,
              nextCursor: ''
            },
            raw: page
          };
        })
      );
  }

  private normalizeFolderPage(page: catalog_ComicFolderPage): NormalizedChunk {
    return {
      items: page.series?.items ?? [],
      total: page.series?.total ?? 0,
      hasMore: page.series?.hasMore ?? false,
      nextCursor: '',
      meta: {
        libraries: page.libraries ?? [],
        folders: page.folders ?? []
      }
    };
  }

  private normalizeCachedPage(query: ComicsQuery, raw: unknown): NormalizedChunk {
    if (query.view === 'issues') {
      const page = raw as catalog_PublicationPage;
      const items = page.items ?? [];
      const hasMore = page.hasMore ?? false;
      const pageSize = page.pageSize || COMICS_PAGE_SIZE;
      return {
        items,
        total: pageTotalOrEstimate(page.total, query.page, pageSize, items.length, hasMore),
        hasMore,
        nextCursor: page.nextCursor ?? ''
      };
    }
    if (query.group === 'folder') {
      return this.normalizeFolderPage(raw as catalog_ComicFolderPage);
    }
    if (query.group === 'publisher' && query.publishers.length === 0 && !query.emptyPublisher) {
      const page = raw as httpserver_ComicPublishersResponse;
      return { items: [], total: 0, hasMore: false, nextCursor: '', publishers: page.items ?? [] };
    }
    const page = raw as catalog_ComicSeriesPage;
    return {
      items: page.items ?? [],
      total: pageTotalOrEstimate(page.total, query.page, page.pageSize || COMICS_PAGE_SIZE, page.items?.length ?? 0, page.hasMore ?? false),
      hasMore: page.hasMore ?? false,
      nextCursor: ''
    };
  }

  private applyChunkMeta(chunk: Pick<NormalizedChunk, 'meta' | 'publishers'>): void {
    this.folderItems.set(chunk.meta?.folders ?? []);
    this.librarySummaries.set(chunk.meta?.libraries ?? []);
    this.publisherItems.set(chunk.publishers ?? []);
  }

  private applyPageResponse(query: ComicsQuery, queryKey: string, chunk: NormalizedChunk): void {
    const items = chunk.items;
    this.applyChunkMeta(chunk);
    if (query.view === 'issues') {
      this.issueItems.set(items as catalog_Publication[]);
    } else {
      this.seriesItems.set(items as catalog_ComicSeries[]);
    }
    this.total.set(chunk.total);
    this.hasMore.set(chunk.hasMore);
    this.loading.set(false);
    this.loadedQueryKey = queryKey;
    this.locator.markReady();
    this.restoreItemsTarget = 0;
    this.restoreQueryKey = '';
    this.finishScrollRestore();
    this.saveState();
  }

  private onPageError(err: unknown, query: ComicsQuery): void {
    this.loading.set(false);
    this.restoreItemsTarget = 0;
    this.restoreAnchor = null;
    this.locator.cancelScrollRestore();
    this.restoreQueryKey = '';
    const backendMessage = backendErrorMessage(err);
    if (backendMessage) {
      this.messages.warning(backendMessage);
      return;
    }
    this.seriesItems.set([]);
    this.issueItems.set([]);
    this.applyChunkMeta({});
    this.total.set(0);
    this.hasMore.set(false);
    this.error.set(true);
  }

  /** Запускает восстановление прокрутки (по якорю, с откатом к scrollY). */
  private finishScrollRestore(): void {
    this.locator.finishScrollRestore((y, options) => this.restoreScroll(y, options));
  }

  private async restoreScroll(
    y: number,
    options: { key: string; signal: AbortSignal }
  ): Promise<unknown> {
    const anchor = this.restoreAnchor;
    this.restoreAnchor = null;
    if (anchor) {
      const element = await this.waitForAnchorElement(anchor.id, options.signal);
      if (options.signal.aborted) {
        return false;
      }
      if (element) {
        const currentScroll = window.scrollY || window.pageYOffset || 0;
        const absoluteTop = element.getBoundingClientRect().top + currentScroll;
        const target = Math.max(0, Math.round(absoluteTop - anchor.offset));
        return this.viewState.restoreScroll(target, options);
      }
    }
    return this.viewState.restoreScroll(y, options);
  }

  private findAnchorElement(id: string): HTMLElement | null {
    const nodes = this.host.nativeElement.querySelectorAll<HTMLElement>('[data-series-id], [data-publication-id]');
    for (const node of nodes) {
      if (node.dataset['seriesId'] === id || node.dataset['publicationId'] === id) {
        return node;
      }
    }
    return null;
  }

  /** Ждёт отрисовки карточки-якоря после обновления списка сигналами. */
  private waitForAnchorElement(id: string, signal: AbortSignal): Promise<HTMLElement | null> {
    const immediate = this.findAnchorElement(id);
    if (immediate) {
      return Promise.resolve(immediate);
    }
    return new Promise<HTMLElement | null>((resolve) => {
      let done = false;
      let frames = 0;
      let frameId: number | ReturnType<typeof setTimeout> | null = null;
      const clearFrame = (): void => {
        if (frameId === null) {
          return;
        }
        if (typeof requestAnimationFrame === 'function') {
          cancelAnimationFrame(frameId as number);
        } else {
          clearTimeout(frameId as ReturnType<typeof setTimeout>);
        }
        frameId = null;
      };
      const finish = (element: HTMLElement | null): void => {
        if (done) {
          return;
        }
        done = true;
        clearFrame();
        signal.removeEventListener('abort', onAbort);
        resolve(element);
      };
      const onAbort = (): void => finish(null);
      signal.addEventListener('abort', onAbort, { once: true });
      const schedule = (): void => {
        if (typeof requestAnimationFrame === 'function') {
          frameId = requestAnimationFrame(check);
        } else {
          frameId = setTimeout(check, 0);
        }
      };
      const check = (): void => {
        frameId = null;
        if (signal.aborted) {
          finish(null);
          return;
        }
        const element = this.findAnchorElement(id);
        if (element || frames >= ANCHOR_WAIT_MAX_FRAMES) {
          finish(element);
          return;
        }
        frames += 1;
        schedule();
      };
      schedule();
    });
  }
}
