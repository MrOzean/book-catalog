import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCardComponent } from 'ng-zorro-antd/card';
import { NzFormControlComponent, NzFormItemComponent } from 'ng-zorro-antd/form';
import { NzInputDirective } from 'ng-zorro-antd/input';

import { ApiError } from '@app/api/generated/core/ApiError';
import { AuthStore } from '@app/services/auth/auth-store';

type LoginError = 'login.errorCredentials' | 'login.errorRateLimit' | 'login.errorGeneric';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-login',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCardComponent,
    NzFormItemComponent,
    NzFormControlComponent,
    NzInputDirective
  ],
  templateUrl: './login.html',
  styleUrl: './login.scss'
})
export class LoginPage {
  private readonly authStore = inject(AuthStore);
  private readonly router = inject(Router);
  private readonly route = inject(ActivatedRoute);

  protected login = '';
  protected password = '';

  protected readonly submitting = signal(false);
  protected readonly errorKey = signal<LoginError | ''>('');

  protected async submit(): Promise<void> {
    if (this.submitting()) {
      return;
    }
    this.submitting.set(true);
    this.errorKey.set('');
    try {
      await this.authStore.login(this.login.trim(), this.password);
      const returnUrl = this.route.snapshot.queryParamMap.get('returnUrl') ?? '/';
      await this.router.navigateByUrl(returnUrl.startsWith('/') ? returnUrl : '/');
    } catch (error) {
      this.errorKey.set(describeLoginError(error));
    } finally {
      this.submitting.set(false);
    }
  }

  protected oidcLogin(): void {
    // OIDC — серверный редирект-флоу, поэтому уходим полной навигацией.
    window.location.href = '/api/v1/auth/oidc/login';
  }
}

function describeLoginError(error: unknown): LoginError {
  if (error instanceof ApiError) {
    if (error.status === 401) {
      return 'login.errorCredentials';
    }
    if (error.status === 429) {
      return 'login.errorRateLimit';
    }
  }
  return 'login.errorGeneric';
}
