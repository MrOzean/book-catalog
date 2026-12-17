import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  computed,
  effect,
  inject,
  input,
  output,
  signal,
  untracked,
  viewChild,
} from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputModule } from 'ng-zorro-antd/input';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { GenreSelect } from '@app/modules/catalog/components/genre-select/genre-select';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SmartListDoc, SmartListsStore } from '@app/services/reading/shelves.service';
import {
  SmartListRule,
  normalizeSmartListRule,
  ruleSummaryParts,
  ruleToCatalogParams,
} from '@app/services/reading/smart-list-rule';
import { AddToShelf } from '@app/ui/add-to-shelf/add-to-shelf';
import { Confirm } from '@app/ui/confirm/confirm';
import { PublicationCard } from '@app/ui/publication-card/publication-card';
import { Select } from '@app/ui/select/select';
import { SuggestInput } from '@app/ui/suggest-input/suggest-input';
import { ReadingSplit } from '../reading-split/reading-split';
import { ReadingPrefs } from '../../reading-prefs';
import { SmartListsFeedCache } from '../../smart-lists-feed-cache';

const PAGE_SIZE = 20;
/** Крупная порция при восстановлении ленты после возврата. */
const RESTORE_PAGE_SIZE = 100;
/** Запас сентинела ленты до нижней кромки: догрузка начинается заранее. */
const SENTINEL_ROOT_MARGIN_PX = 400;

interface SmartListResults {
  items: catalog_Publication[];
  hasMore: boolean;
  nextCursor?: string;
  fromCache: boolean;
}

/** Вкладка «Мои списки»: умные списки, их правила, выдача и офлайн-кэш. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-smart-lists-panel',
  imports: [
    FormsModule,
    RouterLink,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCheckboxComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzInputModule,
    NzOptionComponent,
    NzSelectComponent,
    NzSpinComponent,
    AddToShelf,
    Confirm,
    GenreSelect,
    PublicationCard,
    ReadingSplit,
    Select,
    SuggestInput,
  ],
  templateUrl: './smart-lists-panel.html',
  styleUrl: './smart-lists-panel.scss',
})
export class SmartListsPanel {
  private readonly store = inject(SmartListsStore);
  private readonly reading = inject(ReadingStateService);
  private readonly genres = inject(GenreDictionary);
  private readonly prefs = inject(ReadingPrefs);
  private readonly feedCache = inject(SmartListsFeedCache);

  protected readonly genreNodes = this.genres.nodes;
  /** Вид выдачи переключается только в профиле, здесь — чтение настройки. */
  protected readonly view = this.prefs.smartListsView;
  /** Вид ленты (пейджер / бесконечная лента) — та же настройка, что у полок. */
  protected readonly infinite = this.prefs.infiniteScroll;

  /** Выбранный список и страница выдачи из URL (постоянные ссылки/возврат). */
  readonly listId = input<string>('');
  readonly listPage = input<number>(1);
  /** Сколько элементов ленты нужно восстановить при возврате на страницу. */
  readonly restoreItems = input(1);
  readonly queryChange = output<{ id: string; page: number; replace: boolean }>();
  readonly firstPageReady = output<void>();
  readonly loadedItemsChange = output<number>();
  readonly contentReady = output<void>();

  protected readonly enabled = this.reading.enabled;
  protected readonly lists = signal<SmartListDoc[]>([]);
  private readonly listsReady = signal(false);
  /** Списки перечитаны из хранилища (снимок из кеша уже мог отрисоваться раньше). */
  private readonly listsSynced = signal(false);
  protected readonly selectedId = computed(() => {
    const id = this.listId();
    return this.lists().some((list) => list.id === id) ? id : '';
  });
  protected readonly items = signal<catalog_Publication[]>([]);
  protected readonly fromCache = signal(false);
  protected readonly loading = signal(false);
  protected readonly resultsLoading = signal(true);
  protected readonly loadingMore = signal(false);
  protected readonly moreError = signal(false);
  protected readonly page = computed(() => Math.max(1, this.listPage()));
  protected readonly hasMore = signal(false);
  protected readonly formOpen = signal(false);
  protected readonly editingId = signal('');
  protected readonly selectedIds = signal<Set<string>>(new Set());
  protected readonly selectedCount = computed(() => this.selectedIds().size);
  protected readonly allSelected = computed(() => {
    const lists = this.lists();
    return lists.length > 0 && lists.every((list) => this.selectedIds().has(list.id));
  });

  protected formName = '';
  protected formQuery = '';
  protected readonly formAuthors = signal<string[]>([]);
  protected readonly formGenres = signal<string[]>([]);
  protected formStatuses: string[] = [];
  protected formHideRead = false;

  private loadGeneration = 0;
  private nextCursor = '';
  private restoreTarget = 1;
  private restoring = false;
  /** Ручной перезапуск выдачи (после сохранения выбранного списка). */
  private readonly reloadNonce = signal(0);
  private readonly sentinel = viewChild<ElementRef<HTMLElement>>('sentinel');

  constructor() {
    const cachedLists = this.store.cachedLists();
    if (cachedLists !== null) {
      this.lists.set(cachedLists);
      this.listsReady.set(true);
    }
    void this.reload();
    // Явная смена URL (выбор списка/страницы, назад/вперёд) или вида ленты
    // перезагружает выдачу; в бесконечном режиме номер страницы из URL не нужен.
    effect(() => {
      if (!this.listsReady()) {
        return;
      }
      const id = this.selectedId();
      const page = this.infinite() ? 1 : this.page();
      this.reloadNonce();
      untracked(() => this.startLoad(id, page));
    });
    // Удалённый/неизвестный список очищаем из URL (только после свежего чтения
    // списков, чтобы устаревший кеш не сбросил URL).
    effect(() => {
      if (!this.listsSynced()) {
        return;
      }
      const requested = this.listId();
      if (requested && !this.lists().some((list) => list.id === requested)) {
        this.queryChange.emit({ id: '', page: 1, replace: true });
      }
    });

    // Бесконечная лента: догрузка по сентинелу + ручная проверка позиции после
    // отрисовки (как у ленты полок/каталога: IntersectionObserver может не
    // сработать, если сентинел уже в зоне видимости).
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
        { rootMargin: `${SENTINEL_ROOT_MARGIN_PX}px` },
      );
      observer.observe(el);
      onCleanup(() => observer.disconnect());
    });

    effect((onCleanup) => {
      if (
        !this.infinite() ||
        this.resultsLoading() ||
        this.loadingMore() ||
        this.moreError() ||
        !this.hasMore() ||
        !this.selectedId()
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

  private async reload(): Promise<void> {
    if (!this.enabled()) {
      return;
    }
    const lists = await this.store.list();
    this.lists.set(lists);
    this.listsReady.set(true);
    this.listsSynced.set(true);
    const existing = new Set(lists.map((list) => list.id));
    this.selectedIds.update((set) => {
      const kept = new Set([...set].filter((id) => existing.has(id)));
      return kept.size === set.size ? set : kept;
    });
  }

  private startLoad(id: string, page: number): void {
    const generation = ++this.loadGeneration;
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.nextCursor = '';
    this.restoreTarget = Math.max(1, this.restoreItems());
    this.restoring = this.infinite() && this.restoreTarget > 1;
    if (!id) {
      this.items.set([]);
      this.hasMore.set(false);
      this.fromCache.set(false);
      this.resultsLoading.set(false);
      this.restoring = false;
      this.restoreTarget = 1;
      this.contentReady.emit();
      return;
    }
    this.resultsLoading.set(true);
    this.items.set([]);
    this.fromCache.set(false);
    if (this.infinite()) {
      const cached = this.feedCache.getFeed(id);
      if (cached) {
        this.applyCachedFeed(id, cached);
        return;
      }
      const firstPageSize = this.restoring
        ? Math.min(RESTORE_PAGE_SIZE, Math.max(PAGE_SIZE, this.restoreTarget))
        : PAGE_SIZE;
      void this.loadFirstPage(id, 1, generation, firstPageSize);
      return;
    }
    const cachedPage = this.feedCache.getPage(id, page);
    if (cachedPage) {
      this.applyPageResult(
        {
          items: cachedPage.items,
          hasMore: cachedPage.hasMore,
          ...(cachedPage.nextCursor ? { nextCursor: cachedPage.nextCursor } : {}),
          fromCache: false,
        },
        id,
        generation,
      );
      return;
    }
    void this.loadFirstPage(id, page, generation, PAGE_SIZE);
  }

  private applyCachedFeed(id: string, cached: NonNullable<ReturnType<SmartListsFeedCache['getFeed']>>): void {
    this.items.set(cached.items);
    this.hasMore.set(cached.hasMore);
    this.nextCursor = cached.nextCursor;
    this.fromCache.set(false);
    this.resultsLoading.set(false);
    this.firstPageReady.emit();
    this.loadedItemsChange.emit(this.items().length);
    const needMore =
      this.infinite() &&
      this.restoring &&
      cached.items.length < this.restoreTarget &&
      cached.hasMore &&
      !!cached.nextCursor;
    if (needMore) {
      void this.restoreRemaining(id, this.loadGeneration);
      return;
    }
    this.restoring = false;
    this.restoreTarget = 1;
    this.contentReady.emit();
  }

  private applyPageResult(result: SmartListResults, id: string, generation: number): void {
    if (generation !== this.loadGeneration || this.selectedId() !== id) {
      return;
    }
    this.items.set(result.items);
    this.hasMore.set(result.hasMore);
    this.fromCache.set(result.fromCache);
    this.nextCursor = result.nextCursor ?? '';
    this.resultsLoading.set(false);
    this.firstPageReady.emit();
    this.loadedItemsChange.emit(this.items().length);
    this.restoring = false;
    this.restoreTarget = 1;
    this.contentReady.emit();
  }

  private async loadFirstPage(
    id: string,
    page: number,
    generation: number,
    pageSize: number,
  ): Promise<void> {
    let result: SmartListResults | null = null;
    try {
      result = await this.store.loadResults(id, page, pageSize);
    } catch {
      result = null;
    }
    if (generation !== this.loadGeneration || this.selectedId() !== id) {
      return;
    }
    if (!result) {
      this.items.set([]);
      this.hasMore.set(false);
      this.fromCache.set(false);
      this.resultsLoading.set(false);
      this.restoring = false;
      this.restoreTarget = 1;
      this.contentReady.emit();
      return;
    }
    if (this.infinite()) {
      if (!result.fromCache) {
        this.feedCache.appendFeedChunk(id, {
          requestedSize: pageSize,
          items: result.items,
          hasMore: result.hasMore,
          nextCursor: result.nextCursor ?? '',
        });
      }
      this.items.set(result.items);
      this.hasMore.set(result.hasMore);
      this.fromCache.set(result.fromCache);
      this.nextCursor = result.nextCursor ?? '';
      this.resultsLoading.set(false);
      this.firstPageReady.emit();
      this.loadedItemsChange.emit(this.items().length);
      if (
        this.restoring &&
        !result.fromCache &&
        result.items.length < this.restoreTarget &&
        this.hasMore() &&
        this.nextCursor
      ) {
        await this.restoreRemaining(id, generation);
        return;
      }
      if (generation !== this.loadGeneration || this.selectedId() !== id) {
        return;
      }
      this.restoring = false;
      this.restoreTarget = 1;
      this.contentReady.emit();
      return;
    }
    if (!result.fromCache) {
      this.feedCache.putPage(id, page, {
        items: result.items,
        hasMore: result.hasMore,
        ...(result.nextCursor ? { nextCursor: result.nextCursor } : {}),
      });
    }
    this.applyPageResult(result, id, generation);
  }

  private async restoreRemaining(id: string, generation: number): Promise<void> {
    while (
      this.restoring &&
      generation === this.loadGeneration &&
      this.selectedId() === id &&
      this.items().length < this.restoreTarget &&
      this.hasMore() &&
      this.nextCursor
    ) {
      const before = this.items().length;
      const remaining = Math.max(1, this.restoreTarget - before);
      const pageSize = Math.min(RESTORE_PAGE_SIZE, remaining);
      this.loadingMore.set(true);
      const loaded = await this.loadMorePage(id, generation, pageSize);
      if (!loaded) {
        return;
      }
      if (this.items().length === before) {
        this.loadingMore.set(false);
        break;
      }
    }
    if (generation !== this.loadGeneration || this.selectedId() !== id) {
      return;
    }
    this.loadingMore.set(false);
    this.restoring = false;
    this.restoreTarget = 1;
    this.contentReady.emit();
  }

  private async loadMorePage(id: string, generation: number, pageSize: number): Promise<boolean> {
    const cursor = this.nextCursor;
    if (!cursor) {
      return false;
    }
    let result: SmartListResults | null = null;
    try {
      result = await this.store.loadResults(id, 1, pageSize, cursor);
    } catch {
      result = null;
    }
    if (generation !== this.loadGeneration || this.selectedId() !== id) {
      return false;
    }
    if (!result) {
      this.loadingMore.set(false);
      if (this.restoring) {
        this.restoring = false;
        this.restoreTarget = 1;
        this.contentReady.emit();
      } else {
        this.moreError.set(true);
      }
      return false;
    }
    if (!result.fromCache) {
      this.feedCache.appendFeedChunk(id, {
        requestedSize: pageSize,
        items: result.items,
        hasMore: result.hasMore,
        nextCursor: result.nextCursor ?? '',
      });
    }
    this.items.update((items) => [...items, ...result.items]);
    this.fromCache.set(result.fromCache);
    if (result.items.length === 0) {
      this.hasMore.set(false);
      this.nextCursor = '';
    } else {
      this.hasMore.set(result.hasMore);
      this.nextCursor = result.nextCursor ?? '';
    }
    this.loadingMore.set(false);
    this.moreError.set(false);
    this.loadedItemsChange.emit(this.items().length);
    return true;
  }

  protected loadMore(): void {
    if (
      !this.infinite() ||
      this.resultsLoading() ||
      this.loadingMore() ||
      this.moreError() ||
      !this.hasMore() ||
      !this.nextCursor ||
      this.fromCache()
    ) {
      return;
    }
    const id = this.selectedId();
    if (!id) {
      return;
    }
    this.moreError.set(false);
    this.loadingMore.set(true);
    void this.loadMorePage(id, this.loadGeneration, PAGE_SIZE);
  }

  protected retryMore(): void {
    this.moreError.set(false);
    this.loadMore();
  }

  protected openList(list: SmartListDoc, page = 1): void {
    this.queryChange.emit({ id: list.id, page: Math.max(1, page), replace: false });
  }

  protected startCreate(): void {
    this.editingId.set('');
    this.formName = '';
    this.formQuery = '';
    this.formAuthors.set([]);
    this.formGenres.set([]);
    this.formStatuses = [];
    this.formHideRead = false;
    this.formOpen.set(true);
  }

  protected startEdit(list: SmartListDoc): void {
    this.editingId.set(list.id);
    const rule = normalizeSmartListRule(list.rule);
    this.formName = list.name;
    this.formQuery = rule.query ?? '';
    this.formAuthors.set([...(rule.author ?? [])]);
    this.formGenres.set([...(rule.genre ?? [])]);
    this.formStatuses = [...(rule.readingStatus ?? [])];
    this.formHideRead = rule.hideRead ?? false;
    this.formOpen.set(true);
  }

  protected cancelForm(): void {
    this.formOpen.set(false);
  }

  private buildRule(base?: SmartListRule): SmartListRule {
    const preserved: SmartListRule = base
      ? {
          ...(base.libraryId?.length ? { libraryId: base.libraryId } : {}),
          ...(base.format?.length ? { format: base.format } : {}),
          ...(base.language?.length ? { language: base.language } : {}),
          ...(base.series?.length ? { series: base.series } : {}),
          ...(base.keyword?.length ? { keyword: base.keyword } : {}),
          ...(base.isbn?.length ? { isbn: base.isbn } : {}),
          ...(base.authorOperation ? { authorOperation: base.authorOperation } : {}),
          ...(base.seriesOperation ? { seriesOperation: base.seriesOperation } : {}),
          ...(base.genreOperation ? { genreOperation: base.genreOperation } : {}),
          ...(base.keywordOperation ? { keywordOperation: base.keywordOperation } : {}),
          ...(base.availability ? { availability: base.availability } : {}),
          ...(base.year ? { year: base.year } : {}),
          ...(base.yearMin ? { yearMin: base.yearMin } : {}),
          ...(base.yearMax ? { yearMax: base.yearMax } : {}),
          ...(base.rating ? { rating: base.rating } : {}),
          ...(base.ratingMin ? { ratingMin: base.ratingMin } : {}),
          ...(base.hideDuplicates ? { hideDuplicates: true } : {}),
          ...(base.sort ? { sort: base.sort } : {}),
          ...(base.order ? { order: base.order } : {}),
        }
      : {};
    return normalizeSmartListRule({
      ...preserved,
      ...(this.formQuery.trim() ? { query: this.formQuery.trim() } : {}),
      ...(this.formAuthors().length ? { author: this.formAuthors() } : {}),
      ...(this.formGenres().length ? { genre: this.formGenres() } : {}),
      ...(this.formStatuses.length ? { readingStatus: this.formStatuses } : {}),
      ...(this.formHideRead ? { hideRead: true } : {}),
    });
  }

  protected async saveForm(): Promise<void> {
    const name = this.formName.trim();
    if (!name) return;
    const editingId = this.editingId();
    let targetId = editingId;
    if (editingId) {
      const existing = this.lists().find((list) => list.id === editingId);
      await this.store.update(editingId, { name, rule: this.buildRule(existing?.rule) });
      this.feedCache.clearList(editingId);
    } else {
      const created = await this.store.create(name, this.buildRule());
      if (created) {
        targetId = created.id;
      }
    }
    this.formOpen.set(false);
    await this.reload();
    if (!targetId || !this.lists().some((list) => list.id === targetId)) {
      return;
    }
    if (targetId === this.selectedId() && (this.infinite() || this.page() === 1)) {
      this.reloadNonce.update((value) => value + 1);
    } else {
      this.queryChange.emit({ id: targetId, page: 1, replace: false });
    }
  }

  protected isSelected(id: string): boolean {
    return this.selectedIds().has(id);
  }

  protected toggleSelected(id: string, checked: boolean): void {
    this.selectedIds.update((set) => {
      const next = new Set(set);
      if (checked) {
        next.add(id);
      } else {
        next.delete(id);
      }
      return next;
    });
  }

  protected toggleAllSelected(checked: boolean): void {
    this.selectedIds.set(checked ? new Set(this.lists().map((list) => list.id)) : new Set());
  }

  protected async removeList(list: SmartListDoc): Promise<void> {
    await this.store.remove(list.id);
    this.feedCache.clearList(list.id);
    this.selectedIds.update((set) => {
      if (!set.has(list.id)) return set;
      const next = new Set(set);
      next.delete(list.id);
      return next;
    });
    await this.reload();
  }

  protected async removeSelected(): Promise<void> {
    const ids = [...this.selectedIds()];
    if (!ids.length) {
      return;
    }
    for (const id of ids) {
      await this.store.remove(id);
      this.feedCache.clearList(id);
    }
    this.selectedIds.set(new Set());
    await this.reload();
  }

  protected selectedList(): SmartListDoc | null {
    return this.lists().find((list) => list.id === this.selectedId()) ?? null;
  }

  protected summary(list: SmartListDoc): Array<{ key: string; value: string }> {
    return ruleSummaryParts(list.rule);
  }

  protected summaryValue(part: { key: string; value: string }): string {
    if (part.key === 'readingStatus') {
      return part.value
        .split(', ')
        .map((status) =>
          status === 'notstarted' ? 'notstarted' : status,
        )
        .join(', ');
    }
    return part.value;
  }

  protected catalogParams(rule: SmartListRule): Record<string, string | string[]> {
    return ruleToCatalogParams(rule);
  }
}
