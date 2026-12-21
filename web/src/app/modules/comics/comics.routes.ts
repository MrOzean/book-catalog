import { Routes } from '@angular/router';

/** Каталог комиксов и манги (/comics, /comics/series/:seriesId). */
export const COMICS_ROUTES: Routes = [
  {
    path: '',
    loadComponent: () => import('./pages/comics/comics').then((m) => m.ComicsPage)
  },
  {
    path: 'series/:seriesId',
    loadComponent: () => import('./pages/comic-series/comic-series').then((m) => m.ComicSeriesPage)
  }
];
