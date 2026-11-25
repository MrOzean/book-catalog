import { Routes } from '@angular/router';

/** Администрирование: источники библиотек и фоновые задачи. Доступ ограничен adminGuard в app.routes. */
export const ADMIN_ROUTES: Routes = [
  {
    path: '',
    loadComponent: () => import('./admin-layout/admin-layout').then((m) => m.AdminLayout),
    children: [
      { path: '', pathMatch: 'full', redirectTo: 'libraries' },
      {
        path: 'libraries',
        loadComponent: () => import('./pages/libraries/libraries').then((m) => m.AdminLibrariesPage)
      },
      {
        path: 'jobs',
        loadComponent: () => import('./pages/jobs/jobs').then((m) => m.AdminJobsPage)
      }
    ]
  }
];
