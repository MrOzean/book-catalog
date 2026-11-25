import { Injectable, signal } from '@angular/core';

export type Density = 'comfortable' | 'compact';

export const DENSITY_STORAGE_KEY = 'bookcatalog.density';

/** localStorage может отсутствовать (тесты) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

export function detectDensity(): Density {
  return storage()?.getItem(DENSITY_STORAGE_KEY) === 'compact' ? 'compact' : 'comfortable';
}

/**
 * Глобальная плотность таблиц. Выставляет data-density на <html>, значения
 * отступов живут в токенах styles.scss. Позже настройка переедет в профиль
 * пользователя на сервере без смены API сервиса.
 */
@Injectable({ providedIn: 'root' })
export class DensityService {
  readonly current = signal<Density>(detectDensity());

  constructor() {
    this.apply(this.current());
  }

  set(density: Density): void {
    storage()?.setItem(DENSITY_STORAGE_KEY, density);
    this.current.set(density);
    this.apply(density);
  }

  toggle(): void {
    this.set(this.current() === 'compact' ? 'comfortable' : 'compact');
  }

  private apply(density: Density): void {
    if (typeof document !== 'undefined') {
      document.documentElement.dataset['density'] = density;
    }
  }
}
