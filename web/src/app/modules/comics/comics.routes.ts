import { inject } from '@angular/core';
import { CanActivateFn, Router, Routes } from '@angular/router';

/**
 * Обратная совместимость старых ссылок /comics?view=issues|series&…:
 * переводим на отдельный маршрут режима, сохраняя остальные query-параметры.
 */
const redirectLegacyComicsView: CanActivateFn = (route) => {
  const router = inject(Router);
  const view = route.queryParamMap.get('view');
  if (view !== 'issues' && view !== 'series') {
    return true;
  }
  const queryParams: Record<string, string | string[]> = {};
  for (const key of route.queryParamMap.keys) {
    if (key === 'view') {
      continue;
    }
    const values = route.queryParamMap.getAll(key);
    queryParams[key] = values.length > 1 ? values : values[0];
  }
  return router.createUrlTree(view === 'issues' ? ['/comics/issues'] : ['/comics'], {
    queryParams
  });
};

/** Каталог комиксов и манги (/comics — серии, /comics/issues — выпуски, /comics/series/:seriesId — серия). */
export const COMICS_ROUTES: Routes = [
  {
    path: '',
    canActivate: [redirectLegacyComicsView],
    loadComponent: () => import('./pages/comics/comics').then((m) => m.ComicsPage),
    data: { view: 'series' }
  },
  {
    path: 'issues',
    loadComponent: () => import('./pages/comics/comics').then((m) => m.ComicsPage),
    data: { view: 'issues' }
  },
  {
    path: 'series',
    pathMatch: 'full',
    redirectTo: ''
  },
  {
    path: 'series/:seriesId',
    loadComponent: () => import('./pages/comic-series/comic-series').then((m) => m.ComicSeriesPage)
  }
];
