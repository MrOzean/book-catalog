import { ChangeDetectionStrategy, Component, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzCardComponent } from 'ng-zorro-antd/card';
import { NzInputDirective } from 'ng-zorro-antd/input';

import { ApiError } from '@app/api/generated/core/ApiError';
import { AuthService } from '@app/api/generated/services/AuthService';
import { AuthStore } from '@app/services/auth/auth-store';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { Input } from '@app/ui/input/input';
import { PasswordInput } from '@app/ui/password-input/password-input';

type LoginError =
  | 'login.errorCredentials'
  | 'login.errorRateLimit'
  | 'login.errorOidc'
  | 'login.errorOidcLoginTaken'
  | 'login.errorGeneric';

@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-login',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzCardComponent,
    NzInputDirective,
    Input,
    PasswordInput
  ],
  templateUrl: './login.html',
  styleUrl: './login.scss'
})
export class LoginPage {
  private readonly authStore = inject(AuthStore);
  private readonly authService = inject(AuthService);
  private readonly sync = inject(SyncGateway);
  private readonly router = inject(Router);
  private readonly route = inject(ActivatedRoute);

  protected login = '';
  protected password = '';

  protected readonly submitting = signal(false);
  protected readonly errorKey = signal<LoginError | ''>('');
  /** Кнопку OIDC показываем, только когда провайдер настроен на сервере. */
  protected readonly oidcEnabled = signal(false);

  constructor() {
    // Уже аутентифицирован (включая open mode) — на странице входа делать
    // нечего, уводим на returnUrl. Иначе из open mode после logout некуда
    // деться: форма входа бесполезна, а уйти можно только правкой URL.
    void this.authStore.ensureLoaded().then((user) => {
      if (user) {
        void this.router.navigateByUrl(this.returnUrl());
      }
    });
    // OIDC callback при ошибке возвращает браузер сюда с ?error=oidc.
    const oidcError = this.route.snapshot.queryParamMap.get('error');
    if (oidcError === 'oidc') {
      this.errorKey.set('login.errorOidc');
    } else if (oidcError === 'oidc_login_taken') {
      // Логин из OIDC-claims занят существующей учёткой: вход через OIDC
      // не создаёт дубликат, пользователь привязывает OIDC в профиле.
      this.errorKey.set('login.errorOidcLoginTaken');
    }
    this.authService.getApiV1AuthMethods().subscribe({
      next: (methods) => this.oidcEnabled.set(methods.oidc === true),
      error: () => {
        // Не узнали — оставляем кнопку скрытой: password-вход работает всегда.
      }
    });
  }

  protected async submit(): Promise<void> {
    if (this.submitting()) {
      return;
    }
    this.submitting.set(true);
    this.errorKey.set('');
    try {
      await this.authStore.login(this.login.trim(), this.password);
      // После logout→login без перезагрузки страницы заново запускаем
      // push→pull и страховочный poll (SSE — только ускоритель).
      void this.sync.start();
      await this.router.navigateByUrl(this.returnUrl());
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

  /** returnUrl из query только для внутренних путей, иначе — на главную. */
  private returnUrl(): string {
    const returnUrl = this.route.snapshot.queryParamMap.get('returnUrl') ?? '/';
    return returnUrl.startsWith('/') ? returnUrl : '/';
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
