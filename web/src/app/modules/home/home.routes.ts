import { Routes } from '@angular/router';

/** Главная страница со списком библиотек. */
export const HOME_ROUTES: Routes = [
  {
    path: '',
    loadComponent: () => import('./pages/home/home').then((m) => m.HomePage)
  }
];
