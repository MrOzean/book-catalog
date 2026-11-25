import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, ParamMap, Router, convertToParamMap, provideRouter } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { SearchOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import { FacetsPage, parseFacetQuery } from './facets';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('parseFacetQuery', () => {
  it('parses letter, q and libraryId', () => {
    const query = parseFacetQuery(convertToParamMap({ letter: 'а', q: '  пушкин ', libraryId: 'lib-1' }));
    expect(query).toEqual({ letter: 'а', q: 'пушкин', libraryId: 'lib-1' });
  });

  it('ignores multi-character letters and defaults to empty state', () => {
    expect(parseFacetQuery(convertToParamMap({ letter: 'аб' }))).toEqual({
      letter: '',
      q: '',
      libraryId: ''
    });
    expect(parseFacetQuery(convertToParamMap({}))).toEqual({ letter: '', q: '', libraryId: '' });
  });
});

describe('FacetsPage', () => {
  let params$: BehaviorSubject<ParamMap>;

  async function setup(facet: 'authors' | 'series', initialParams: Record<string, string> = {}) {
    OpenAPI.BASE = '';
    params$ = new BehaviorSubject(convertToParamMap(initialParams));
    const routeStub = {
      snapshot: { data: { facet }, queryParamMap: convertToParamMap(initialParams) },
      queryParamMap: params$.asObservable()
    };

    await TestBed.configureTestingModule({
      imports: [
        FacetsPage,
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

    const fixture = TestBed.createComponent(FacetsPage);
    await fixture.whenStable();
    return fixture;
  }

  it('loads facet values sorted alphabetically and links them to the catalog', async () => {
    const fixture = await setup('authors');
    const http = TestBed.inject(HttpTestingController);

    const request = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));
    expect(request.request.url).toContain('field=authors');
    expect(request.request.url).not.toContain('match=');
    request.flush({ items: ['Якубович', 'Абнетт Дэн'] });
    await tick();
    fixture.detectChanges();

    expect(fixture.componentInstance['items']()).toEqual(['Абнетт Дэн', 'Якубович']);
    const link = (fixture.nativeElement as HTMLElement).querySelector('.facets__list a')!;
    expect(link.textContent).toContain('Абнетт Дэн');
    expect(link.getAttribute('href')).toContain('/catalog?author=');
    http.verify();
  });

  it('requests prefix matches when a letter is selected', async () => {
    const fixture = await setup('series', { letter: 'а' });
    const http = TestBed.inject(HttpTestingController);

    const request = http.expectOne((r) => r.url.startsWith('/api/v1/search/filters'));
    expect(request.request.url).toContain('query=%D0%B0');
    expect(request.request.url).toContain('match=prefix');
    request.flush({ items: [] });
    await tick();

    expect(fixture.componentInstance['items']()).toEqual([]);
    http.verify();
  });

  it('navigates with the letter param and clears the search query', async () => {
    const fixture = await setup('authors', { q: 'пушкин' });
    const http = TestBed.inject(HttpTestingController);
    const router = TestBed.inject(Router);
    const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);

    http.expectOne((r) => r.url.startsWith('/api/v1/search/filters')).flush({ items: [] });
    await tick();

    fixture.componentInstance['onLetter']('б');

    expect(navigate).toHaveBeenCalledWith([], {
      relativeTo: expect.anything(),
      queryParams: { letter: 'б', q: null },
      queryParamsHandling: 'merge'
    });
    http.verify();
  });
});
