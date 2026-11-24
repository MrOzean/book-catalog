import { Routes } from '@angular/router';

/** Каталог и постоянные страницы публикаций: /catalog и /catalog/:id. */
export const CATALOG_ROUTES: Routes = [
  {
    path: '',
    loadComponent: () => import('./pages/catalog/catalog').then((m) => m.CatalogPage)
  },
  {
    path: ':id',
    loadComponent: () => import('./pages/publication/publication').then((m) => m.PublicationPage)
  }
];
