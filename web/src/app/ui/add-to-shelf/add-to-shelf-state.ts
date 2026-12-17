import { Injectable, signal } from '@angular/core';

/** Общее состояние единственного дровера «Добавить на полку». */
@Injectable({ providedIn: 'root' })
export class AddToShelfDrawerState {
  readonly open = signal(false);
  readonly publicationId = signal('');

  openFor(publicationId: string): void {
    this.publicationId.set(publicationId);
    this.open.set(true);
  }

  close(): void {
    this.open.set(false);
  }
}
