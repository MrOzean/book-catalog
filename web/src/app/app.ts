import { Component, DestroyRef, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';

import { HealthApi } from './core/api/health-api';

type HealthState = 'checking' | 'online' | 'offline';

@Component({
  selector: 'app-root',
  templateUrl: './app.html',
  styleUrl: './app.scss'
})
export class App {
  private readonly healthApi = inject(HealthApi);
  private readonly destroyRef = inject(DestroyRef);

  protected readonly healthState = signal<HealthState>('checking');

  constructor() {
    this.checkHealth();
  }

  protected checkHealth(): void {
    this.healthState.set('checking');
    this.healthApi.check()
      .pipe(takeUntilDestroyed(this.destroyRef))
      .subscribe({
        next: () => this.healthState.set('online'),
        error: () => this.healthState.set('offline')
      });
  }
}
