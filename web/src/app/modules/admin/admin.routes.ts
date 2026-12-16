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
        path: 'libraries/:id',
        loadComponent: () => import('./pages/library/library').then((m) => m.AdminLibraryPage)
      },
      {
        path: 'jobs',
        loadComponent: () => import('./pages/jobs/jobs').then((m) => m.AdminJobsPage)
      },
      {
        path: 'users',
        loadComponent: () => import('./pages/users/users').then((m) => m.AdminUsersPage)
      },
      {
        path: 'genres',
        loadComponent: () => import('./pages/genres/genres').then((m) => m.AdminGenresPage),
        children: [
          {
            path: '',
            pathMatch: 'full',
            loadComponent: () => import('./pages/genres/genre-catalog/genre-catalog').then((m) => m.GenreCatalog)
          },
          {
            path: 'raw',
            loadComponent: () => import('./pages/genres/raw-genres/raw-genres').then((m) => m.RawGenres)
          },
          {
            path: 'aliases',
            loadComponent: () => import('./pages/genres/genre-aliases/genre-aliases').then((m) => m.GenreAliases)
          }
        ]
      }
    ]
  }
];
