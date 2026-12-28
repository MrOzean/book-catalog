import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
  viewChild
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { Subscription } from 'rxjs';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzPaginationComponent } from 'ng-zorro-antd/pagination';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import type { httpserver_ReadingHistoryItem } from '@app/api/generated/models/httpserver_ReadingHistoryItem';
import type { httpserver_ReadingStatusShelfItem } from '@app/api/generated/models/httpserver_ReadingStatusShelfItem';
import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { AuthStore } from '@app/services/auth/auth-store';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingRow, ReadingCacheService } from '@app/services/reading/reading-cache.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { SyncClock } from '@app/services/sync/sync-clock.service';
import { SearchInput } from '@app/ui/search-input/search-input';
import { isStatusShelfTab, type ReadingFeedTab } from '../../reading-query';
import { ReadingPrefs } from '../../reading-prefs';
import { ReadingRowCard } from '../reading-row/reading-row';

const PAGE_SIZE = 20;
/** Запас сентинела ленты до нижней кромки: догрузка начинается заранее. */
const SENTINEL_ROOT_MARGIN_PX = 400;
/** Дебаунс живого обновления по входящему sync (прогресс KOReader/других вкладок). */
export const LIVE_REFRESH_DEBOUNCE_MS = 2500;
/** Порог скролла, ниже которого новые строки не подсовываем сверху (не сдвигаем чтение). */
const NEAR_TOP_SCROLL_PX = 300;

/**
 * Слияние свежей первой порции сервера с уже показанной бесконечной лентой:
 * известные строки заменяются по key на своём месте (порядок и прокрутка не
 * прыгают); новые строки добавляются сверху только у верха страницы.
 */
export function mergeLiveReadingRows(
  current: readonly ReadingRow[],
  incoming: readonly ReadingRow[],
  allowPrepend: boolean
): ReadingRow[] {
  const incomingByKey = new Map(incoming.map((row) => [row.key, row]));
  const currentKeys = new Set(current.map((row) => row.key));
  let updated = false;
  const merged = current.map((row) => {
    const fresh = incomingByKey.get(row.key);
    if (!fresh) {
      return row;
    }
    updated = true;
    return fresh;
  });
  const freshRows = allowPrepend ? incoming.filter((row) => !currentKeys.has(row.key)) : [];
  if (!freshRows.length) {
    return updated ? merged : [...current];
  }
  return [...freshRows, ...merged];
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

function normalizeSearchText(value: string): string {
  return value.toLowerCase().replaceAll('ё', 'е');
}

/**
 * Локальный фильтр офлайн-снимка полки — та же семантика, что у серверного q:
 * каждое слово запроса входит подстрокой в название, авторов или серию.
 */
export function filterReadingRowsByQuery(
  rows: readonly ReadingRow[],
  query: string
): ReadingRow[] {
  const words = normalizeSearchText(query).split(/\s+/).filter(Boolean);
  if (!words.length) {
    return [...rows];
  }
  return rows.filter((row) => {
    const publication = row.publication;
    const authors = (publication.authors ?? []).map((author) => author.name ?? '').join(' ');
    const haystack = normalizeSearchText(
      `${publication.title ?? ''} ${authors} ${publication.seriesName ?? ''}`
    );
    return words.every((word) => haystack.includes(word));
  });
}

/**
 * Лента «Моего чтения» для полок по статусам и истории: загрузка, офлайн-кэш,
 * пейджер/бесконечная лента и смена статуса. Наружу сообщает только смену
 * страницы и готовность данных — URL и восстановлением прокрутки владеет страница.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reading-feed',
  imports: [
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzEmptyComponent,
    NzPaginationComponent,
    NzSpinComponent,
    SearchInput,
    ReadingRowCard
  ],
  templateUrl: './reading-feed.html',
  styleUrl: './reading-feed.scss'
})
export class ReadingFeed {
  private readonly reading = inject(ReadingStateService);
  private readonly prefs = inject(ReadingPrefs);
  private readonly network = inject(NetworkStatus);
  private readonly cache = inject(ReadingCacheService);
  private readonly downloads = inject(DownloadManager);
  private readonly sync = inject(SyncGateway);
  private readonly clock = inject(SyncClock);
  private readonly authStore = inject(AuthStore);

  readonly tab = input.required<ReadingFeedTab>();
  readonly page = input.required<number>();
  /** Поисковый запрос по полке из URL (на вкладке истории пусто). */
  readonly query = input('');
  /** Сколько порций ленты нужно восстановить при возврате на страницу. */
  readonly restorePages = input(1);
  /** Режим серий: тулбар поиска остаётся, а выдача публикаций не запрашивается и не рисуется. */
  readonly seriesView = input(false);

  readonly pageChange = output<number>();
  readonly queryChange = output<string>();
  readonly firstPageReady = output<void>();
  readonly loadedPagesChange = output<number>();
  readonly contentReady = output<void>();

  protected readonly pageSize = PAGE_SIZE;
  protected readonly online = this.network.online;
  protected readonly infinite = this.prefs.infiniteScroll;

  protected readonly loading = signal(true);
  protected readonly total = signal(0);
  protected readonly error = signal(false);
  /** Список показан из локального снимка (без сети или при сбое сети). */
  protected readonly fromCache = signal(false);
  /** Файлы текущих строк, доступные локально без сети. */
  protected readonly availableIds = signal<ReadonlySet<string>>(new Set());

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
  protected readonly readLabelKey = computed(() =>
    this.tab() === 'reading' ? 'reading.continueTitle' : 'publication.read'
  );
  protected readonly showSearch = computed(() => isStatusShelfTab(this.tab()));
  protected readonly emptyMessageKey = computed(() =>
    this.tab() === 'history'
      ? 'reading.emptyHistory'
      : this.query().trim()
        ? 'reading.emptySearch'
        : this.fromCache()
          ? 'reading.emptyCache'
          : 'reading.emptyShelf'
  );

  private activeRequest?: Subscription;
  private liveRequest?: Subscription;
  private liveRefreshTimer: ReturnType<typeof setTimeout> | null = null;
  private availabilitySeq = 0;
  private readonly sentinel = viewChild<ElementRef<HTMLElement>>('sentinel');

  private loadedPages = 1;
  private restoreTarget = 1;
  private restoring = false;

  constructor() {
    void this.downloads.ready();
    inject(DestroyRef).onDestroy(() => {
      this.activeRequest?.unsubscribe();
      this.liveRequest?.unsubscribe();
    });

    // Живое обновление открытой ленты: KOSync/другое устройство пишет прогресс
    // и статус → сервер шлёт SSE → SyncGateway делает pull → onDidApply.
    const unsubscribeSync = this.sync.onDidApply((event) => {
      if (event.entityType !== 'progress' && event.entityType !== 'status') {
        return;
      }
      this.scheduleLiveRefresh();
    });
    inject(DestroyRef).onDestroy(() => {
      unsubscribeSync();
      this.clearLiveTimer();
    });

    // Смена вкладки/страницы/поискового запроса/режима в URL пересоздаёт порцию ленты.
    effect(() => {
      this.tab();
      this.page();
      this.query();
      this.seriesView();
      untracked(() => this.load());
    });

    // При возврате сети обновляем онлайн-ленту свежими данными сервера.
    effect(() => {
      if (this.online() && this.fromCache()) {
        untracked(() => this.load());
      }
    });

    // Проверяем локальное наличие файлов для кнопок чтения/скачивания.
    effect(() => {
      const list = this.rows();
      // Перепроверяем и при изменении манифестов загрузок (книга докачалась).
      this.downloads.items();
      const seq = ++this.availabilitySeq;
      void this.downloads.checkLocal(this.filesOf(list)).then((available) => {
        if (seq === this.availabilitySeq) {
          this.availableIds.set(available);
        }
      });
    });

    effect((onCleanup) => {
      if (!this.infinite()) {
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

  protected selectPage(page: number): void {
    this.pageChange.emit(page > 0 ? page : 1);
  }

  protected load(): void {
    if (this.seriesView()) {
      this.clearLiveTimer();
      this.liveRequest?.unsubscribe();
      this.activeRequest?.unsubscribe();
      this.loading.set(false);
      return;
    }
    // Штатная загрузка сама тянет свежие данные с сервера — отложенный живой
    // запрос уже не нужен.
    this.clearLiveTimer();
    this.liveRequest?.unsubscribe();
    this.activeRequest?.unsubscribe();
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.error.set(false);
    this.nextCursor = '';
    this.loadedPages = 1;
    this.restoreTarget = Math.max(1, this.restorePages());
    this.restoring = this.infinite() && this.restoreTarget > 1;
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
    if (this.seriesView() || !this.infinite() || this.loading() || this.loadingMore() || !this.hasMore()) {
      return;
    }
    this.moreError.set(false);
    this.loadingMore.set(true);
    this.request(0, this.nextCursor);
  }

  private request(page: number, cursor: string): void {
    const tab = this.tab();
    const query = this.query().trim();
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
        // Кэшируем первую страницу полки только без фильтра поиска, чтобы
        // результаты поиска не подменяли офлайн-снимок полки.
        if (!query) {
          void this.cache.save(this.userId(), tab, rows);
        }
        this.firstPageReady.emit();
      }
      this.nextCursor = response.nextCursor ?? '';
      this.hasMoreSignal.set(response.hasMore ?? false);
      this.loadedPagesChange.emit(this.loadedPages);

      if (this.restoring) {
        if (
          this.loadedPages < this.restoreTarget &&
          (response.hasMore ?? false) &&
          this.nextCursor
        ) {
          this.loadMore();
          return;
        }
        this.restoring = false;
        this.restoreTarget = 1;
        this.contentReady.emit();
        return;
      }
      if (!cursor) {
        this.contentReady.emit();
      }
    };

    this.activeRequest =
      tab === 'history'
        ? this.reading
            .history(page || 1, PAGE_SIZE, cursor || undefined)
            .subscribe({ next: onNext, error: onError })
        : this.reading
            .shelf(tab, page || 1, PAGE_SIZE, cursor || undefined, query || undefined)
            .subscribe({ next: onNext, error: onError });
  }

  private async loadFromCache(): Promise<void> {
    const tab = this.tab();
    const query = this.query().trim();
    const snapshot = await this.cache.get(this.userId(), tab);
    // Пока читали IndexedDB, сеть/запрос могли измениться и запустить новую загрузку.
    if (this.online() || this.tab() !== tab || this.query().trim() !== query) {
      return;
    }
    const cachedRows = snapshot?.rows ?? [];
    // Офлайн-снимок хранит только первую страницу — поиск ограничен этим снимком.
    const rows = query ? filterReadingRowsByQuery(cachedRows, query) : cachedRows;
    this.pageRows.set(rows);
    this.accumulated.set(rows);
    this.total.set(rows.length);
    this.hasMoreSignal.set(false);
    this.fromCache.set(true);
    this.error.set(false);
    this.loadedPages = 1;
    this.restoring = false;
    this.restoreTarget = 1;
    this.firstPageReady.emit();
    this.loadedPagesChange.emit(1);
    this.contentReady.emit();
  }

  protected isLocal(row: ReadingRow): boolean {
    return this.availableIds().has(this.fileIdOf(row));
  }

  protected refreshAvailability(): void {
    const seq = ++this.availabilitySeq;
    void this.downloads.checkLocal(this.filesOf(this.rows())).then((available) => {
      if (seq === this.availabilitySeq) {
        this.availableIds.set(available);
      }
    });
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
      this.removeRow(row);
      return;
    }
    void this.reading.putStatus(publicationId, status).then((saved) => {
      if (saved === null) {
        this.pageRows.set([...this.pageRows()]);
        this.accumulated.set([...this.accumulated()]);
        return;
      }
      void this.cache.removeFromShelves(this.userId(), publicationId);
      this.removeRow(row);
    });
  }

  private removeRow(row: ReadingRow): void {
    this.pageRows.update((rows) => rows.filter((candidate) => candidate.key !== row.key));
    this.accumulated.update((rows) => rows.filter((candidate) => candidate.key !== row.key));
    this.total.update((total) => Math.max(0, total - 1));
  }

  private filesOf(rows: readonly ReadingRow[]): { fileId: string; format: string }[] {
    return rows
      .map((row) => ({
        fileId: this.fileIdOf(row),
        format: row.progressFormat ?? row.publication.file?.format ?? 'fb2'
      }))
      .filter((file) => !!file.fileId);
  }

  private clearLiveTimer(): void {
    if (this.liveRefreshTimer !== null) {
      clearTimeout(this.liveRefreshTimer);
      this.liveRefreshTimer = null;
    }
  }

  private scheduleLiveRefresh(): void {
    if (!this.online() || this.seriesView()) {
      return;
    }
    this.clearLiveTimer();
    this.liveRefreshTimer = setTimeout(() => {
      this.liveRefreshTimer = null;
      this.quietRefresh();
    }, LIVE_REFRESH_DEBOUNCE_MS);
  }

  /**
   * Тихое обновление от сервера без включения скелетона loading, сброса
   * курсоров/страниц бесконечной ленты и вмешательства в restore прокрутки.
   * Параллельно сохраняет свежую первую страницу в офлайн-кэш (без поиска q).
   */
  private quietRefresh(): void {
    if (this.seriesView() || !this.online() || this.loading() || this.loadingMore() || this.restoring) {
      return;
    }
    this.liveRequest?.unsubscribe();
    const tab = this.tab();
    const query = this.query().trim();
    const targetPage = this.infinite() ? 1 : this.page();
    const onNext = (response: {
      items?: (httpserver_ReadingStatusShelfItem | httpserver_ReadingHistoryItem)[];
      total?: number;
    }): void => {
      const rows = (response.items ?? [])
        .map((item) => ('event' in item ? historyRow(item) : shelfRow(item)))
        .filter((row): row is ReadingRow => row !== null);
      this.fromCache.set(false);
      this.error.set(false);
      this.total.set(response.total ?? this.total());
      if (!this.infinite()) {
        this.pageRows.set(rows);
        this.accumulated.set(rows);
      } else {
        const nearTop =
          typeof window === 'undefined' || window.scrollY < NEAR_TOP_SCROLL_PX;
        this.accumulated.update((current) => mergeLiveReadingRows(current, rows, nearTop));
      }
      if (!query && targetPage === 1) {
        void this.cache.save(this.userId(), tab, rows);
      }
    };
    // Фоновый запрос: ошибка сети не должна стирать текущую ленту или включать error.
    const onError = (): void => undefined;
    this.liveRequest =
      tab === 'history'
        ? this.reading.history(targetPage, PAGE_SIZE, undefined).subscribe({ next: onNext, error: onError })
        : this.reading.shelf(tab, targetPage, PAGE_SIZE, undefined, query || undefined).subscribe({ next: onNext, error: onError });
  }

  private fileIdOf(row: ReadingRow): string {
    return row.progressFileId ?? row.publication.file?.id ?? '';
  }

  private userId(): string {
    return this.authStore.user()?.id ?? '';
  }
}
