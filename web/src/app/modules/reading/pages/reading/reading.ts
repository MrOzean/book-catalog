import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  computed,
  inject,
  signal
} from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, ParamMap, Router } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzTabComponent, NzTabsComponent } from 'ng-zorro-antd/tabs';

import { ViewStateService, ViewStateSnapshot } from '@app/services/navigation/view-state.service';
import { ViewStateLocator } from '@app/services/navigation/view-state-locator';
import { DownloadsPanel } from '../../components/downloads-panel/downloads-panel';
import { ReadingFeed } from '../../components/reading-feed/reading-feed';
import { ShelvesPanel } from '../../components/shelves-panel/shelves-panel';
import { SmartListsPanel } from '../../components/smart-lists-panel/smart-lists-panel';
import {
  READING_TABS,
  ReadingFeedTab,
  ReadingQuery,
  ReadingTab,
  isFeedTab,
  parseReadingQuery,
  readingQueryToParams
} from '../../reading-query';
import { ReadingPrefs } from '../../reading-prefs';

export {
  READING_TABS,
  isFeedTab,
  parseReadingQuery,
  readingQueryToParams,
  type ReadingFeedTab,
  type ReadingQuery,
  type ReadingTab
};

/**
 * «Моё чтение» (/reading): агрегатор вкладок. Держит только состояние URL и
 * восстановление позиции, а содержимое вкладок отдают самостоятельные панели.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reading',
  imports: [
    TranslocoPipe,
    NzTabComponent,
    NzTabsComponent,
    DownloadsPanel,
    ReadingFeed,
    ShelvesPanel,
    SmartListsPanel
  ],
  templateUrl: './reading.html',
  styleUrl: './reading.scss'
})
export class ReadingPage {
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
  protected readonly feedTab = computed<ReadingFeedTab>(() => {
    const tab = this.tab();
    return isFeedTab(tab) ? tab : 'reading';
  });

  /** Восстановление сохранённого состояния страницы (query/прокрутка/порции ленты). */
  private readonly locator: ViewStateLocator<ReadingQuery>;
  private readonly restorePagesTarget = signal(0);
  /** Сколько порций бесконечной ленты нужно догрузить при возврате. */
  protected readonly restorePages = computed(() => Math.max(1, this.restorePagesTarget()));
  private restoreQueryKey = '';
  private loadedPages = 1;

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
    }
    if (this.locator.restoreKey) {
      this.restoreQueryKey = this.locator.restoreKey;
      if (this.infinite()) {
        this.restorePagesTarget.set(
          Math.max(1, Number(this.locator.extra('infinitePages')) || 1)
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
      this.restorePagesTarget.set(0);
      this.restoreQueryKey = '';
      this.loadedPages = 1;
    }
    this.tab.set(query.tab);
    this.page.set(query.page);
    this.shelf.set(query.shelf);
    this.list.set(query.list);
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
    const infinitePages =
      this.infinite() && isFeedTab(query.tab)
        ? this.locator.ready
          ? Math.max(this.loadedPages, this.restorePagesTarget() || 1)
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
    this.locator.markReady();
    this.locator.finishScrollRestore();
    this.saveState();
  }

  protected onFeedFirstPageReady(): void {
    this.locator.markReady();
    this.saveState();
  }

  protected onFeedLoadedPages(count: number): void {
    this.loadedPages = count;
    this.saveState();
  }

  /** Лента отрисовала первую порцию (или все восстановленные) — можно вернуть прокрутку. */
  protected onFeedReady(): void {
    this.restorePagesTarget.set(0);
    this.restoreQueryKey = '';
    this.locator.finishScrollRestore();
    this.saveState();
  }
}
