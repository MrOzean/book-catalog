import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, ParamMap, Router, convertToParamMap, provideRouter } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { SearchOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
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

  beforeEach(() => {
    resetLocalCollectionsForTests();
    // Изолируем снимки ViewState между тестами: иначе сохранённый q/letter
    // прошлого теста восстанавливается в следующем и ломает выдачу.
    const store = new Map<string, string>();
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => store.get(key) ?? null,
      setItem: (key: string, value: string) => void store.set(key, String(value)),
      removeItem: (key: string) => void store.delete(key),
      clear: () => store.clear(),
      key: (index: number) => [...store.keys()][index] ?? null,
      length: 0
    } as Storage);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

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

  it('makes no backend requests offline and lists authors of downloaded books', async () => {
    const fixture = await setup('authors');
    const http = TestBed.inject(HttpTestingController);
    http.expectOne((r) => r.url.startsWith('/api/v1/search/filters')).flush({ items: [] });
    await tick();

    const { AuthStore } = await import('@app/services/auth/auth-store');
    const { DownloadManager } = await import('@app/services/books/download-manager.service');
    const { NetworkStatus } = await import('@app/services/network-status.service');
    const auth = TestBed.inject(AuthStore);
    auth.state.set('authenticated');
    auth.applyUser({ id: 'user-1', login: 'reader', role: 'reader' });
    const manager = TestBed.inject(DownloadManager);
    // Кладём манифест в коллекцию, а не в приватный signal: поздний refresh
    // после стартовой загрузки прочитает тот же документ и не затрёт его пустым.
    const put = (manager as unknown as { put: (doc: unknown) => Promise<void> }).put.bind(manager);
    await manager.ready();
    await put({
      id: 'user-1:file-1',
      userId: 'user-1',
      publicationId: 'pub-1',
      fileId: 'file-1',
      format: 'fb2',
      localFormat: 'fb2',
      title: 'Книга',
      authors: ['Булгаков Михаил', 'Абнетт Дэн'],
      language: '',
      genres: [],
      annotation: '',
      state: 'ready',
      origin: 'explicit',
      kind: 'books',
      bytesTotal: 10,
      bytesReceived: 10,
      createdAt: '2026-12-01T10:00:00Z',
      updatedAt: '2026-12-01T10:00:00Z'
    });
    await tick();
    await manager.ready();
    TestBed.inject(NetworkStatus).online.set(false);
    fixture.detectChanges();
    await fixture.whenStable();

    expect(fixture.componentInstance['items']()).toEqual(['Абнетт Дэн', 'Булгаков Михаил']);
    http.expectNone((r) => r.url.startsWith('/api/v1/search/filters'));

    fixture.componentInstance['onLetter']('б');
    params$.next(convertToParamMap({ letter: 'б' }));
    await tick();
    fixture.detectChanges();
    await fixture.whenStable();
    expect(fixture.componentInstance['items']()).toEqual(['Булгаков Михаил']);
    http.expectNone((r) => r.url.startsWith('/api/v1/search/filters'));
    http.verify();
  });

  it('shows an offline stub without requests on the series page', async () => {
    const fixture = await setup('series');
    const http = TestBed.inject(HttpTestingController);
    http.expectOne((r) => r.url.startsWith('/api/v1/search/filters')).flush({ items: [] });
    await tick();

    const { NetworkStatus } = await import('@app/services/network-status.service');
    TestBed.inject(NetworkStatus).online.set(false);
    fixture.detectChanges();

    expect(fixture.componentInstance['items']()).toEqual([]);
    expect((fixture.nativeElement as HTMLElement).querySelector('nz-empty')).not.toBeNull();
    http.expectNone((r) => r.url.startsWith('/api/v1/search/filters'));
    http.verify();
  });
});
