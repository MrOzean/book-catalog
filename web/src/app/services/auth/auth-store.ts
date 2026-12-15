import { HttpErrorResponse } from '@angular/common/http';
import { Injectable, computed, inject, signal } from '@angular/core';
import { firstValueFrom } from 'rxjs';

import { ApiError } from '@app/api/generated/core/ApiError';
import { AuthService } from '@app/api/generated/services/AuthService';
import type { users_User } from '@app/api/generated/models/users_User';

export type AuthState = 'unknown' | 'guest' | 'authenticated';

/** Синтетический пользователь open mode: сессии нет, logout для него бессмысленен. */
export const OPEN_MODE_USER_ID = '00000000-0000-0000-0000-000000000000';

/** Кэш последнего профиля для входа в офлайн-режим PWA (M3). */
const LAST_USER_KEY = 'bookcatalog.lastUser';

function readSavedUser(): users_User | null {
  try {
    const raw = globalThis.localStorage?.getItem(LAST_USER_KEY);
    if (!raw) {
      return null;
    }
    const parsed = JSON.parse(raw) as Partial<users_User>;
    return parsed && typeof parsed.id === 'string' && typeof parsed.login === 'string'
      ? (parsed as users_User)
      : null;
  } catch {
    return null;
  }
}

/**
 * HTTP-статус ошибки: сгенерированный клиент заворачивает ответы сервера в ApiError,
 * а сетевые сбои (status 0) пробрасывает как HttpErrorResponse.
 */
function errorStatus(err: unknown): number | undefined {
  if (err instanceof ApiError) {
    return err.status;
  }
  if (err instanceof HttpErrorResponse) {
    return err.status;
  }
  return undefined;
}

function writeSavedUser(user: users_User | null): void {
  try {
    if (user) {
      globalThis.localStorage?.setItem(LAST_USER_KEY, JSON.stringify(user));
    } else {
      globalThis.localStorage?.removeItem(LAST_USER_KEY);
    }
  } catch {
    // localStorage недоступен — офлайн-восстановление просто не сработает.
  }
}

@Injectable({ providedIn: 'root' })
export class AuthStore {
  private readonly authService = inject(AuthService);

  private readonly userSignal = signal<users_User | null>(null);

  readonly user = this.userSignal.asReadonly();
  readonly state = signal<AuthState>('unknown');
  readonly isAdmin = computed(() => this.userSignal()?.role === 'admin');
  readonly isOpenMode = computed(() => this.userSignal()?.id === OPEN_MODE_USER_ID);

  /**
   * Загружает текущего пользователя. 401 — выход в guest. Сетевая ошибка
   * (сервер недоступен / нет сети в PWA) — восстанавливает последний профиль,
   * чтобы authGuard пускал к уже скачанным на устройство книгам без сети.
   */
  async load(): Promise<users_User | null> {
    try {
      const user = await firstValueFrom(this.authService.getApiV1AuthMe());
      this.userSignal.set(user);
      this.state.set('authenticated');
      writeSavedUser(user);
    } catch (err) {
      const unauthorized = errorStatus(err) === 401;
      const saved = unauthorized ? null : readSavedUser();
      if (saved) {
        this.userSignal.set(saved);
        this.state.set('authenticated');
      } else {
        this.userSignal.set(null);
        this.state.set('guest');
        if (unauthorized) {
          writeSavedUser(null);
        }
      }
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
    writeSavedUser(null);
    this.userSignal.set(null);
    this.state.set('guest');
  }
}
