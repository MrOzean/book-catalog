import { ChangeDetectionStrategy, Component, computed, effect, inject, input, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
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
import { ReadingSplit } from '../components/reading-split/reading-split';
import { ReadingPrefs } from '../reading-prefs';

/** Вкладка «Мои списки»: умные списки, их правила, выдача и офлайн-кэш. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-smart-lists-panel',
  imports: [
    FormsModule,
    RouterLink,
    TranslocoPipe,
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

  protected readonly genreNodes = this.genres.nodes;
  /** Вид выдачи переключается только в профиле, здесь — чтение настройки. */
  protected readonly view = this.prefs.smartListsView;

  /** Выбранный список и страница выдачи из URL (постоянные ссылки/возврат). */
  readonly listId = input<string>('');
  readonly listPage = input<number>(1);
  readonly queryChange = output<{ id: string; page: number; replace: boolean }>();
  readonly contentReady = output<void>();

  protected readonly enabled = this.reading.enabled;
  protected readonly lists = signal<SmartListDoc[]>([]);
  private readonly listsReady = signal(false);
  protected readonly selectedId = computed(() => {
    const id = this.listId();
    return this.lists().some((list) => list.id === id) ? id : '';
  });
  protected readonly items = signal<catalog_Publication[]>([]);
  protected readonly fromCache = signal(false);
  protected readonly loading = signal(false);
  protected readonly resultsLoading = signal(false);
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

  constructor() {
    void this.reload();
    // Явная смена URL (выбор списка/страницы, назад/вперёд) перезагружает выдачу.
    effect(() => {
      if (!this.listsReady()) {
        return;
      }
      const id = this.selectedId();
      const page = this.page();
      if (!id) {
        this.loadGeneration += 1;
        this.items.set([]);
        this.hasMore.set(false);
        this.fromCache.set(false);
        this.resultsLoading.set(false);
        this.contentReady.emit();
        return;
      }
      void this.loadResults(id, page);
    });
    // Удалённый/неизвестный список очищаем из URL.
    effect(() => {
      if (!this.listsReady()) {
        return;
      }
      const requested = this.listId();
      if (requested && !this.lists().some((list) => list.id === requested)) {
        this.queryChange.emit({ id: '', page: 1, replace: true });
      }
    });
  }

  private async reload(): Promise<void> {
    if (!this.enabled()) {
      return;
    }
    const lists = await this.store.list();
    this.lists.set(lists);
    this.listsReady.set(true);
    const existing = new Set(lists.map((list) => list.id));
    this.selectedIds.update((set) => {
      const kept = new Set([...set].filter((id) => existing.has(id)));
      return kept.size === set.size ? set : kept;
    });
  }

  private async loadResults(id: string, page: number): Promise<void> {
    const generation = ++this.loadGeneration;
    this.resultsLoading.set(true);
    try {
      const result = await this.store.loadResults(id, page, 20);
      if (generation !== this.loadGeneration || this.selectedId() !== id || this.page() !== page) {
        return;
      }
      this.items.set(result.items);
      this.hasMore.set(result.hasMore);
      this.fromCache.set(result.fromCache);
      this.resultsLoading.set(false);
      this.contentReady.emit();
    } catch {
      if (generation !== this.loadGeneration) {
        return;
      }
      this.items.set([]);
      this.hasMore.set(false);
      this.fromCache.set(false);
      this.resultsLoading.set(false);
      this.contentReady.emit();
    }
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
    if (targetId === this.selectedId() && this.page() === 1) {
      await this.loadResults(targetId, 1);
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
