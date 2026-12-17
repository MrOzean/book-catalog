import { Injectable, inject } from '@angular/core';
import { NavigationEnd, Router } from '@angular/router';
import { filter } from 'rxjs';

/**
 * Помнит предыдущий внутренний URL текущей вкладки. Нужен кнопкам «Назад»
 * на страницах-карточках: history.back() уместен, только если предыдущая
 * запись истории действительно совпадает с вычисленной целью возврата.
 */
@Injectable({ providedIn: 'root' })
export class NavigationHistoryService {
  private readonly router = inject(Router);
  private currentUrl = '';
  private previousUrl: string | null = null;

  constructor() {
    // Если начальная навигация уже завершилась до создания shell — берём её URL
    // как текущий, но не считаем предыдущей записью истории.
    if (this.router.navigated) {
      this.currentUrl = this.router.url || '/';
    }
    this.router.events
      .pipe(filter((event): event is NavigationEnd => event instanceof NavigationEnd))
      .subscribe((event) => {
        const next = event.urlAfterRedirects || '/';
        if (!this.currentUrl) {
          this.currentUrl = next;
          return;
        }
        if (next === this.currentUrl) {
          return;
        }
        this.previousUrl = this.currentUrl;
        this.currentUrl = next;
      });
  }

  /** Совпадает ли предыдущая запись истории с целевым внутренним URL. */
  matchesPrevious(target: string): boolean {
    if (!this.previousUrl) {
      return false;
    }
    return this.normalize(this.previousUrl) === this.normalize(target);
  }

  private normalize(url: string): string {
    try {
      return this.router.serializeUrl(this.router.parseUrl(url));
    } catch {
      return url;
    }
  }
}
