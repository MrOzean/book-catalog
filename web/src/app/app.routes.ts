import { inject } from '@angular/core';
import { Router, Routes } from '@angular/router';

import { adminGuard } from './services/auth/admin.guard';
import { authGuard } from './services/auth/auth.guard';

// Каждый модуль — отдельный lazy chunk: загружается только при переходе
// в его раздел. Новые блоки (читалка, админка) добавляются сюда же.
export const routes: Routes = [
  {
    path: 'login',
    loadChildren: () => import('./modules/auth/auth.routes').then((m) => m.AUTH_ROUTES)
  },
  {
    path: '',
    canActivate: [authGuard],
    children: [
      {
        path: '',
        pathMatch: 'full',
        loadChildren: () => import('./modules/home/home.routes').then((m) => m.HOME_ROUTES)
      },
      {
        path: 'catalog',
        loadChildren: () => import('./modules/catalog/catalog.routes').then((m) => m.CATALOG_ROUTES)
      },
      {
        path: 'comics',
        loadChildren: () => import('./modules/comics/comics.routes').then((m) => m.COMICS_ROUTES)
      },
      {
        path: 'read',
        loadChildren: () => import('./modules/reader/reader.routes').then((m) => m.READER_ROUTES)
      },
      {
        path: 'reading',
        loadChildren: () => import('./modules/reading/reading.routes').then((m) => m.READING_ROUTES)
      },
      {
        path: 'downloads',
        redirectTo: () => inject(Router).createUrlTree(['/reading'], { queryParams: { tab: 'downloads' } })
      },
      {
        path: 'profile',
        loadChildren: () => import('./modules/profile/profile.routes').then((m) => m.PROFILE_ROUTES)
      },
      {
        path: 'admin',
        canActivate: [adminGuard],
        loadChildren: () => import('./modules/admin/admin.routes').then((m) => m.ADMIN_ROUTES)
      }
    ]
  },
  { path: '**', redirectTo: '' }
];
