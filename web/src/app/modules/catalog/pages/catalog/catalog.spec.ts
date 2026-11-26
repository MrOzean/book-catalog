import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, ParamMap, convertToParamMap, provideRouter } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { SearchOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import { CatalogPage } from './catalog';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('CatalogPage cursor pagination', () => {
  let params$: BehaviorSubject<ParamMap>;

  beforeEach(async () => {
    OpenAPI.BASE = '';
    params$ = new BehaviorSubject(convertToParamMap({}));
    const routeStub = {
      snapshot: { data: {}, queryParamMap: convertToParamMap({}) },
      queryParamMap: params$.asObservable()
    };

    await TestBed.configureTestingModule({
      imports: [
        CatalogPage,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzIcons([SearchOutline]),
        { provide: ActivatedRoute, useValue: routeStub }
      ]
    }).compileComponents();
  });

  it('requests the next page by cursor from nextCursor and resets on filter change', async () => {
    const fixture = TestBed.createComponent(CatalogPage);
    await fixture.whenStable();
    const http = TestBed.inject(HttpTestingController);

    // Фоновые подстановки фильтров: список библиотек — один раз на старте.
    await tick();
    const libraries = http.expectOne((r) => r.url.startsWith('/api/v1/libraries'));
    libraries.flush({ items: [] });

    // Фасетки выпадающих списков (языки, жанры) — один раз на старте.
    const languages = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=languages'));
    languages.flush({ items: ['ru', 'en'] });
    const genres = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters') && r.url.includes('field=genres'));
    genres.flush({ items: ['sf_action'] });
    await tick();

    // Страница 1 — по номеру, backend возвращает курсор продолжения.
    const first = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(first.request.url).toContain('page=1');
    expect(first.request.url).not.toContain('cursor=');
    first.flush({ items: [], page: 1, pageSize: 24, hasMore: true, nextCursor: 'cursor-page-2' });
    await tick();

    // Страница 2 — по курсору, без номера страницы (API отклоняет их вместе).
    params$.next(convertToParamMap({ page: '2' }));
    await tick();
    const second = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(second.request.url).toContain('cursor=cursor-page-2');
    expect(second.request.url).not.toContain('page=');
    second.flush({ items: [], hasMore: true, nextCursor: 'cursor-page-3' });
    await tick();

    // Смена фильтра сбрасывает цепочку курсоров: снова номерная страница.
    params$.next(convertToParamMap({ page: '2', availability: 'missing' }));
    await tick();
    const filtered = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(filtered.request.url).toContain('page=2');
    expect(filtered.request.url).not.toContain('cursor=');
    filtered.flush({ items: [], page: 2, pageSize: 24, hasMore: false });
    await tick();

    http.verify();
  });
});
