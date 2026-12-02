import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCardComponent } from 'ng-zorro-antd/card';
import { NzInputDirective } from 'ng-zorro-antd/input';
import { NzMessageService } from 'ng-zorro-antd/message';
import { NzTagComponent } from 'ng-zorro-antd/tag';

import { ApiError } from '@app/api/generated/core/ApiError';
import { AuthService } from '@app/api/generated/services/AuthService';
import { AuthStore } from '@app/services/auth/auth-store';
import { Input } from '@app/ui/input/input';

/** Личный профиль: просмотр учётной записи, смена отображаемого имени и пароля. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-profile',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCardComponent,
    NzInputDirective,
    NzTagComponent,
    Input
  ],
  templateUrl: './profile.html',
  styleUrl: './profile.scss'
})
export class ProfilePage {
  private readonly authService = inject(AuthService);
  private readonly authStore = inject(AuthStore);
  private readonly message = inject(NzMessageService);
  private readonly transloco = inject(TranslocoService);

  protected readonly user = this.authStore.user;
  protected readonly isOpenMode = this.authStore.isOpenMode;

  protected displayName = '';
  protected readonly nameSaving = signal(false);
  protected readonly nameError = signal('');

  protected currentPassword = '';
  protected newPassword = '';
  protected confirmPassword = '';
  protected readonly passwordSaving = signal(false);
  protected readonly passwordError = signal('');

  constructor() {
    this.displayName = this.user()?.displayName ?? '';
  }

  protected saveName(): void {
    if (this.nameSaving()) {
      return;
    }
    this.nameSaving.set(true);
    this.nameError.set('');
    this.authService
      .patchApiV1Profile({ request: { displayName: this.displayName.trim() } })
      .subscribe({
        next: (updated) => {
          this.nameSaving.set(false);
          this.authStore.applyUser(updated);
          this.displayName = updated.displayName ?? '';
          this.message.success(this.transloco.translate('profile.nameSaved'));
        },
        error: () => {
          this.nameSaving.set(false);
          this.nameError.set(this.transloco.translate('profile.nameFailed'));
        }
      });
  }

  protected passwordsMatch(): boolean {
    return this.newPassword === this.confirmPassword;
  }

  protected canChangePassword(): boolean {
    return (
      this.currentPassword.length > 0 && this.newPassword.length >= 8 && this.passwordsMatch()
    );
  }

  protected changePassword(): void {
    if (!this.canChangePassword() || this.passwordSaving()) {
      return;
    }
    this.passwordSaving.set(true);
    this.passwordError.set('');
    this.authService
      .postApiV1ProfilePassword({
        request: { currentPassword: this.currentPassword, newPassword: this.newPassword }
      })
      .subscribe({
        next: () => {
          this.passwordSaving.set(false);
          this.currentPassword = '';
          this.newPassword = '';
          this.confirmPassword = '';
          this.message.success(this.transloco.translate('profile.passwordChanged'));
        },
        error: (err: unknown) => {
          this.passwordSaving.set(false);
          this.passwordError.set(this.describePasswordError(err));
        }
      });
  }

  /** Серверные 400 различаем по тексту ошибки и переводим на язык UI. */
  private describePasswordError(err: unknown): string {
    if (err instanceof ApiError) {
      const message = (err.body as { error?: string } | undefined)?.error ?? '';
      if (message.includes('current password')) {
        return this.transloco.translate('profile.errorCurrentPassword');
      }
      if (message.includes('no local password')) {
        return this.transloco.translate('profile.errorNoLocalPassword');
      }
      if (message.includes('at least 8')) {
        return this.transloco.translate('profile.errorWeakPassword');
      }
    }
    return this.transloco.translate('profile.passwordFailed');
  }
}
