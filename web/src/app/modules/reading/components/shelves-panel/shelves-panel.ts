import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, input, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router, RouterLink } from '@angular/router';
import { CdkDragDrop, DragDropModule } from '@angular/cdk/drag-drop';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputModule } from 'ng-zorro-antd/input';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import { ReadingStateService } from '@app/services/reading/reading.service';
import {
  ShelfDoc,
  ShelfItemDoc,
  ShelvesStore,
} from '@app/services/reading/shelves.service';
import { internalReturnTo } from '@app/services/navigation/return-url';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { Confirm } from '@app/ui/confirm/confirm';
import { Cover } from '@app/ui/cover/cover';
import { ReadingSplit } from '../reading-split/reading-split';

interface ShelfRow {
  item: ShelfItemDoc;
  publication: catalog_Publication | null;
}

/** Вкладка «Мои полки»: ручные полки, добавление/удаление книг, порядок. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-shelves-panel',
  imports: [
    FormsModule,
    RouterLink,
    DragDropModule,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzEmptyComponent,
    NzIconDirective,
    NzInputModule,
    NzSpinComponent,
    Confirm,
    Cover,
    ReadingSplit,
  ],
  templateUrl: './shelves-panel.html',
  styleUrl: './shelves-panel.scss',
})
export class ShelvesPanel {
  private readonly store = inject(ShelvesStore);
  private readonly reading = inject(ReadingStateService);
  private readonly auth = inject(AuthStore);
  private readonly sync = inject(SyncGateway);
  private readonly router = inject(Router);

  /** Выбранная полка из URL; пустое/несуществующее значение заменяется первой полкой. */
  readonly shelfId = input<string>('');
  readonly selectionChange = output<{ id: string; replace: boolean }>();
  readonly contentReady = output<void>();

  protected readonly enabled = this.reading.enabled;
  protected readonly shelves = signal<ShelfDoc[]>([]);
  private readonly ready = signal(false);
  protected readonly selectedId = computed(() => {
    const shelves = this.shelves();
    const wanted = this.shelfId();
    if (shelves.some((shelf) => shelf.id === wanted)) {
      return wanted;
    }
    return shelves[0]?.id ?? '';
  });
  protected readonly rows = signal<ShelfRow[]>([]);
  protected readonly loading = signal(true);
  protected newName = '';
  protected editName = '';
  protected readonly editingId = signal('');
  protected readonly selectedItemIds = signal<Set<string>>(new Set());
  protected readonly selectedItemCount = computed(() => this.selectedItemIds().size);
  protected readonly allItemsSelected = computed(() => {
    const rows = this.rows();
    return rows.length > 0 && rows.every((row) => this.selectedItemIds().has(row.item.id));
  });
  protected readonly selectedShelf = computed(
    () => this.shelves().find((shelf) => shelf.id === this.selectedId()) ?? null,
  );

  private appliedSelection: string | null = null;

  constructor() {
    void this.reload();
    // Внешняя смена URL (назад/вперёд, ссылка): подгружаем состав выбранной полки.
    effect(() => {
      if (!this.ready()) {
        return;
      }
      const id = this.selectedId();
      if (id === this.appliedSelection) {
        return;
      }
      this.appliedSelection = id;
      this.editingId.set('');
      this.selectedItemIds.set(new Set());
      void this.loadItems(id);
    });
    // Канонизируем выбор в URL: несуществующая/удалённая полка → первая или пусто.
    effect(() => {
      if (!this.ready()) {
        return;
      }
      const canonical = this.selectedId();
      if (canonical !== this.shelfId()) {
        this.selectionChange.emit({ id: canonical, replace: true });
      }
    });
    const unsubscribeSync = this.sync.onDidApply((event) => {
      if (event.entityType === 'shelf' || event.entityType === 'shelfItem') {
        void this.reload();
      }
    });
    inject(DestroyRef).onDestroy(unsubscribeSync);
  }

  private async reload(): Promise<void> {
    if (!this.enabled()) {
      this.loading.set(false);
      return;
    }
    const shelves = await this.store.listShelves();
    this.shelves.set(shelves);
    this.ready.set(true);
    const selected = this.selectedId();
    this.appliedSelection = selected;
    await this.loadItems(selected);
    this.loading.set(false);
  }

  protected selectShelf(id: string): void {
    this.editingId.set('');
    this.selectedItemIds.set(new Set());
    this.selectionChange.emit({ id, replace: false });
  }

  private async loadItems(shelfId = this.selectedId()): Promise<void> {
    if (!shelfId) {
      this.rows.set([]);
      this.selectedItemIds.set(new Set());
      this.contentReady.emit();
      return;
    }
    const items = await this.store.listItems(shelfId);
    const publications = await this.store.hydratePublications(
      items.map((item) => item.publicationId),
    );
    if (this.selectedId() !== shelfId) {
      return;
    }
    this.rows.set(
      items.map((item) => ({
        item,
        publication: publications.get(item.publicationId) ?? null,
      })),
    );
    const existing = new Set(items.map((item) => item.id));
    this.selectedItemIds.update((set) => {
      const kept = new Set([...set].filter((id) => existing.has(id)));
      return kept.size === set.size ? set : kept;
    });
    this.contentReady.emit();
  }

  protected async createShelf(): Promise<void> {
    const name = this.newName.trim();
    if (!name) return;
    const created = await this.store.createShelf(name);
    this.newName = '';
    if (created) {
      await this.reload();
      this.selectionChange.emit({ id: created.id, replace: false });
    }
  }

  protected startRename(shelf: ShelfDoc): void {
    this.editingId.set(shelf.id);
    this.editName = shelf.name;
  }

  protected async saveRename(): Promise<void> {
    const id = this.editingId();
    const name = this.editName.trim();
    if (id && name) {
      await this.store.updateShelf(id, { name });
    }
    this.editingId.set('');
    await this.reload();
  }

  protected async deleteShelf(shelf: ShelfDoc): Promise<void> {
    await this.store.deleteShelf(shelf.id);
    await this.reload();
  }

  protected isItemSelected(id: string): boolean {
    return this.selectedItemIds().has(id);
  }

  protected toggleItemSelected(id: string, checked: boolean): void {
    this.selectedItemIds.update((set) => {
      const next = new Set(set);
      if (checked) {
        next.add(id);
      } else {
        next.delete(id);
      }
      return next;
    });
  }

  protected toggleAllItems(checked: boolean): void {
    this.selectedItemIds.set(checked ? new Set(this.rows().map((row) => row.item.id)) : new Set());
  }

  protected async removeItem(row: ShelfRow): Promise<void> {
    await this.store.removeFromShelf(row.item.id);
    this.selectedItemIds.update((set) => {
      if (!set.has(row.item.id)) return set;
      const next = new Set(set);
      next.delete(row.item.id);
      return next;
    });
    await this.loadItems(this.selectedId());
  }

  protected async removeSelectedItems(): Promise<void> {
    const ids = [...this.selectedItemIds()];
    if (!ids.length) {
      return;
    }
    for (const id of ids) {
      await this.store.removeFromShelf(id);
    }
    this.selectedItemIds.set(new Set());
    await this.loadItems(this.selectedId());
  }

  protected async move(index: number, delta: number): Promise<void> {
    const target = index + delta;
    const rows = this.rows();
    if (target < 0 || target >= rows.length) return;
    const ids = rows.map((row) => row.item.id);
    [ids[index], ids[target]] = [ids[target], ids[index]];
    await this.store.reorderShelf(this.selectedId(), ids);
    await this.loadItems(this.selectedId());
  }

  protected async drop(event: CdkDragDrop<ShelfRow[]>): Promise<void> {
    if (event.previousIndex === event.currentIndex) return;
    const rows = [...this.rows()];
    const [moved] = rows.splice(event.previousIndex, 1);
    rows.splice(event.currentIndex, 0, moved);
    // Оптимистично показываем новый порядок, затем сохраняем позиции в полке.
    this.rows.set(rows);
    await this.store.reorderShelf(this.selectedId(), rows.map((row) => row.item.id));
    await this.loadItems(this.selectedId());
  }

  /** Источник перехода для кнопки «Назад» в карточке публикации. */
  protected returnQueryParams(): Record<string, string> {
    const returnTo = internalReturnTo(this.router.url);
    return returnTo ? { returnTo } : {};
  }

  protected authorsLine(publication: catalog_Publication): string {
    return (publication.authors ?? []).map((author) => author.name).filter(Boolean).join(', ');
  }

  protected userId(): string {
    return this.auth.user()?.id ?? '';
  }
}
