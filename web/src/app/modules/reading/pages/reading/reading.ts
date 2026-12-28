import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  computed,
  inject,
  signal
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, ParamMap, Router } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzTabComponent, NzTabsComponent } from 'ng-zorro-antd/tabs';

import { ViewStateService, ViewStateSnapshot } from '@app/services/navigation/view-state.service';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { RadioGroup } from '@app/ui/radio-group/radio-group';
import { DownloadsPanel } from '../../components/downloads-panel/downloads-panel';
import { ReadingFeed } from '../../components/reading-feed/reading-feed';
import { SeriesReadingList } from '../../components/series-reading-list/series-reading-list';
import { ShelvesPanel } from '../../components/shelves-panel/shelves-panel';
import { SmartListsPanel } from '../../components/smart-lists-panel/smart-lists-panel';
import {
  READING_TABS,
  ReadingFeedTab,
  ReadingQuery,
  ReadingScope,
  ReadingTab,
  isFeedTab,
  isStatusShelfTab,
  parseReadingQuery,
  readingQueryToParams
} from '../../reading-query';
import { ReadingPrefs } from '../../reading-prefs';

export {
  READING_TABS,
  isFeedTab,
  isStatusShelfTab,
  parseReadingQuery,
  readingQueryToParams,
  type ReadingFeedTab,
  type ReadingQuery,
  type ReadingScope,
  type ReadingTab
};

/** Страница умного списка в режиме бесконечной ленты по умолчанию (для старых снимков). */
const SMART_LIST_PAGE_SIZE = 20;
/** Сколько кадров ждём появления карточки-якоря после обновления сигналов списка. */
const ANCHOR_WAIT_MAX_FRAMES = 15;

/**
 * «Моё чтение» (/reading): агрегатор вкладок. Держит только состояние URL и
 * восстановление позиции, а содержимое вкладок отдают самостоятельные панели.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reading',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzTabComponent,
    NzTabsComponent,
    RadioGroup,
    DownloadsPanel,
    ReadingFeed,
    SeriesReadingList,
    ShelvesPanel,
    SmartListsPanel
  ],
  templateUrl: './reading.html',
  styleUrl: './reading.scss'
})
export class ReadingPage {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
  private readonly route = inject(ActivatedRoute);
  private readonly router = inject(Router);
  private readonly prefs = inject(ReadingPrefs);
  private readonly viewState = inject(ViewStateService);

  protected readonly tabs = READING_TABS;
  protected readonly infinite = this.prefs.infiniteScroll;

  protected readonly tab = signal<ReadingTab>('reading');
  protected readonly page = signal(1);
  /** Выбранная личная полка (вкладка shelves) — синхронизируется с URL. */
  protected readonly shelf = signal('');
  /** Выбранный умный список (вкладка smartLists) — синхронизируется с URL. */
  protected readonly list = signal('');
  /** Поисковый запрос статусной полки (reading/want/done) — синхронизируется с URL. */
  protected readonly q = signal('');
  /** Режим статусной полки: публикации или серии комиксов (`scope` в URL). */
  protected readonly scope = signal<ReadingScope>('books');
  protected readonly isStatusTab = computed(() => isStatusShelfTab(this.tab()));
  protected readonly feedTab = computed<ReadingFeedTab>(() => {
    const tab = this.tab();
    return isFeedTab(tab) ? tab : 'reading';
  });

  /** Восстановление сохранённого состояния страницы (query/прокрутка/порции ленты). */
  private readonly locator: ViewStateLocator<ReadingQuery>;
  private readonly restorePagesTarget = signal(0);
  private readonly restoreItemsTarget = signal(0);
  /** Сколько порций бесконечной ленты нужно догрузить при возврате. */
  protected readonly restorePages = computed(() => Math.max(1, this.restorePagesTarget()));
  /** Сколько элементов выдачи умного списка нужно восстановить при возврате. */
  protected readonly restoreItems = computed(() => Math.max(1, this.restoreItemsTarget()));
  private restoreQueryKey = '';
  private restoreAnchor: { id: string; offset: number } | null = null;
  private loadedPages = 1;
  private loadedItems = 1;
  private loadedKey = '';

  constructor() {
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
      this.q.set(restored.q);
      this.scope.set(restored.scope ?? 'books');
    }
    if (this.locator.restoreKey) {
      this.restoreQueryKey = this.locator.restoreKey;
      if (this.infinite()) {
        const savedPages = Number(this.locator.extra('infinitePages')) || 1;
        this.restorePagesTarget.set(Math.max(1, savedPages));
        const savedItems = Number(this.locator.extra('infiniteItems'));
        const targetItems =
          Number.isFinite(savedItems) && savedItems > 0
            ? savedItems
            : Math.max(1, savedPages) * SMART_LIST_PAGE_SIZE;
        this.restoreItemsTarget.set(Math.max(1, Math.round(targetItems)));
      }
      const anchorId = this.locator.extra<string>('anchorId');
      const anchorOffset = this.locator.extra<number>('anchorOffset');
      if (typeof anchorId === 'string' && anchorId && typeof anchorOffset === 'number') {
        this.restoreAnchor = { id: anchorId, offset: anchorOffset };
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
  }

  private viewStateKey(query: ReadingQuery): string {
    return `${query.tab}:${query.page}:${query.shelf}:${query.list}:${query.q}:${query.scope ?? 'books'}`;
  }

  private currentQuery(): ReadingQuery {
    return {
      tab: this.tab(),
      page: this.page(),
      shelf: this.shelf(),
      list: this.list(),
      q: this.q(),
      scope: this.scope()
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
      this.restorePagesTarget.set(0);
      this.restoreItemsTarget.set(0);
      this.restoreQueryKey = '';
      this.restoreAnchor = null;
      this.loadedPages = 1;
      this.loadedItems = 1;
      this.loadedKey = '';
    }
    this.tab.set(query.tab);
    this.page.set(query.page);
    this.shelf.set(query.shelf);
    this.list.set(query.list);
    this.q.set(query.q);
    this.scope.set(query.scope ?? 'books');
    if (!isFeedTab(query.tab)) {
      // Панели не ходят в сеть лентой: готовность отмечаем сразу, а прокрутку
      // восстановит их contentReady после отрисовки содержимого.
      this.locator.markReady();
    }
    this.saveState();
  }

  private snapshotExtras(query: ReadingQuery, existing: ViewStateSnapshot | null): Record<string, unknown> {
    const key = this.viewStateKey(query);
    const same = existing?.['queryKey'] === key;
    const loaded = this.loadedKey === key;
    const feedInfinite = this.infinite() && isFeedTab(query.tab);
    const smartListInfinite =
      this.infinite() && query.tab === 'smartLists' && !!query.list;
    const extras: Record<string, unknown> = {};
    if (feedInfinite) {
      extras['infinitePages'] = this.locator.ready
        ? Math.max(this.loadedPages, this.restorePagesTarget() || 1)
        : same
          ? existing?.['infinitePages']
          : undefined;
    } else if (smartListInfinite) {
      const existingItems =
        typeof existing?.['infiniteItems'] === 'number'
          ? existing['infiniteItems']
          : typeof existing?.['infinitePages'] === 'number'
            ? existing['infinitePages'] * SMART_LIST_PAGE_SIZE
            : undefined;
      const infiniteItems = this.locator.ready
        ? Math.max(1, this.loadedItems, this.restoreItemsTarget() || 0)
        : same
          ? existingItems
          : undefined;
      extras['infiniteItems'] = infiniteItems;
      if (typeof infiniteItems === 'number') {
        extras['infinitePages'] = Math.max(
          1,
          Math.ceil(infiniteItems / SMART_LIST_PAGE_SIZE)
        );
      }
    } else {
      extras['infinitePages'] = undefined;
    }

    let anchorId = same ? existing?.['anchorId'] : undefined;
    let anchorOffset = same ? existing?.['anchorOffset'] : undefined;
    if (loaded && !this.locator.restoring) {
      const captured = this.captureAnchor();
      if (captured) {
        anchorId = captured.id;
        anchorOffset = captured.offset;
      }
    }
    if (typeof anchorId === 'string' && anchorId && typeof anchorOffset === 'number') {
      extras['anchorId'] = anchorId;
      extras['anchorOffset'] = anchorOffset;
    }
    return extras;
  }

  /** Первая видимая карточка активной выдачи и её top относительно вьюпорта. */
  private captureAnchor(): { id: string; offset: number } | null {
    if (typeof window === 'undefined') {
      return null;
    }
    const nodes = this.host.nativeElement.querySelectorAll<HTMLElement>('[data-publication-id]');
    for (const node of nodes) {
      const rect = node.getBoundingClientRect();
      if (rect.bottom > 0 && rect.top < window.innerHeight) {
        const id = node.dataset['publicationId'];
        if (id) {
          return { id, offset: Math.round(rect.top) };
        }
      }
    }
    return null;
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

  /** Запускает восстановление прокрутки (по якорю, с откатом к scrollY). */
  private finishScrollRestore(): void {
    this.locator.finishScrollRestore((y, options) => this.restoreScrollWithAnchor(y, options));
  }

  private async restoreScrollWithAnchor(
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
      this.navigateReading({
        tab,
        page: 1,
        shelf: '',
        list: '',
        q: isStatusShelfTab(tab) ? this.q() : '',
        scope: isStatusShelfTab(tab) ? this.scope() : 'books'
      });
    }
  }

  /** Переключатель «Книги / Серии» на статусной полке: в URL и со сбросом страницы. */
  protected onScopeChange(raw: string | number): void {
    const next: ReadingScope = raw === 'series' ? 'series' : 'books';
    if (next === this.scope() || !isStatusShelfTab(this.tab())) {
      return;
    }
    this.navigateReading({ ...this.currentQuery(), scope: next, page: 1 });
  }

  protected selectPage(page: number): void {
    this.navigateReading({
      ...this.currentQuery(),
      page: page > 0 ? page : 1
    });
  }

  /** Поиск по статусной полке: запрос в URL, страница сбрасывается без записи в историю. */
  protected onShelfQueryChange(q: string): void {
    const trimmed = q.trim();
    if (trimmed === this.q()) {
      return;
    }
    this.navigateReading({ ...this.currentQuery(), q: trimmed, page: 1 }, true);
  }

  /** Выбор полки/списка из панели: состояние храним в URL (назад/ссылки/обновление). */
  protected onShelfChange(event: { id: string; replace: boolean }): void {
    this.navigateReading(
      { tab: 'shelves', page: 1, shelf: event.id, list: '', q: '', scope: 'books' },
      event.replace
    );
  }

  protected onSmartListChange(event: { id: string; page: number; replace: boolean }): void {
    this.navigateReading(
      { tab: 'smartLists', page: event.page > 0 ? event.page : 1, shelf: '', list: event.id, q: '', scope: 'books' },
      event.replace
    );
  }

  /** Содержимое полки/списка отрисовано — можно применять сохранённую прокрутку. */
  protected onPanelReady(): void {
    this.locator.markReady();
    this.loadedKey = this.viewStateKey(this.currentQuery());
    this.finishScrollRestore();
    this.saveState();
  }

  protected onFeedFirstPageReady(): void {
    this.locator.markReady();
    this.loadedKey = this.viewStateKey(this.currentQuery());
    this.saveState();
  }

  protected onFeedLoadedPages(count: number): void {
    this.loadedPages = count;
    this.saveState();
  }

  protected onSmartListLoadedItems(count: number): void {
    this.loadedItems = Math.max(1, count);
    this.loadedKey = this.viewStateKey(this.currentQuery());
    this.saveState();
  }

  /** Лента/выдача списка отрисовала нужные порции — можно вернуть прокрутку. */
  protected onFeedReady(): void {
    this.restorePagesTarget.set(0);
    this.restoreItemsTarget.set(0);
    this.restoreQueryKey = '';
    this.finishScrollRestore();
    this.saveState();
  }
}
