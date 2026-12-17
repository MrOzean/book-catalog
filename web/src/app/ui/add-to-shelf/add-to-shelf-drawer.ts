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

  constructor() {
    effect(() => {
      const open = this.state.open();
      const publicationId = this.state.publicationId();
      if (open && publicationId && this.reading.enabled()) {
        void this.refresh(publicationId);
      }
    });
  }

  private async refresh(publicationId: string): Promise<void> {
    const [shelves, membership] = await Promise.all([
      this.store.listShelves(),
      this.store.membership(publicationId),
    ]);
    if (this.state.publicationId() !== publicationId) return;
    this.shelves.set(shelves);
    this.membership.set(membership);
  }

  protected closeDrawer(): void {
    this.state.close();
  }

  protected async toggle(shelfId: string, member: boolean): Promise<void> {
    if (this.busy()) return;
    const publicationId = this.state.publicationId();
    if (!publicationId) return;
    this.busy.set(true);
    await this.store.setMembership(shelfId, publicationId, member);
    await this.refresh(publicationId);
    this.busy.set(false);
  }

  protected async createAndAdd(): Promise<void> {
    const name = this.newName.trim();
    const publicationId = this.state.publicationId();
    if (!name || !publicationId || this.busy()) return;
    this.busy.set(true);
    const shelf = await this.store.createShelf(name);
    if (shelf) {
      await this.store.addToShelf(shelf.id, publicationId);
      this.newName = '';
      await this.refresh(publicationId);
    }
    this.busy.set(false);
  }
}
