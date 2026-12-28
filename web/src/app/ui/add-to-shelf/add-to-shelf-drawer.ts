import { ChangeDetectionStrategy, Component, effect, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCheckboxComponent } from 'ng-zorro-antd/checkbox';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzInputModule } from 'ng-zorro-antd/input';

import { ReadingStateService } from '@app/services/reading/reading.service';
import { ShelfDoc, ShelvesStore } from '@app/services/reading/shelves.service';
import { AddToShelfDrawerState } from './add-to-shelf-state';

/** Единственный дровер «Добавить на полку» (монтируется в корне приложения). */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-add-to-shelf-drawer',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzCheckboxComponent,
    NzDrawerModule,
    NzInputModule,
  ],
  templateUrl: './add-to-shelf-drawer.html',
  styleUrl: './add-to-shelf.scss',
})
export class AddToShelfDrawer {
  protected readonly state = inject(AddToShelfDrawerState);
  private readonly store = inject(ShelvesStore);
  private readonly reading = inject(ReadingStateService);

  protected readonly shelves = signal<ShelfDoc[]>([]);
  protected readonly membership = signal<ReadonlySet<string>>(new Set());
  protected readonly busy = signal(false);
  protected newName = '';
  private refreshSeq = 0;

  constructor() {
    effect(() => {
      const open = this.state.open();
      const publicationId = this.state.publicationId();
      const seriesId = this.state.seriesId();
      if (open && (publicationId || seriesId) && this.reading.enabled()) {
        void this.refresh();
      }
    });
  }

  private async refresh(): Promise<void> {
    const seq = ++this.refreshSeq;
    const publicationId = this.state.publicationId();
    const seriesId = this.state.seriesId();
    if (!this.state.open() || (!publicationId && !seriesId)) return;
    const [shelves, membership] = await Promise.all([
      this.store.listShelves(),
      seriesId ? this.store.seriesMembership(seriesId) : this.store.membership(publicationId),
    ]);
    if (
      seq !== this.refreshSeq ||
      !this.state.open() ||
      this.state.publicationId() !== publicationId ||
      this.state.seriesId() !== seriesId
    ) {
      return;
    }
    this.shelves.set(shelves);
    this.membership.set(membership);
  }

  protected closeDrawer(): void {
    this.refreshSeq += 1;
    this.state.close();
  }

  protected async toggle(shelfId: string, member: boolean): Promise<void> {
    if (this.busy()) return;
    const publicationId = this.state.publicationId();
    const seriesId = this.state.seriesId();
    if (!publicationId && !seriesId) return;
    this.busy.set(true);
    try {
      if (seriesId) {
        await this.store.setSeriesMembership(shelfId, seriesId, member);
      } else {
        await this.store.setMembership(shelfId, publicationId, member);
      }
      await this.refresh();
    } finally {
      this.busy.set(false);
    }
  }

  protected async createAndAdd(): Promise<void> {
    const name = this.newName.trim();
    const publicationId = this.state.publicationId();
    const seriesId = this.state.seriesId();
    if (!name || (!publicationId && !seriesId) || this.busy()) return;
    this.busy.set(true);
    try {
      const shelf = await this.store.createShelf(name);
      if (shelf) {
        if (seriesId) {
          await this.store.addSeriesToShelf(shelf.id, seriesId);
        } else {
          await this.store.addToShelf(shelf.id, publicationId);
        }
        this.newName = '';
        await this.refresh();
      }
    } finally {
      this.busy.set(false);
    }
  }
}
