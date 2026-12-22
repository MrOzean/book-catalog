import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  computed,
  effect,
  inject,
  signal,
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzMessageService } from 'ng-zorro-antd/message';

import { SearchService } from '@app/api/generated/services/SearchService';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { catalog_PublicationPage } from '@app/api/generated/models/catalog_PublicationPage';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { LanguageService } from '@app/services/i18n/language.service';
import { NetworkStatus } from '@app/services/network-status.service';
import { ViewStateService, ViewStateSnapshot } from '@app/services/navigation/view-state.service';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { languageName } from '@app/services/publication-filters/language-names';
import { PublicationFacetValues } from '@app/services/publication-filters/publication-facet-values';
import { LIBRARY_KIND_BOOKS } from '@app/services/library-kind';
import { CoverLoader } from '@app/ui/cover/cover-loader';
import { FilterChipItem, FilterChips } from '@app/ui/filter-chips/filter-chips';
import { CatalogFeedCache } from '../../catalog-feed-cache';
import {
  OfflineSearchResult,
  offlineAuthorNames,
  offlineFilterResetPatch,
  offlineGenreCodes,
  offlineLanguageCodes,
  searchOfflineCatalog,
} from '../../catalog-offline';
import { CatalogPrefs } from '../../catalog-prefs';
import {
  CatalogParamsPatch,
  CatalogQuery,
  FilterChipKey,
  activeFilterChips,
  catalogQueryToParams,
  parseCatalogQuery,
  removeCatalogFilterChip,
} from '../../catalog-query';
import { CatalogFiltersDrawer } from '../../components/catalog-filters-drawer/catalog-filters-drawer';
import { CatalogPanelDrawer } from '../../components/catalog-panel-drawer/catalog-panel-drawer';
import { CatalogResults, CatalogError } from '../../components/catalog-results/catalog-results';
import { CatalogToolbar } from '../../components/catalog-toolbar/catalog-toolbar';
import {
  CATALOG_PAGE_SIZE,
  CATALOG_RESTORE_PAGE_SIZE,
  backendErrorMessage,
  catalogSearchParams,
} from './catalog-search';

/** Сохранённое состояние каталога: query/filters/page + прокрутка и порции ленты. */
interface CatalogSavedState extends ViewStateSnapshot {
  query?: Record<string, string | string[]>;
  /** Нормализованный ключ query без номера страницы (индекс в режиме ленты). */
  queryKey?: string;
  scrollY?: number;
  /** Сколько элементов бесконечной ленты было загружено (для возврата на позицию). */
  infiniteItems?: number;
  /** Устаревшее поле снимка: число порций по 24 элемента. */
  infinitePages?: number;
  /** Первая видимая карточка и её смещение от верхней кромки вьюпорта. */
  anchorId?: string;
  anchorOffset?: number;
}

/** Сколько кадров ждём появления карточки-якоря после обновления сигналов списка. */
const ANCHOR_WAIT_MAX_FRAMES = 15;

/** Страница каталога: URL, фасетки, серверная/офлайн-выдача и курсорная загрузка. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-catalog',
  imports: [
    TranslocoPipe,
    NzAlertComponent,
    FilterChips,
    CatalogToolbar,
    CatalogResults,
    CatalogFiltersDrawer,
    CatalogPanelDrawer,
  ],
  templateUrl: './catalog.html',
  styleUrl: './catalog.scss',
})
export class CatalogPage {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly searchService = inject(SearchService);
  private readonly coverLoader = inject(CoverLoader);
  private readonly language = inject(LanguageService);
  private readonly facetValues = inject(PublicationFacetValues);
  private readonly genres = inject(GenreDictionary);
  private readonly prefs = inject(CatalogPrefs);
  private readonly message = inject(NzMessageService);
  private readonly network = inject(NetworkStatus);
  private readonly downloads = inject(DownloadManager);
  private readonly viewState = inject(ViewStateService);
  private readonly feedCache = inject(CatalogFeedCache);

  protected readonly online = this.network.online;
  protected readonly offline = computed(() => !this.online());
  /** Первичное чтение манифестов загрузок из IndexedDB завершено. */
  protected readonly offlineReady = signal(false);
  private readonly downloadedDocs = this.downloads.items;
  private wasOffline = !this.online();

  protected readonly query = signal<CatalogQuery>(
    parseCatalogQuery(this.route.snapshot.queryParamMap),
  );
  protected readonly page = signal<catalog_PublicationPage | null>(null);
  protected readonly loading = signal(true);
  protected readonly error = signal<CatalogError>('');

  protected readonly genreNodes = computed(() =>
    this.genres.nodesPresent(
      this.offline() ? offlineGenreCodes(this.downloadedDocs()) : this.genreCodes(),
    ),
  );

  /** Библиотеки для фильтра. */
  protected readonly libraries = signal<catalog_Library[]>([]);

  /**
   * Библиотека для скоупа подсказок и фасеток: API фильтров принимает один
   * libraryId, поэтому скоупим только при выборе ровно одной библиотеки.
   */
  protected readonly facetLibraryId = computed(() =>
    this.query().libraryIds.length === 1 ? this.query().libraryIds[0] : '',
  );

  /** Коды языков, присутствующих в каталоге (маленький запрос к фасеткам). */
  protected readonly languageCodes = signal<string[]>([]);

  /**
   * Коды жанров каталога: null — список ещё грузится (дерево показываем
   * целиком), Set — дерево обрезается до существующих жанров.
   */
  protected readonly genreCodes = signal<Set<string> | null>(null);

  // Человеческие названия языков из Intl.DisplayNames — локальный массив
  // кодов (~800 языков) в UI не тащим, браузер это умеет сам.
  private readonly languageDisplay = computed<Intl.DisplayNames | null>(() => {
    try {
      return new Intl.DisplayNames([this.language.current()], { type: 'language' });
    } catch {
      return null;
    }
  });

  // Порядок — по популярности из фасетки (backend сортирует по числу книг).
  protected readonly languageOptions = computed(() => {
    const names = this.languageDisplay();
    const locale = this.language.current();
    const codes = this.offline()
      ? offlineLanguageCodes(this.downloadedDocs())
      : this.languageCodes();
    return codes.map((code) => ({ code, label: languageName(names, code, locale) }));
  });

  /** Локальные подсказки автора из скачанных книг (офлайн). */
  protected readonly offlineAuthors = computed(() => offlineAuthorNames(this.downloadedDocs()));
  protected readonly hasDownloaded = computed(() =>
    this.downloadedDocs().some((doc) => doc.state === 'ready'),
  );

  /** Порция накопления бесконечной ленты в офлайне (кратна CATALOG_PAGE_SIZE). */
  private readonly offlineLimit = signal(CATALOG_PAGE_SIZE);

  private readonly offlineResult = computed<OfflineSearchResult | null>(() => {
    if (!this.offline() || !this.offlineReady()) {
      return null;
    }
    const page = this.infinite()
      ? Math.max(1, Math.ceil(this.offlineLimit() / CATALOG_PAGE_SIZE))
      : this.query().page;
    return searchOfflineCatalog(this.downloadedDocs(), this.query(), {
      page,
      pageSize: CATALOG_PAGE_SIZE,
    });
  });

  protected readonly chips = computed<FilterChipItem[]>(() =>
    activeFilterChips(this.query()).map((chip) => {
      const item: FilterChipItem = {
        id: chip.id,
        // Дубликаты — единственный фильтр, чья подпись живёт не в filter.*.
        labelKey: chip.key === 'hideDuplicates' ? 'catalog.hideDuplicates' : `filter.${chip.key}`,
        value: this.chipValue(chip.key, chip.value),
      };
      if (chip.key === 'availability') {
        // Значение доступности локализуем через valueKey, а не сырую строку.
        item.valueKey = `catalog.availability.${chip.value}`;
      }
      if (chip.key === 'readingStatus') {
        item.valueKey =
          chip.value === 'notstarted'
            ? 'reading.filterStatus.notstarted'
            : `reading.status.${chip.value}`;
      }
      return item;
    }),
  );

  protected readonly infinite = computed(() => this.prefs.infiniteScroll());
  /** Вид каталога: список широких карточек вместо сетки (настройка в профиле). */
  protected readonly listView = computed(() => this.prefs.listView());
  // Общий режим контрола года на тулбаре и в дровере.
  protected readonly yearRangeMode = signal(false);
  protected readonly filtersOpen = signal(false);
  protected readonly panelOpen = signal(false);

  /** Показанные карточки: офлайн — локальный поиск по загрузкам, иначе ответ сервера. */
  protected readonly items = computed<catalog_Publication[]>(() => {
    if (this.offline()) {
      return this.offlineResult()?.items ?? [];
    }
    return this.infinite() ? this.accumulated() : (this.page()?.items ?? []);
  });
  protected readonly hasMore = computed(() =>
    this.offline() ? (this.offlineResult()?.hasMore ?? false) : (this.page()?.hasMore ?? false),
  );
  protected readonly loadingMore = signal(false);
  protected readonly moreError = signal(false);
  private readonly accumulated = signal<catalog_Publication[]>([]);

  private activeRequest?: Subscription;
  private feedNextCursor = '';
  private feedChunksLoaded = 0;

  // Кэш курсоров последовательного листания страниц (номер страницы → cursor из
  // nextCursor предыдущей). Произвольный переход по номеру идёт через OFFSET
  // один раз, дальше — по курсорам.
  private pageCursors = new Map<number, string>();
  private cursorsQueryKey = '';

  /** Восстановление сохранённого состояния каталога (query/filters/страница/скролл). */
  private readonly locator: ViewStateLocator<CatalogQuery>;
  private restoreItemsTarget = 0;
  private restoreQueryKey = '';
  private loadedQueryKey = '';
  private restoreAnchor: { id: string; offset: number } | null = null;

  constructor() {
    void this.downloads.ready().then(() => this.offlineReady.set(true));

    // Восстанавливаем последнее состояние каталога при входе без фильтров
    // (пункт меню, ссылка «Назад в каталог») и позицию прокрутки — в том
    // числе при возврате кнопкой браузера, где query уже есть в URL.
    this.locator = new ViewStateLocator<CatalogQuery>(this.viewState, this.route, this.router, {
      key: 'catalog',
      parse: parseCatalogQuery,
      toParams: catalogQueryToParams,
      keyOf: (query) => this.queryKeyOf(query),
    });
    const restoredQuery = this.locator.restoredQuery;
    if (this.locator.restoreKey) {
      this.restoreQueryKey = this.locator.restoreKey;
      if (this.infinite()) {
        const savedItems = this.locator.extra<number>('infiniteItems');
        const savedPages = this.locator.extra<number>('infinitePages');
        const targetItems =
          typeof savedItems === 'number' && Number.isFinite(savedItems) && savedItems > 0
            ? savedItems
            : typeof savedPages === 'number' && Number.isFinite(savedPages) && savedPages > 0
              ? savedPages * CATALOG_PAGE_SIZE
              : 1;
        this.restoreItemsTarget = Math.max(1, Math.round(targetItems));
      }
      const anchorId = this.locator.extra<string>('anchorId');
      const anchorOffset = this.locator.extra<number>('anchorOffset');
      if (typeof anchorId === 'string' && anchorId && typeof anchorOffset === 'number') {
        this.restoreAnchor = { id: anchorId, offset: anchorOffset };
      }
    }

    // Диапазон включаем сразу, если в URL пришли разные границы года.
    const initial = this.query();
    this.yearRangeMode.set(
      initial.yearMin > 0 && initial.yearMax > 0 && initial.yearMin !== initial.yearMax,
    );

    this.locator
      .query$()
      .pipe(takeUntilDestroyed())
      .subscribe((query) => this.applyQuery(query));
    if (restoredQuery) {
      this.applyQuery(restoredQuery);
    }

    // Сохраняем позицию прокрутки при скролле и уходе со страницы.
    const cleanupScroll = this.viewState.trackScroll('catalog', () => this.savedSnapshot());
    inject(DestroyRef).onDestroy(() => {
      cleanupScroll();
      this.saveState();
      this.locator.cancelScrollRestore();
    });

    // Переход в офлайн: сбрасываем неприменимые фильтры и считаем локально.
    // Возврат сети после офлайна: загружаем серверную выдачу текущего запроса.
    effect(() => {
      const online = this.online();
      if (!online) {
        this.offlineLimit.set(CATALOG_PAGE_SIZE);
        if (!this.resetOfflineFilters(this.query())) {
          this.load(this.query());
        }
      } else if (this.wasOffline) {
        this.load(this.query());
      }
      this.wasOffline = !online;
    });

    // Фасетки каталога (языки, жанры) грузим один раз на библиотеку.
    effect(() => {
      const libraryId = this.facetLibraryId();
      void this.facetValues.languages(libraryId).then((codes) => this.languageCodes.set(codes));
      void this.facetValues
        .genreCodes(libraryId)
        .then((codes) => this.genreCodes.set(new Set(codes)));
    });

    // Список библиотек для фильтра — один раз на страницу.
    void this.facetValues.libraries(LIBRARY_KIND_BOOKS).then((libraries) => this.libraries.set(libraries));
  }

  /** Подпись чипса фильтра: id библиотеки и коды языков/жанров показываем по-человечески. */
  private chipValue(key: FilterChipKey, value: string): string {
    if (key === 'library') {
      return this.libraries().find((library) => library.id === value)?.name ?? value;
    }
    if (key === 'genre') {
      return this.genres.name(value);
    }
    if (key === 'language') {
      return languageName(this.languageDisplay(), value, this.language.current());
    }
    return value;
  }

  protected updateParams(patch: CatalogParamsPatch, replaceUrl = false): void {
    void this.router.navigate([], {
      relativeTo: this.route,
      queryParams: patch,
      queryParamsHandling: 'merge',
      replaceUrl,
    });
  }

  /** Ключ выдачи без номера страницы: смена фильтров сбрасывает курсоры. */
  private queryKeyOf(query: CatalogQuery): string {
    return JSON.stringify({ ...query, page: 0 });
  }

  /** Применяет query из URL (или восстановленный снимок) и запускает загрузку. */
  private applyQuery(query: CatalogQuery): void {
    const queryKey = this.queryKeyOf(query);
    if (queryKey !== this.cursorsQueryKey) {
      this.pageCursors.clear();
      this.cursorsQueryKey = queryKey;
      this.feedNextCursor = '';
      this.feedChunksLoaded = 0;
    }
    this.query.set(query);
    if (queryKey !== this.restoreQueryKey) {
      this.locator.cancelScrollRestore();
      this.restoreItemsTarget = 0;
      this.restoreQueryKey = '';
      this.restoreAnchor = null;
    }
    if (this.offline() && this.resetOfflineFilters(query)) {
      return;
    }
    this.offlineLimit.set(CATALOG_PAGE_SIZE);
    this.load(query);
    if (!this.offline()) {
      this.saveState();
    }
  }

  /** Специфичные для каталога поля снимка: порции ленты и якорь прокрутки. */
  private snapshotExtras(query: CatalogQuery, existing: CatalogSavedState | null): Record<string, unknown> {
    const queryKey = this.queryKeyOf(query);
    const sameAsExisting = existing?.queryKey === queryKey;
    const loaded = this.loadedQueryKey === queryKey;
    const existingItems =
      typeof existing?.infiniteItems === 'number'
        ? existing.infiniteItems
        : typeof existing?.infinitePages === 'number'
          ? existing.infinitePages * CATALOG_PAGE_SIZE
          : undefined;
    const infiniteItems = !this.infinite()
      ? undefined
      : loaded
        ? Math.max(
            1,
            this.accumulated().length,
            this.restoreItemsTarget > 0 ? this.restoreItemsTarget : 0
          )
        : sameAsExisting
          ? existingItems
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
    if (typeof infiniteItems === 'number') {
      // Оставляем и старое поле для совместимости с прежними снимками.
      extras['infinitePages'] = Math.max(1, Math.ceil(infiniteItems / CATALOG_PAGE_SIZE));
    }
    if (typeof anchorId === 'string' && anchorId && typeof anchorOffset === 'number') {
      extras['anchorId'] = anchorId;
      extras['anchorOffset'] = anchorOffset;
    }
    return extras;
  }

  /** Первая видимая карточка выдачи и её top относительно вьюпорта. */
  private captureAnchor(): { id: string; offset: number } | null {
    if (typeof window === 'undefined' || !this.items().length) {
      return null;
    }
    const currentIds = new Set(this.items().map((item) => item.id));
    const nodes = this.host.nativeElement.querySelectorAll<HTMLElement>('[data-publication-id]');
    for (const node of nodes) {
      const rect = node.getBoundingClientRect();
      if (rect.bottom > 0 && rect.top < window.innerHeight) {
        const id = node.dataset['publicationId'];
        if (id && currentIds.has(id)) {
          return { id, offset: Math.round(rect.top) };
        }
      }
    }
    return null;
  }

  /** Снимок текущего состояния для ViewStateService. */
  private savedSnapshot(): ViewStateSnapshot | null {
    if (this.offline()) {
      return null;
    }
    const query = this.query();
    return this.locator.snapshot(query, (existing) =>
      this.snapshotExtras(query, existing as CatalogSavedState | null),
    );
  }

  private saveState(): void {
    if (this.offline() || !this.locator.enabled) {
      return;
    }
    const query = this.query();
    this.locator.save(query, (existing) =>
      this.snapshotExtras(query, existing as CatalogSavedState | null),
    );
  }

  /**
   * В офлайне сбрасывает из URL фильтры, которые нельзя применить к локальным
   * манифестам, и номер страницы. Возвращает true, если инициирована навигация.
   */
  private resetOfflineFilters(query: CatalogQuery): boolean {
    if (this.online()) {
      return false;
    }
    const patch = offlineFilterResetPatch(query);
    if (!patch && query.page <= 1) {
      return false;
    }
    this.updateParams({ ...(patch ?? {}), page: null }, true);
    return true;
  }

  protected removeChip(id: string): void {
    this.updateParams(removeCatalogFilterChip(this.query(), id));
  }

  protected goToPage(page: number): void {
    if (page >= 1) {
      this.updateParams({ page: page > 1 ? page : null });
    }
  }

  /** Догрузка следующей порции в режиме бесконечной ленты. */
  protected loadMore(): void {
    if (!this.infinite() || this.loading() || this.loadingMore() || !this.hasMore()) {
      return;
    }
    if (this.offline()) {
      this.offlineLimit.update((limit) => limit + CATALOG_PAGE_SIZE);
      return;
    }
    const query = this.query();
    this.requestFeedChunk(query, {
      pageNumber: this.feedChunksLoaded + 1,
      cursor: this.feedNextCursor,
      pageSize: CATALOG_PAGE_SIZE,
      initial: false
    });
  }

  /** Запрос порции бесконечной ленты; при восстановлении размер порции может быть крупнее. */
  private requestFeedChunk(
    query: CatalogQuery,
    options: { pageNumber: number; cursor: string; pageSize: number; initial: boolean }
  ): void {
    const queryKey = this.queryKeyOf(query);
    if (options.initial) {
      this.loading.set(true);
    } else {
      this.loadingMore.set(true);
    }
    this.moreError.set(false);
    this.activeRequest = this.searchService
      .getApiV1SearchPublications(
        catalogSearchParams(query, options.pageNumber, options.cursor, options.pageSize)
      )
      .subscribe({
        next: (page) => {
          const items = page.items ?? [];
          const hasMore = page.hasMore ?? false;
          const nextCursor = page.nextCursor ?? '';
          this.feedCache.appendFeedChunk(queryKey, {
            requestedSize: options.pageSize,
            items,
            hasMore,
            nextCursor
          });
          this.feedNextCursor = nextCursor;
          if (options.initial) {
            this.feedChunksLoaded = 1;
            this.accumulated.set(items);
            this.loading.set(false);
          } else {
            this.feedChunksLoaded += 1;
            this.accumulated.update((current) => [...current, ...items]);
            this.loadingMore.set(false);
          }
          this.page.set(page);
          this.loadedQueryKey = queryKey;
          this.locator.markReady();

          const loadedCount = this.accumulated().length;
          const shouldContinueRestore =
            this.infinite() &&
            this.restoreItemsTarget > 0 &&
            loadedCount < this.restoreItemsTarget &&
            items.length > 0 &&
            hasMore &&
            !!nextCursor;
          if (shouldContinueRestore) {
            const remaining = Math.max(1, this.restoreItemsTarget - loadedCount);
            this.requestFeedChunk(query, {
              pageNumber: this.feedChunksLoaded + 1,
              cursor: nextCursor,
              pageSize: Math.min(CATALOG_RESTORE_PAGE_SIZE, remaining),
              initial: false
            });
            this.saveState();
            return;
          }
          if (this.restoreItemsTarget > 0) {
            this.restoreItemsTarget = 0;
            this.restoreQueryKey = '';
            this.finishCatalogScrollRestore();
          }
          this.saveState();
        },
        error: (err) => {
          const backendMessage = backendErrorMessage(err);
          if (backendMessage) {
            this.message.warning(backendMessage);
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
            this.page.set(null);
            this.accumulated.set([]);
            this.error.set(query.q ? 'search' : 'load');
            return;
          }
          // Список на экране оставляем как есть — под ним кнопка повтора.
          this.loadingMore.set(false);
          this.moreError.set(true);
          if (this.restoreItemsTarget > 0) {
            this.restoreItemsTarget = 0;
            this.finishCatalogScrollRestore();
          }
          this.saveState();
        },
      });
  }

  /** Восстанавливает бесконечную ленту из памяти без сетевых запросов. */
  private restoreFromCachedFeed(query: CatalogQuery): boolean {
    const queryKey = this.queryKeyOf(query);
    const cached = this.feedCache.getFeed(queryKey);
    if (!cached) {
      return false;
    }
    this.feedNextCursor = cached.nextCursor;
    this.feedChunksLoaded = cached.chunkCount;
    this.page.set({
      items: cached.items,
      hasMore: cached.hasMore,
      nextCursor: cached.nextCursor,
      page: cached.chunkCount,
      pageSize: cached.lastRequestedSize
    });
    this.accumulated.set(cached.items);
    this.loading.set(false);
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set('');
    this.loadedQueryKey = queryKey;
    this.locator.markReady();

    const shouldContinueRestore =
      this.infinite() &&
      this.restoreItemsTarget > 0 &&
      cached.items.length < this.restoreItemsTarget &&
      cached.hasMore &&
      !!cached.nextCursor;
    if (shouldContinueRestore) {
      const remaining = Math.max(1, this.restoreItemsTarget - cached.items.length);
      this.requestFeedChunk(query, {
        pageNumber: this.feedChunksLoaded + 1,
        cursor: cached.nextCursor,
        pageSize: Math.min(CATALOG_RESTORE_PAGE_SIZE, remaining),
        initial: false
      });
      return true;
    }
    if (this.restoreItemsTarget > 0) {
      this.restoreItemsTarget = 0;
      this.restoreQueryKey = '';
      this.finishCatalogScrollRestore();
    }
    return true;
  }

  /** Запускает восстановление прокрутки каталога (по якорю, с откатом к scrollY). */
  private finishCatalogScrollRestore(): void {
    this.locator.finishScrollRestore((y, options) => this.restoreCatalogScroll(y, options));
  }

  private async restoreCatalogScroll(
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
    const nodes = this.host.nativeElement.querySelectorAll<HTMLElement>('[data-publication-id]');
    for (const node of nodes) {
      if (node.dataset['publicationId'] === id) {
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

  private load(query: CatalogQuery): void {
    this.activeRequest?.unsubscribe();
    if (!this.online()) {
      // Без сети серверный каталог не запрашиваем — выдача считается локально.
      this.coverLoader.cancelPending();
      this.loading.set(false);
      this.loadingMore.set(false);
      this.moreError.set(false);
      this.error.set('');
      return;
    }
    // Старые карточки остаются в DOM до прихода данных: гасим их обложки.
    this.coverLoader.cancelPending();
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set('');
    const queryKey = this.queryKeyOf(query);

    if (this.infinite()) {
      if (this.restoreFromCachedFeed(query)) {
        return;
      }
      this.loading.set(true);
      this.feedNextCursor = '';
      this.feedChunksLoaded = 0;
      const firstPageSize =
        this.restoreItemsTarget > 1
          ? Math.min(
              CATALOG_RESTORE_PAGE_SIZE,
              Math.max(CATALOG_PAGE_SIZE, this.restoreItemsTarget)
            )
          : CATALOG_PAGE_SIZE;
      this.requestFeedChunk(query, {
        pageNumber: 1,
        cursor: '',
        pageSize: firstPageSize,
        initial: true
      });
      return;
    }

    const cachedPage = this.feedCache.getPage(queryKey, query.page);
    if (cachedPage) {
      if (cachedPage.nextCursor) {
        this.pageCursors.set(query.page + 1, cachedPage.nextCursor);
      }
      this.page.set(cachedPage);
      this.accumulated.set(cachedPage.items ?? []);
      this.loading.set(false);
      this.loadedQueryKey = queryKey;
      this.locator.markReady();
      this.restoreItemsTarget = 0;
      this.restoreQueryKey = '';
      this.finishCatalogScrollRestore();
      return;
    }

    this.loading.set(true);
    const pageNumber = query.page;
    const cursor = this.pageCursors.get(pageNumber);
    this.activeRequest = this.searchService
      .getApiV1SearchPublications(catalogSearchParams(query, pageNumber, cursor))
      .subscribe({
        next: (page) => {
          this.feedCache.putPage(queryKey, pageNumber, page);
          if (page.nextCursor) {
            this.pageCursors.set(pageNumber + 1, page.nextCursor);
          }
          this.page.set(page);
          this.accumulated.set(page.items ?? []);
          this.loading.set(false);
          this.loadedQueryKey = queryKey;
          this.locator.markReady();
          this.restoreItemsTarget = 0;
          this.restoreQueryKey = '';
          this.finishCatalogScrollRestore();
          this.saveState();
        },
        error: (err) => {
          this.loading.set(false);
          this.restoreItemsTarget = 0;
          this.restoreAnchor = null;
          this.locator.cancelScrollRestore();
          this.restoreQueryKey = '';
          // 400 валидации фильтров: показываем сообщение бэкенда тостом,
          // прежнюю выдачу оставляем на месте.
          const backendMessage = backendErrorMessage(err);
          if (backendMessage) {
            this.message.warning(backendMessage);
            return;
          }
          this.page.set(null);
          this.accumulated.set([]);
          this.error.set(query.q ? 'search' : 'load');
        },
      });
  }
}
