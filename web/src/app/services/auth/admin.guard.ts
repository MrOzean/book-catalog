import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';

import { AuthStore } from './auth-store';

/**
 * Пускает только администраторов. Гостей отправляет на /login,
 * аутентифицированного читателя — на главную (backend всё равно ответит 403,
 * guard нужен, чтобы не показывать заведомо недоступный раздел).
 */
export const adminGuard: CanActivateFn = async (_route, state) => {
  const authStore = inject(AuthStore);
  const router = inject(Router);

  const user = await authStore.ensureLoaded();
  if (!user) {
    return router.createUrlTree(['/login'], { queryParams: { returnUrl: state.url } });
  }
  return user.role === 'admin' ? true : router.createUrlTree(['/']);
};
