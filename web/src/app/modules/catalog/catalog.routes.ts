import { Routes } from '@angular/router';

/** Каталог, навигация по авторам/сериям и постоянные страницы публикаций. */
export const CATALOG_ROUTES: Routes = [
  {
    path: '',
    loadComponent: () => import('./pages/catalog/catalog').then((m) => m.CatalogPage)
  },
  {
    // Статические сегменты обязаны идти раньше ':id'.
    path: 'authors',
    loadComponent: () => import('./pages/facets/facets').then((m) => m.FacetsPage),
    data: { facet: 'authors' }
  },
  {
    path: 'series',
    loadComponent: () => import('./pages/facets/facets').then((m) => m.FacetsPage),
    data: { facet: 'series' }
  },
  {
    path: ':id',
    loadComponent: () => import('./pages/publication/publication').then((m) => m.PublicationPage)
  }
];
