import { Routes } from '@angular/router';

/** «Моё чтение»: полки по статусам и история чтения. */
export const READING_ROUTES: Routes = [
  {
    path: '',
    loadComponent: () => import('./pages/reading/reading').then((m) => m.ReadingPage)
  }
];
