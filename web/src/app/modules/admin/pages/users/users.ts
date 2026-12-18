import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal, untracked } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';
import { NzTagComponent } from 'ng-zorro-antd/tag';
import { NzTooltipDirective } from 'ng-zorro-antd/tooltip';

import { ApiError } from '@app/api/generated/core/ApiError';
import type { users_Identity } from '@app/api/generated/models/users_Identity';
import type { users_Role } from '@app/api/generated/models/users_Role';
import type { users_User } from '@app/api/generated/models/users_User';
import { AuthService } from '@app/api/generated/services/AuthService';
import { AuthStore } from '@app/services/auth/auth-store';
import { BcDatePipe } from '@app/services/i18n/date.pipe';
import { NetworkStatus } from '@app/services/network-status.service';
import { ViewStateService } from '@app/services/navigation/view-state.service';
import { ScrollViewStateLocator } from '@app/services/navigation/view-state-locator';
import { Confirm } from '@app/ui/confirm/confirm';
import { DataTable } from '@app/ui/data-table/data-table';
import { Input } from '@app/ui/input/input';
import { PasswordInput } from '@app/ui/password-input/password-input';
import { Select } from '@app/ui/select/select';

interface CreateUserForm {
  login: string;
  password: string;
  displayName: string;
  role: users_Role;
}

const EMPTY_CREATE_FORM: CreateUserForm = { login: '', password: '', displayName: '', role: 'reader' };

/** Управление пользователями: список, создание, смена пароля и роли, удаление. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-admin-users',
  imports: [
    BcDatePipe,
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzDrawerModule,
    NzIconDirective,
    NzInputDirective,
    NzOptionComponent,
    NzSelectComponent,
    NzTagComponent,
    NzTooltipDirective,
    Confirm,
    DataTable,
    Input,
    PasswordInput,
    Select
  ],
  templateUrl: './users.html',
  styleUrl: './users.scss'
})
export class AdminUsersPage {
  private readonly authService = inject(AuthService);
  private readonly authStore = inject(AuthStore);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);
  private readonly network = inject(NetworkStatus);
  private readonly viewState = inject(ViewStateService);

  protected readonly online = this.network.online;
  private readonly scrollLocator: ScrollViewStateLocator;

  protected readonly users = signal<users_User[]>([]);
  protected readonly loading = signal(true);
  protected readonly error = signal(false);
  protected readonly byId = (user: users_User) => user.id;

  protected readonly roles: users_Role[] = ['reader', 'admin'];

  /** ID текущего админа: свои роль/удаление в UI блокируем (backend тоже защищает). */
  protected readonly currentUserId = computed(() => this.authStore.user()?.id ?? '');

  protected readonly createOpen = signal(false);
  protected readonly creating = signal(false);
  protected readonly createError = signal('');
  protected createForm: CreateUserForm = { ...EMPTY_CREATE_FORM };

  /** Пользователь, которому меняем пароль; null — дровер закрыт. */
  protected readonly passwordUser = signal<users_User | null>(null);
  protected readonly passwordSaving = signal(false);
  protected readonly passwordError = signal('');
  protected newPassword = '';

  /** Пользователь, чьи OIDC-привязки редактируем; null — дровер закрыт. */
  protected readonly identitiesUser = signal<users_User | null>(null);
  protected readonly identityBusy = signal(false);
  /** Целевой пользователь для переноса привязки (relink). */
  protected relinkTargetId = '';

  /** Занятые действия по строкам, чтобы не было повторных кликов. */
  protected readonly busyIds = signal<ReadonlySet<string>>(new Set());

  constructor() {
    this.scrollLocator = new ScrollViewStateLocator(this.viewState, 'admin.users');
    const cleanupScroll = this.scrollLocator.track();
    inject(DestroyRef).onDestroy(() => {
      cleanupScroll();
      this.scrollLocator.cancelScrollRestore();
    });
    // Загружаем при старте и при возврате сети; без сети бэк не дёргаем.
    effect(() => {
      if (this.online()) {
        untracked(() => this.load());
      } else {
        this.loading.set(false);
      }
    });
  }

  protected load(): void {
    if (!this.online()) {
      this.loading.set(false);
      return;
    }
    this.loading.set(true);
    this.error.set(false);
    this.authService.getApiV1Users().subscribe({
      next: (response) => {
        this.users.set(response['items'] ?? []);
        this.loading.set(false);
        this.scrollLocator.finishScrollRestore();
      },
      error: () => {
        this.error.set(true);
        this.loading.set(false);
        this.scrollLocator.finishScrollRestore();
      }
    });
  }

  protected openCreate(): void {
    if (!this.online()) {
      return;
    }
    this.createForm = { ...EMPTY_CREATE_FORM };
    this.createError.set('');
    this.createOpen.set(true);
  }

  protected closeCreate(): void {
    if (!this.creating()) {
      this.createOpen.set(false);
    }
  }

  protected canCreate(): boolean {
    return this.online() && this.createForm.login.trim().length > 0 && this.createForm.password.length >= 8;
  }

  protected create(): void {
    if (!this.canCreate() || this.creating()) {
      return;
    }
    this.creating.set(true);
    this.createError.set('');
    this.authService
      .postApiV1Users({
        request: {
          login: this.createForm.login.trim(),
          password: this.createForm.password,
          displayName: this.createForm.displayName.trim() || undefined,
          role: this.createForm.role
        }
      })
      .subscribe({
        next: () => {
          this.creating.set(false);
          this.createOpen.set(false);
          this.message.success(this.transloco.translate('admin.users.created'));
          this.load();
        },
        error: (err: unknown) => {
          this.creating.set(false);
          this.createError.set(describeError(err, this.transloco.translate('admin.users.createFailed')));
        }
      });
  }

  protected changeRole(user: users_User, role: users_Role): void {
    const id = user.id;
    if (!id || !this.online() || user.role === role || this.busyIds().has(id)) {
      return;
    }
    this.markBusy(id, true);
    this.authService.postApiV1UsersRole({ request: { userId: id, role } }).subscribe({
      next: () => {
        this.markBusy(id, false);
        this.users.update((list) => list.map((item) => (item.id === id ? { ...item, role } : item)));
        this.message.success(this.transloco.translate('admin.users.roleChanged'));
      },
      error: () => {
        this.markBusy(id, false);
        this.message.error(this.transloco.translate('admin.users.roleFailed'));
        // Возвращаем прежнее значение селекта перезагрузкой списка.
        this.load();
      }
    });
  }

  protected openPassword(user: users_User): void {
    if (!this.online()) {
      return;
    }
    this.newPassword = '';
    this.passwordError.set('');
    this.passwordUser.set(user);
  }

  protected closePassword(): void {
    if (!this.passwordSaving()) {
      this.passwordUser.set(null);
    }
  }

  protected savePassword(): void {
    const user = this.passwordUser();
    if (!user?.id || !this.online() || this.newPassword.length < 8 || this.passwordSaving()) {
      return;
    }
    this.passwordSaving.set(true);
    this.passwordError.set('');
    this.authService
      .postApiV1UsersPassword({ request: { userId: user.id, password: this.newPassword } })
      .subscribe({
        next: () => {
          this.passwordSaving.set(false);
          this.passwordUser.set(null);
          this.message.success(this.transloco.translate('admin.users.passwordChanged'));
        },
        error: (err: unknown) => {
          this.passwordSaving.set(false);
          this.passwordError.set(describeError(err, this.transloco.translate('admin.users.passwordFailed')));
        }
      });
  }

  /** Имя провайдера для тега — hostname issuer'а. */
  protected issuerName(issuer: string): string {
    try {
      return new URL(issuer).hostname || issuer;
    } catch {
      return issuer;
    }
  }

  /** Пользователи, которым можно перенести привязку (кроме владельца). */
  protected relinkTargets(owner: users_User): users_User[] {
    return this.users().filter((item) => item.id && item.id !== owner.id);
  }

  protected openIdentities(user: users_User): void {
    if (!this.online()) {
      return;
    }
    this.relinkTargetId = '';
    this.identitiesUser.set(user);
  }

  protected closeIdentities(): void {
    if (!this.identityBusy()) {
      this.identitiesUser.set(null);
    }
  }

  /** Переносит привязку к выбранному пользователю (сценарий «провайдер заменён»). */
  protected relink(identity: users_Identity): void {
    const owner = this.identitiesUser();
    if (!this.online() || !owner?.id || !this.relinkTargetId || !identity.issuer || !identity.subject || this.identityBusy()) {
      return;
    }
    this.identityBusy.set(true);
    this.authService
      .postApiV1UsersOidcRelink({
        request: { userId: this.relinkTargetId, issuer: identity.issuer, subject: identity.subject }
      })
      .subscribe({
        next: () => {
          this.identityBusy.set(false);
          this.message.success(this.transloco.translate('admin.users.oidcRelinked'));
          this.closeIdentitiesForce();
          this.load();
        },
        error: (err: unknown) => {
          this.identityBusy.set(false);
          this.message.error(describeError(err, this.transloco.translate('admin.users.oidcFailed')));
        }
      });
  }

  protected unlinkIdentity(identity: users_Identity): void {
    const owner = this.identitiesUser();
    if (!this.online() || !owner?.id || !identity.issuer || !identity.subject || this.identityBusy()) {
      return;
    }
    this.identityBusy.set(true);
    this.authService
      .postApiV1UsersOidcUnlink({
        request: { userId: owner.id, issuer: identity.issuer, subject: identity.subject }
      })
      .subscribe({
        next: () => {
          this.identityBusy.set(false);
          this.message.success(this.transloco.translate('admin.users.oidcUnlinked'));
          // Обновляем и список, и открытый дровер.
          this.load();
          this.identitiesUser.update((current) =>
            current
              ? {
                  ...current,
                  identities: (current.identities ?? []).filter(
                    (item) => !(item.issuer === identity.issuer && item.subject === identity.subject)
                  )
                }
              : current
          );
        },
        error: (err: unknown) => {
          this.identityBusy.set(false);
          this.message.error(describeError(err, this.transloco.translate('admin.users.oidcFailed')));
        }
      });
  }

  private closeIdentitiesForce(): void {
    this.identitiesUser.set(null);
  }

  protected remove(user: users_User): void {
    const id = user.id;
    if (!id || !this.online() || this.busyIds().has(id)) {
      return;
    }
    this.markBusy(id, true);
    this.authService.postApiV1UsersDelete({ request: { userId: id } }).subscribe({
      next: () => {
        this.markBusy(id, false);
        this.message.success(this.transloco.translate('admin.users.deleted'));
        this.users.update((list) => list.filter((item) => item.id !== id));
      },
      error: (err: unknown) => {
        this.markBusy(id, false);
        const key =
          err instanceof ApiError && err.status === 409
            ? 'admin.users.deleteLastAdmin'
            : 'admin.users.deleteFailed';
        this.message.error(this.transloco.translate(key));
      }
    });
  }

  private markBusy(id: string, busy: boolean): void {
    this.busyIds.update((set) => {
      const next = new Set(set);
      if (busy) {
        next.add(id);
      } else {
        next.delete(id);
      }
      return next;
    });
  }
}

/** Достаёт серверное сообщение об ошибке, иначе — локализованный fallback. */
function describeError(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    const body = err.body as { error?: string } | undefined;
    if (body?.error) {
      return body.error;
    }
  }
  return fallback;
}
