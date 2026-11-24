import { Routes } from '@angular/router';

/** Экран входа. */
export const AUTH_ROUTES: Routes = [
  {
    path: '',
    loadComponent: () => import('./pages/login/login').then((m) => m.LoginPage)
  }
];
