import { Injectable, signal } from '@angular/core';

/**
 * Общий реактивный статус сети: страницы не отправляют заведомо обречённые
 * API-запросы при offline и показывают офлайн-заглушки вместо ошибок.
 */
@Injectable({ providedIn: 'root' })
export class NetworkStatus {
  readonly online = signal(typeof navigator === 'undefined' ? true : navigator.onLine);

  constructor() {
    if (typeof window !== 'undefined') {
      window.addEventListener('online', () => this.online.set(true));
      window.addEventListener('offline', () => this.online.set(false));
    }
  }
}
