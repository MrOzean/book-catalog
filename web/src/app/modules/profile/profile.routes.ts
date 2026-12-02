import { Routes } from '@angular/router';

/** Личный профиль: данные учётной записи, смена имени и пароля. */
export const PROFILE_ROUTES: Routes = [
  {
    path: '',
    loadComponent: () => import('./pages/profile/profile').then((m) => m.ProfilePage)
  }
];
