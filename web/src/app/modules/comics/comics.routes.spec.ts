import { TestBed } from '@angular/core/testing';
import { ActivatedRouteSnapshot, Router, UrlTree, convertToParamMap, provideRouter } from '@angular/router';

import { COMICS_ROUTES } from './comics.routes';

describe('COMICS_ROUTES', () => {
  it('redirects legacy ?view=issues links to /comics/issues preserving repeated filters', () => {
    TestBed.configureTestingModule({ providers: [provideRouter([])] });
    const guard = COMICS_ROUTES[0].canActivate?.[0] as (route: ActivatedRouteSnapshot) => unknown;
    const route = {
      queryParamMap: convertToParamMap({ view: 'issues', medium: 'manga', publisher: ['DC', 'Marvel'] })
    } as unknown as ActivatedRouteSnapshot;

    const result = TestBed.runInInjectionContext(() => guard(route));

    expect(result).toBeInstanceOf(UrlTree);
    expect(TestBed.inject(Router).serializeUrl(result as UrlTree)).toBe(
      '/comics/issues?medium=manga&publisher=DC&publisher=Marvel'
    );
  });

  it('allows plain /comics requests without view', () => {
    TestBed.configureTestingModule({ providers: [provideRouter([])] });
    const guard = COMICS_ROUTES[0].canActivate?.[0] as (route: ActivatedRouteSnapshot) => unknown;
    const route = { queryParamMap: convertToParamMap({ medium: 'comic' }) } as unknown as ActivatedRouteSnapshot;

    expect(TestBed.runInInjectionContext(() => guard(route))).toBe(true);
  });
});
