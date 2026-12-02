import { Injectable, computed, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { AuthService } from '@app/api/generated/services/AuthService';
import type { users_User } from '@app/api/generated/models/users_User';

export type AuthState = 'unknown' | 'guest' | 'authenticated';

/** Синтетический пользователь open mode: сессии нет, logout для него бессмысленен. */
export const OPEN_MODE_USER_ID = '00000000-0000-0000-0000-000000000000';

@Injectable({ providedIn: 'root' })
export class AuthStore {
  private readonly authService = inject(AuthService);

  private readonly userSignal = signal<users_User | null>(null);

  readonly user = this.userSignal.asReadonly();
  readonly state = signal<AuthState>('unknown');
  readonly isAdmin = computed(() => this.userSignal()?.role === 'admin');
  readonly isOpenMode = computed(() => this.userSignal()?.id === OPEN_MODE_USER_ID);

  /** Загружает текущего пользователя; 401 переводит store в состояние guest. */
  async load(): Promise<users_User | null> {
    try {
      const user = await firstValueFrom(this.authService.getApiV1AuthMe());
      this.userSignal.set(user);
      this.state.set('authenticated');
    } catch {
      this.userSignal.set(null);
      this.state.set('guest');
    }
    return this.userSignal();
  }

  /** Гарантирует, что состояние известно: при первом вызове выполняет load(). */
  async ensureLoaded(): Promise<users_User | null> {
    if (this.state() === 'unknown') {
      await this.load();
    }
    return this.userSignal();
  }

  async login(login: string, password: string): Promise<void> {
    await firstValueFrom(
      this.authService.postApiV1AuthLogin({ request: { login, password } })
    );
    await this.load();
  }

  async logout(): Promise<void> {
    try {
      await firstValueFrom(this.authService.postApiV1AuthLogout());
    } catch {
      // Сессия могла уже истечь — локальное состояние очищаем в любом случае.
    }
    this.markGuest();
  }

  /** Обновляет пользователя в store после редактирования профиля. */
  applyUser(user: users_User): void {
    this.userSignal.set(user);
  }

  markGuest(): void {
    this.userSignal.set(null);
    this.state.set('guest');
  }
}
