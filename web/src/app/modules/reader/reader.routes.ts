import { Routes } from '@angular/router';

/** Читалка книг (/read/:fileId). */
export const READER_ROUTES: Routes = [
  {
    path: ':fileId',
    loadComponent: () => import('./pages/reader/reader').then((m) => m.ReaderPage)
  }
];
