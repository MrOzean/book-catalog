import { Injectable, signal } from '@angular/core';

/** Общее состояние единственного дровера «Добавить на полку». */
@Injectable({ providedIn: 'root' })
export class AddToShelfDrawerState {
  readonly open = signal(false);
  readonly publicationId = signal('');
  readonly seriesId = signal('');

  openFor(publicationId: string): void {
    this.publicationId.set(publicationId);
    this.seriesId.set('');
    this.open.set(true);
  }

  openForSeries(seriesId: string): void {
    this.seriesId.set(seriesId);
    this.publicationId.set('');
    this.open.set(true);
  }

  close(): void {
    this.open.set(false);
  }
}
