import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { CdkDragDrop, DragDropModule } from '@angular/cdk/drag-drop';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputModule } from 'ng-zorro-antd/input';
import { NzModalModule } from 'ng-zorro-antd/modal';
import { NzSpinComponent } from 'ng-zorro-antd/spin';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import { ReadingStateService } from '@app/services/reading/reading.service';
import {
  ShelfDoc,
  ShelfItemDoc,
  ShelvesStore,
} from '@app/services/reading/shelves.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { Cover } from '@app/ui/cover/cover';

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
    NzEmptyComponent,
    NzIconDirective,
    NzInputModule,
    NzModalModule,
    NzSpinComponent,
    Cover,
  ],
  templateUrl: './shelves-panel.html',
  styleUrl: './shelves-panel.scss',
})
export class ShelvesPanel {
  private readonly store = inject(ShelvesStore);
  private readonly reading = inject(ReadingStateService);
  private readonly auth = inject(AuthStore);
  private readonly sync = inject(SyncGateway);

  protected readonly enabled = this.reading.enabled;
  protected readonly shelves = signal<ShelfDoc[]>([]);
  protected readonly selectedId = signal('');
  protected readonly rows = signal<ShelfRow[]>([]);
  protected readonly loading = signal(true);
  protected newName = '';
  protected editName = '';
  protected readonly editingId = signal('');
  protected readonly deleteTarget = signal<ShelfDoc | null>(null);
  protected readonly selectedShelf = computed(
    () => this.shelves().find((shelf) => shelf.id === this.selectedId()) ?? null,
  );

  constructor() {
    void this.reload();
    this.sync.onDidApply((event) => {
      if (event.entityType === 'shelf' || event.entityType === 'shelfItem') {
        void this.reload();
      }
    });
  }

  private async reload(): Promise<void> {
    if (!this.enabled()) {
      this.loading.set(false);
      return;
    }
    const shelves = await this.store.listShelves();
    this.shelves.set(shelves);
    let selected = this.selectedId();
    if (!shelves.some((shelf) => shelf.id === selected)) {
      selected = shelves[0]?.id ?? '';
      this.selectedId.set(selected);
    }
    await this.loadItems();
    this.loading.set(false);
  }

  protected async selectShelf(id: string): Promise<void> {
    this.selectedId.set(id);
    this.editingId.set('');
    await this.loadItems();
  }

  private async loadItems(): Promise<void> {
    const shelfId = this.selectedId();
    if (!shelfId) {
      this.rows.set([]);
      return;
    }
    const items = await this.store.listItems(shelfId);
    const publications = await this.store.hydratePublications(
      items.map((item) => item.publicationId),
    );
    this.rows.set(
      items.map((item) => ({
        item,
        publication: publications.get(item.publicationId) ?? null,
      })),
    );
  }

  protected async createShelf(): Promise<void> {
    const name = this.newName.trim();
    if (!name) return;
    const created = await this.store.createShelf(name);
    this.newName = '';
    if (created) {
      this.selectedId.set(created.id);
      await this.reload();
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

  protected askDeleteShelf(shelf: ShelfDoc): void {
    this.deleteTarget.set(shelf);
  }

  protected cancelDeleteShelf(): void {
    this.deleteTarget.set(null);
  }

  protected async confirmDeleteShelf(): Promise<void> {
    const shelf = this.deleteTarget();
    this.deleteTarget.set(null);
    if (!shelf) return;
    await this.store.deleteShelf(shelf.id);
    if (this.selectedId() === shelf.id) {
      this.selectedId.set('');
    }
    await this.reload();
  }

  protected async removeItem(row: ShelfRow): Promise<void> {
    await this.store.removeFromShelf(row.item.id);
    await this.loadItems();
  }

  protected async move(index: number, delta: number): Promise<void> {
    const target = index + delta;
    const rows = this.rows();
    if (target < 0 || target >= rows.length) return;
    const ids = rows.map((row) => row.item.id);
    [ids[index], ids[target]] = [ids[target], ids[index]];
    await this.store.reorderShelf(this.selectedId(), ids);
    await this.loadItems();
  }

  protected async drop(event: CdkDragDrop<ShelfRow[]>): Promise<void> {
    if (event.previousIndex === event.currentIndex) return;
    const rows = [...this.rows()];
    const [moved] = rows.splice(event.previousIndex, 1);
    rows.splice(event.currentIndex, 0, moved);
    // Оптимистично показываем новый порядок, затем сохраняем позиции в полке.
    this.rows.set(rows);
    await this.store.reorderShelf(this.selectedId(), rows.map((row) => row.item.id));
    await this.loadItems();
  }

  protected authorsLine(publication: catalog_Publication): string {
    return (publication.authors ?? []).map((author) => author.name).filter(Boolean).join(', ');
  }

  protected userId(): string {
    return this.auth.user()?.id ?? '';
  }
}
