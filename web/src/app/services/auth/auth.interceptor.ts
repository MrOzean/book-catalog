import { HttpErrorResponse, HttpInterceptorFn } from '@angular/common/http';
import { inject } from '@angular/core';
import { Router } from '@angular/router';
import { catchError, throwError } from 'rxjs';

import { AuthStore } from './auth-store';

// Эти endpoint'ы отвечают 401 в штатных сценариях (неверный пароль,
// неавторизованный /me) и не должны вызывать глобальный редирект.
const SILENT_401_URLS = ['/api/v1/auth/login', '/api/v1/auth/me', '/api/v1/auth/oidc'];

/** На внезапный 401 (истёкшая сессия) очищает store и ведёт на страницу входа. */
export const authInterceptor: HttpInterceptorFn = (req, next) => {
  const authStore = inject(AuthStore);
  const router = inject(Router);

  return next(req).pipe(
    catchError((error: unknown) => {
      if (
        error instanceof HttpErrorResponse &&
        error.status === 401 &&
        !SILENT_401_URLS.some((url) => req.url.startsWith(url))
      ) {
        authStore.markGuest();
        void router.navigate(['/login'], { queryParams: { returnUrl: router.url } });
      }
      return throwError(() => error);
    })
  );
};
