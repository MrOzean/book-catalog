import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { ActivatedRoute, ParamMap, Router, convertToParamMap, provideRouter } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  DownOutline,
  DownloadOutline,
  LoadingOutline,
  MenuOutline,
  PlusOutline,
  ReadOutline,
  SearchOutline,
  TableOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from '@app/services/auth/auth-store';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { ViewStateService } from '@app/services/navigation/view-state.service';
import { ReadingCacheService } from '@app/services/reading/reading-cache.service';
import {
  LIVE_REFRESH_DEBOUNCE_MS,
  ReadingFeed,
  filterReadingRowsByQuery,
  mergeLiveReadingRows
} from '../../components/reading-feed/reading-feed';
import type { ReadingRow } from '@app/services/reading/reading-cache.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import type { SyncApplyEvent } from '@app/services/sync/sync-types';
import { ReadingPage, parseReadingQuery, readingQueryToParams } from './reading';
import { ReadingPrefs } from '../../reading-prefs';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('parseReadingQuery', () => {
  it('defaults to the reading shelf and first page', () => {
    expect(parseReadingQuery(convertToParamMap({}))).toEqual({
      tab: 'reading',
      page: 1,
      shelf: '',
      list: '',
      q: '',
      scope: 'books'
    });
  });

  it('parses a valid tab and page', () => {
    expect(parseReadingQuery(convertToParamMap({ tab: 'done', page: '3' }))).toEqual({
      tab: 'done',
      page: 3,
      shelf: '',
      list: '',
      q: '',
      scope: 'books'
    });
    expect(parseReadingQuery(convertToParamMap({ tab: 'history' }))).toEqual({
      tab: 'history',
      page: 1,
      shelf: '',
      list: '',
      q: '',
      scope: 'books'
    });
  });

  it('parses selected shelf and smart list with result page', () => {
    expect(parseReadingQuery(convertToParamMap({ tab: 'shelves', shelf: 'shelf-1' }))).toEqual({
      tab: 'shelves',
      page: 1,
      shelf: 'shelf-1',
      list: '',
      q: '',
      scope: 'books'
    });
    expect(
      parseReadingQuery(convertToParamMap({ tab: 'smartLists', list: 'list-1', page: '2' }))
    ).toEqual({
      tab: 'smartLists',
      page: 2,
      shelf: '',
      list: 'list-1',
      q: '',
      scope: 'books'
    });
  });

  it('ignores unknown tabs, broken pages and params of other tabs', () => {
    expect(parseReadingQuery(convertToParamMap({ tab: 'nope', page: '-2', q: 'x' }))).toEqual({
      tab: 'reading',
      page: 1,
      shelf: '',
      list: '',
      q: 'x',
      scope: 'books'
    });
    expect(parseReadingQuery(convertToParamMap({ page: 'abc' }))).toEqual({
      tab: 'reading',
      page: 1,
      shelf: '',
      list: '',
      q: '',
      scope: 'books'
    });
    expect(
      parseReadingQuery(convertToParamMap({ tab: 'shelves', list: 'list-1', page: '2', q: 'x' }))
    ).toEqual({
      tab: 'shelves',
      page: 2,
      shelf: '',
      list: '',
      q: '',
      scope: 'books'
    });
  });

  it('parses and serializes shelf search query q only for status shelves', () => {
    const readingQuery = parseReadingQuery(convertToParamMap({ q: '  война  ', page: '2' }));
    expect(readingQuery).toEqual({ tab: 'reading', page: 2, shelf: '', list: '', q: 'война', scope: 'books' });
    expect(readingQueryToParams(readingQuery)).toEqual({ page: '2', q: 'война' });

    const historyQuery = parseReadingQuery(convertToParamMap({ tab: 'history', q: 'война' }));
    expect(historyQuery.q).toBe('');
    expect(
      readingQueryToParams({ tab: 'want', page: 1, shelf: '', list: '', q: 'толстой', scope: 'books' })
    ).toEqual({ tab: 'want', q: 'толстой' });
  });

  it('serializes only query params relevant to the active tab', () => {
    expect(
      readingQueryToParams({ tab: 'shelves', page: 1, shelf: 'shelf-1', list: 'stale', q: 'stale', scope: 'books' })
    ).toEqual({ tab: 'shelves', shelf: 'shelf-1' });
    expect(
      readingQueryToParams({ tab: 'smartLists', page: 2, shelf: 'stale', list: 'list-1', q: 'stale', scope: 'books' })
    ).toEqual({ tab: 'smartLists', list: 'list-1', page: '2' });
    expect(
      readingQueryToParams({ tab: 'smartLists', page: 2, shelf: '', list: '', q: 'stale', scope: 'books' })
    ).toEqual({ tab: 'smartLists' });
    expect(
      readingQueryToParams({ tab: 'history', page: 2, shelf: 'stale', list: 'stale', q: 'stale', scope: 'books' })
    ).toEqual({ tab: 'history', page: '2' });
  });
});

describe('filterReadingRowsByQuery', () => {
  const rows = [
    {
      key: 's:1',
      status: 'reading' as const,
      publication: {
        id: '1',
        title: 'Война и мир',
        authors: [{ name: 'Толстой Лев' }]
      }
    },
    {
      key: 's:2',
      status: 'reading' as const,
      publication: {
        id: '2',
        title: 'Ёлки',
        authors: [{ name: 'Сергеев' }],
        seriesName: 'Зимняя серия'
      }
    }
  ];

  it('filters offline rows by AND of words ignoring case and ё/е', () => {
    expect(filterReadingRowsByQuery(rows, 'толстой война').map((r) => r.key)).toEqual(['s:1']);
    expect(filterReadingRowsByQuery(rows, 'ЗИМНЯЯ елки').map((r) => r.key)).toEqual(['s:2']);
    expect(filterReadingRowsByQuery(rows, 'толстой зимняя')).toEqual([]);
    expect(filterReadingRowsByQuery(rows, '  ')).toHaveLength(2);
  });
});

describe('ReadingPage', () => {
  let http: HttpTestingController;
  let params$: BehaviorSubject<ParamMap>;

  const SHELF_RESPONSE = {
    items: [
      {
        status: { publicationId: 'pub-1', status: 'reading', updatedAt: '2026-12-01T10:00:00Z' },
        publication: {
          id: 'pub-1',
          title: 'Война и мир',
          authors: [{ id: 'a1', name: 'Толстой Лев' }],
          file: { id: 'file-1', format: 'fb2', availability: 'available' }
        },
        progress: { fileId: 'file-1', format: 'fb2', fraction: 0.42 }
      },
      // Книга исчезла из каталога — строка пропускается.
      { status: { publicationId: 'pub-2', status: 'reading' }, publication: null, progress: null }
    ],
    page: 1,
    pageSize: 20,
    hasMore: false,
    total: 2
  };

  async function setup(initialParams: Record<string, string> = {}) {
    OpenAPI.BASE = '';
    resetLocalCollectionsForTests();
    params$ = new BehaviorSubject(convertToParamMap(initialParams));
    await TestBed.configureTestingModule({
      imports: [
        ReadingPage,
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
        provideNzIcons([
          DownOutline,
          DownloadOutline,
          LoadingOutline,
          MenuOutline,
          PlusOutline,
          ReadOutline,
          SearchOutline,
          TableOutline
        ]),
        { provide: ActivatedRoute, useValue: { queryParamMap: params$.asObservable() } }
      ]
    }).compileComponents();
    http = TestBed.inject(HttpTestingController);
    const authStore = TestBed.inject(AuthStore);
    authStore.state.set('authenticated');
    authStore.applyUser({ id: 'user-1', login: 'reader', role: 'reader' });
    // Режим листания — per-test, localStorage в тестах может отсутствовать.
    TestBed.inject(ReadingPrefs).setInfiniteScroll(false);
  }

  function feedOf(fixture: ComponentFixture<ReadingPage>): ReadingFeed {
    return fixture.debugElement.query(By.directive(ReadingFeed)).componentInstance as ReadingFeed;
  }

  /** Сгенерированный клиент собирает query в r.url строкой (r.params пустой). */
  function isShelfRequest(url: string, params: Record<string, string>): boolean {
    if (!url.startsWith('/api/v1/reading/statuses?')) {
      return false;
    }
    const search = new URL(url, 'http://localhost').searchParams;
    return Object.entries(params).every(([key, value]) => search.get(key) === value);
  }

  /** Загружает полку «Читаю» по умолчанию. */
  async function flushShelf(): Promise<void> {
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/statuses?status=reading')).flush(SHELF_RESPONSE);
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    await tick();
  }

  afterEach(() => http.verify());

  it('loads the default shelf with progress, continue button and no page heading', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await flushShelf();
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    // Заголовка «Моё чтение» нет — только вкладки.
    expect(element.querySelector('h1')).toBeNull();

    const rows = element.querySelectorAll('.reading-row');
    expect(rows.length).toBe(1);
    expect(rows[0].textContent).toContain('Война и мир');
    expect(rows[0].textContent).toContain('Толстой Лев');
    // Прогресс полки рендерится прогресс-баром.
    expect(rows[0].querySelector('nz-progress')).not.toBeNull();
    // Кнопка «Продолжить чтение» ведёт в файл последней позиции.
    const readLink = rows[0].querySelector('a.reading-row__read');
    expect(readLink?.getAttribute('href')).toContain('/read/file-1');
    expect(readLink?.textContent).toContain('reading.continueTitle');
  });

  it('labels the button «Читать» on the want shelf', async () => {
    await setup({ tab: 'want' });
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/statuses?status=want')).flush({
      items: [
        {
          status: { publicationId: 'pub-1', status: 'want', updatedAt: '2026-12-01T10:00:00Z' },
          publication: { id: 'pub-1', title: 'Война и мир', file: { id: 'file-1', format: 'fb2' } },
          progress: null
        }
      ],
      page: 1,
      pageSize: 20,
      hasMore: false,
      total: 1
    });
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    await tick();
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    const readLink = element.querySelector('a.reading-row__read');
    expect(readLink?.textContent).toContain('publication.read');
    // Без позиции прогресс-бара нет.
    expect(element.querySelector('nz-progress')).toBeNull();
  });

  it('loads history sessions on the history tab', async () => {
    await setup({ tab: 'history' });
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/history')).flush({
      items: [
        {
          event: {
            id: 'e1',
            publicationId: 'pub-1',
            fileId: 'file-1',
            startFraction: 0.3,
            endFraction: 0.45,
            updatedAt: '2026-12-03T20:00:00Z'
          },
          publication: { id: 'pub-1', title: 'Война и мир', file: { id: 'file-1', format: 'fb2' } }
        }
      ],
      page: 1,
      pageSize: 20,
      hasMore: false,
      total: 1
    });
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    await tick();
    fixture.detectChanges();

    const row = (fixture.nativeElement as HTMLElement).querySelector('.reading-row');
    expect(row?.textContent).toContain('Война и мир');
    const feed = feedOf(fixture) as unknown as {
      rows: () => { sessionFraction?: number }[];
    };
    expect(feed.rows()[0].sessionFraction).toBe(0.45);
    expect(row?.querySelector('.reading-row__percent')?.textContent).toContain('45%');
    // На истории нет переключателя статусов.
    expect(row?.querySelector('bc-reading-status-control')).toBeNull();
    expect(row?.querySelector('bc-radio-group')).toBeNull();
  });

  it('navigates on tab and page changes', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await flushShelf();
    const router = TestBed.inject(Router);
    const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);

    (fixture.componentInstance as unknown as { selectTab: (i: number) => void }).selectTab(5);
    expect(navigate).toHaveBeenCalledWith(
      ['/reading'],
      { queryParams: { tab: 'history' }, replaceUrl: false }
    );

    (fixture.componentInstance as unknown as { selectPage: (p: number) => void }).selectPage(2);
    expect(navigate).toHaveBeenCalledWith(
      ['/reading'],
      { queryParams: { page: '2' }, replaceUrl: false }
    );

    (fixture.componentInstance as unknown as { onShelfChange: (e: unknown) => void }).onShelfChange({
      id: 'shelf-1',
      replace: false
    });
    expect(navigate).toHaveBeenCalledWith(
      ['/reading'],
      { queryParams: { tab: 'shelves', shelf: 'shelf-1' }, replaceUrl: false }
    );

    (fixture.componentInstance as unknown as { onSmartListChange: (e: unknown) => void }).onSmartListChange({
      id: 'list-1',
      page: 2,
      replace: false
    });
    expect(navigate).toHaveBeenCalledWith(
      ['/reading'],
      {
        queryParams: { tab: 'smartLists', list: 'list-1', page: '2' },
        replaceUrl: false
      }
    );
  });

  it('removes the row from the shelf after a successful status change', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await flushShelf();

    const feed = feedOf(fixture) as unknown as {
      rows: () => { key: string }[];
      total: () => number;
      setStatus: (row: unknown, status: string) => void;
    };
    const row = feed.rows()[0];
    feed.setStatus(row, 'done');
    await tick();
    const put = http.expectOne((r) => r.url.startsWith('/api/v1/reading/status') && r.method === 'PUT');
    put.flush({ status: { publicationId: 'pub-1', status: 'done' } });
    await tick();

    expect(feed.rows().length).toBe(0);
    expect(feed.total()).toBe(1);
  });

  it('keeps the row when the status change fails', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await flushShelf();

    const feed = feedOf(fixture) as unknown as {
      rows: () => { key: string }[];
      setStatus: (row: unknown, status: string) => void;
    };
    feed.setStatus(feed.rows()[0], 'done');
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/status') && r.method === 'PUT')
      .flush({ error: 'boom' }, { status: 500, statusText: 'Server Error' });
    await tick();

    expect(feed.rows().length).toBe(1);
  });

  it('keeps the cached shelf alive offline and disables books missing on the device', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await flushShelf();

    const { NetworkStatus } = await import('@app/services/network-status.service');
    const network = TestBed.inject(NetworkStatus);
    network.online.set(false);
    const feed = feedOf(fixture) as unknown as {
      load: () => void;
      fromCache: () => boolean;
      rows: () => unknown[];
    };
    feed.load();
    fixture.detectChanges();
    await tick();

    expect(feed.fromCache()).toBe(true);
    expect(feed.rows()).toHaveLength(1);
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('button.reading-row__read')?.hasAttribute('disabled')).toBe(true);
    expect(element.querySelector('a.reading-row__read')).toBeNull();
  });

  it('shows an error state with retry when loading fails', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/statuses'))
      .flush({ error: 'boom' }, { status: 500, statusText: 'Server Error' });
    await tick();
    fixture.detectChanges();

    expect((feedOf(fixture) as unknown as { error: () => boolean }).error()).toBe(true);
    expect((fixture.nativeElement as HTMLElement).querySelector('nz-alert')).not.toBeNull();
  });

  it('accumulates portions by cursor in the infinite mode', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await flushShelf();

    const feed = feedOf(fixture) as unknown as {
      rows: () => { key: string }[];
      hasMore: () => boolean;
      load: () => void;
      loadMore: () => void;
    };
    const prefs = TestBed.inject(ReadingPrefs);

    // Включаем ленту (настройка в профиле): список перезагружается первой порцией с курсором.
    prefs.setInfiniteScroll(true);
    feed.load();
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/statuses?status=reading&page=1')).flush({
      ...SHELF_RESPONSE,
      hasMore: true,
      nextCursor: 'cursor-1'
    });
    await tick();
    // Список пересоздан — обложка запрошена заново новым компонентом.
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    await tick();
    expect(feed.rows().length).toBe(1);
    expect(feed.hasMore()).toBe(true);

    // Догрузка идёт курсором без номера страницы и накапливает строки.
    feed.loadMore();
    await tick();
    const more = http.expectOne((r) => r.url.includes('cursor=cursor-1'));
    expect(more.request.url).not.toContain('page=');
    more.flush({
      items: [
        {
          status: { publicationId: 'pub-3', status: 'reading', updatedAt: '2026-11-30T10:00:00Z' },
          publication: { id: 'pub-3', title: 'Анна Каренина', file: { id: 'file-3', format: 'fb2' } },
          progress: { fileId: 'file-3', format: 'fb2', fraction: 0.1 }
        }
      ],
      pageSize: 20,
      hasMore: false
    });
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    await tick();

    expect(feed.rows().length).toBe(2);
    expect(feed.hasMore()).toBe(false);

    // Обратно в пейджер: снова page-режим (строка pub-1 переиспользуется
    // по track-ключу, обложка не перезапрашивается).
    prefs.setInfiniteScroll(false);
    feed.load();
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/statuses?status=reading&page=1')).flush(SHELF_RESPONSE);
    await tick();
    expect(feed.rows().length).toBe(1);
  });

  it('stores loaded infinite items of a smart list in the view state snapshot', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await flushShelf();
    TestBed.inject(ReadingPrefs).setInfiniteScroll(true);

    const page = fixture.componentInstance as unknown as {
      tab: { set: (value: string) => void };
      list: { set: (value: string) => void };
      onSmartListLoadedItems: (count: number) => void;
    };
    page.tab.set('smartLists');
    page.list.set('list-1');
    page.onSmartListLoadedItems(120);

    const snapshot = TestBed.inject(ViewStateService).load<{
      infiniteItems?: number;
      infinitePages?: number;
    }>('reading');
    expect(snapshot?.infiniteItems).toBe(120);
    expect(snapshot?.infinitePages).toBe(6);
  });

  it('restores reading scroll by the first visible row anchor when present', async () => {
    await setup();
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0));
    vi.stubGlobal('cancelAnimationFrame', (id: number) => clearTimeout(id));
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
      this: HTMLElement,
    ) {
      const top = this.dataset['publicationId'] === 'pub-1' ? 80 : 0;
      return {
        top,
        bottom: top + 120,
        left: 0,
        right: 600,
        width: 600,
        height: 120,
        x: 0,
        y: top,
        toJSON: () => ({}),
      } as DOMRect;
    });
    const viewState = TestBed.inject(ViewStateService);
    viewState.save('reading', {
      query: {},
      queryKey: 'reading:1:::',
      scrollY: 500,
      anchorId: 'pub-1',
      anchorOffset: -10,
    });

    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/statuses?status=reading'))
      .flush(SHELF_RESPONSE);
    fixture.detectChanges();
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    fixture.detectChanges();
    await tick();
    await tick();

    // Строка на абсолютной высоте 80px, сохранённый top = -10px → target = 90px.
    expect(window.scrollTo).toHaveBeenCalledWith(0, 90);
  });

  it('shows search input on status shelves and sends q from URL to the shelf API', async () => {
    await setup({ tab: 'want', q: 'толстой' });
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await tick();
    http
      .expectOne((r) => isShelfRequest(r.url, { status: 'want', q: 'толстой' }))
      .flush({ items: [], page: 1, pageSize: 20, hasMore: false, total: 0 });
    await tick();
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('bc-search-input')).not.toBeNull();
    expect(element.textContent).toContain('reading.emptySearch');
  });

  it('hides search input on history and non-feed tabs', async () => {
    await setup({ tab: 'history' });
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/history'))
      .flush({ items: [], page: 1, pageSize: 20, hasMore: false, total: 0 });
    await tick();
    fixture.detectChanges();

    expect((fixture.nativeElement as HTMLElement).querySelector('bc-search-input')).toBeNull();
  });

  it('updates URL query with q (resetting page, replaceUrl) and keeps/clears q across tabs', async () => {
    await setup({ tab: 'reading', page: '3', q: 'лем' });
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await tick();
    http
      .expectOne((r) => isShelfRequest(r.url, { q: 'лем', page: '3' }))
      .flush({ items: [], page: 3, pageSize: 20, hasMore: false, total: 0 });
    await tick();

    const router = TestBed.inject(Router);
    const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);
    const page = fixture.componentInstance as unknown as {
      onShelfQueryChange: (q: string) => void;
      selectTab: (index: number) => void;
    };

    page.onShelfQueryChange('стругацкие');
    expect(navigate).toHaveBeenCalledWith(
      ['/reading'],
      { queryParams: { q: 'стругацкие' }, replaceUrl: true }
    );

    // Между статусными вкладками запрос сохраняется, на остальных — сбрасывается.
    page.selectTab(1);
    expect(navigate).toHaveBeenLastCalledWith(
      ['/reading'],
      { queryParams: { tab: 'want', q: 'лем' }, replaceUrl: false }
    );
    page.selectTab(5);
    expect(navigate).toHaveBeenLastCalledWith(
      ['/reading'],
      { queryParams: { tab: 'history' }, replaceUrl: false }
    );
  });

  it('reloads shelf when q changes in URL', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await flushShelf();

    params$.next(convertToParamMap({ q: 'булгаков' }));
    fixture.detectChanges();
    await tick();
    const request = http.expectOne((r) =>
      isShelfRequest(r.url, { q: 'булгаков', page: '1' })
    );
    request.flush({
      items: [
        {
          status: { publicationId: 'pub-9', status: 'reading' },
          publication: { id: 'pub-9', title: 'Мастер и Маргарита', file: { id: 'file-9', format: 'fb2' } }
        }
      ],
      page: 1,
      pageSize: 20,
      hasMore: false,
      total: 1
    });
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    await tick();
    fixture.detectChanges();

    expect((fixture.nativeElement as HTMLElement).textContent).toContain('Мастер и Маргарита');
  });

  it('does not overwrite offline cache with search results and filters cached rows offline', async () => {
    await setup();
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await flushShelf();
    await tick();

    const cache = TestBed.inject(ReadingCacheService);
    const cachedBefore = await cache.get('user-1', 'reading');
    expect(cachedBefore?.rows).toHaveLength(1);

    params$.next(convertToParamMap({ q: 'булгаков' }));
    fixture.detectChanges();
    await tick();
    http
      .expectOne((r) => isShelfRequest(r.url, { q: 'булгаков' }))
      .flush({
        items: [
          {
            status: { publicationId: 'pub-9', status: 'reading' },
            publication: {
              id: 'pub-9',
              title: 'Мастер и Маргарита',
              file: { id: 'file-9', format: 'fb2' }
            }
          }
        ],
        page: 1,
        pageSize: 20,
        hasMore: false,
        total: 1
      });
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    await tick();
    await tick();

    // Снимок первой страницы полки не подменён результатами поиска.
    const cachedAfter = await cache.get('user-1', 'reading');
    expect(cachedAfter?.rows).toHaveLength(1);
    expect(cachedAfter?.rows[0]?.publication.title).toBe('Война и мир');

    // Офлайн при поиске фильтруется локальный снимок, а не сервер.
    const { NetworkStatus } = await import('@app/services/network-status.service');
    TestBed.inject(NetworkStatus).online.set(false);
    params$.next(convertToParamMap({ q: 'толстой' }));
    fixture.detectChanges();
    await tick();
    await tick();

    const feed = feedOf(fixture) as unknown as { rows: () => { key: string }[]; fromCache: () => boolean };
    expect(feed.fromCache()).toBe(true);
    expect(feed.rows()).toHaveLength(1);

    params$.next(convertToParamMap({ q: 'маргарита' }));
    fixture.detectChanges();
    await tick();
    await tick();
    fixture.detectChanges();
    expect(feed.rows()).toHaveLength(0);
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('reading.emptySearch');
  });

  it('refreshes history quietly and debounces incoming progress sync events', async () => {
    await setup({ tab: 'history' });
    const listeners = new Set<(event: SyncApplyEvent) => void>();
    const syncGateway = TestBed.inject(SyncGateway);
    vi.spyOn(syncGateway, 'onDidApply').mockImplementation((fn: (event: SyncApplyEvent) => void) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    });
    const fixture = TestBed.createComponent(ReadingPage);
    fixture.detectChanges();
    await tick();

    const initialItem = {
      event: { id: 'e1', fileId: 'file-1', endFraction: 0.4, updatedAt: '2026-12-03T20:00:00Z' },
      publication: { id: 'pub-1', title: 'Первая', file: { id: 'file-1', format: 'fb2' } }
    };
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/history')).flush({
      items: [initialItem],
      total: 1
    });
    await tick();
    fixture.detectChanges();
    http.match((r) => r.url.startsWith('/api/v1/publications/cover')).forEach((r) => r.flush(new Blob([])));

    const feed = feedOf(fixture) as unknown as {
      loading: () => boolean;
      rows: () => ReadingRow[];
    };
    expect(feed.rows()[0]?.sessionFraction).toBe(0.4);

    const emit = (entityType: string): void => {
      const event = { userId: 'user-1', entityType, entityId: 'file-1', operation: 'upsert' } as SyncApplyEvent;
      for (const fn of listeners) {
        fn(event);
      }
    };

    vi.useFakeTimers();
    emit('progress');
    emit('status');
    emit('progress');
    await vi.advanceTimersByTimeAsync(LIVE_REFRESH_DEBOUNCE_MS - 50);
    http.expectNone((r) => r.url.startsWith('/api/v1/reading/history'));
    await vi.advanceTimersByTimeAsync(100);
    vi.useRealTimers();
    await tick();

    const quietReq = http.expectOne((r) => r.url.startsWith('/api/v1/reading/history'));
    // Во время тихого обновления скелетон loading не включается.
    expect(feed.loading()).toBe(false);
    quietReq.flush({
      items: [
        {
          event: { id: 'e2', fileId: 'file-2', endFraction: 0.1, updatedAt: '2026-12-04T09:00:00Z' },
          publication: { id: 'pub-2', title: 'Новая сессия', file: { id: 'file-2', format: 'fb2' } }
        },
        { ...initialItem, event: { ...initialItem.event, endFraction: 0.62 } }
      ],
      total: 2
    });
    await tick();
    fixture.detectChanges();
    http.match((r) => r.url.startsWith('/api/v1/publications/cover')).forEach((r) => r.flush(new Blob([])));

    expect(feed.rows().map((row) => row.key)).toEqual(['h:e2', 'h:e1']);
    expect(feed.rows()[1]?.sessionFraction).toBe(0.62);
    expect(feed.loading()).toBe(false);

    // Чужие сущности (например, аннотация) историю не перезапрашивают.
    vi.useFakeTimers();
    emit('annotation');
    await vi.advanceTimersByTimeAsync(LIVE_REFRESH_DEBOUNCE_MS + 100);
    vi.useRealTimers();
    await tick();
    http.expectNone((r) => r.url.startsWith('/api/v1/reading/history'));

    // Отписка при разрушении страницы.
    expect(listeners.size).toBe(1);
    fixture.destroy();
    expect(listeners.size).toBe(0);
  });
});

describe('mergeLiveReadingRows', () => {
  const row = (key: string, fraction?: number): ReadingRow =>
    ({ key, fraction, status: 'reading', publication: { id: key, title: key } }) as ReadingRow;

  it('updates existing rows in place and prepends new ones only when allowed', () => {
    const current = [row('a', 0.1), row('b', 0.2)];
    const incoming = [row('c', 0.3), row('b', 0.9)];

    const top = mergeLiveReadingRows(current, incoming, true);
    expect(top.map((r) => r.key)).toEqual(['c', 'a', 'b']);
    expect(top[2]?.fraction).toBe(0.9);

    const deep = mergeLiveReadingRows(current, incoming, false);
    expect(deep.map((r) => r.key)).toEqual(['a', 'b']);
    expect(deep[1]?.fraction).toBe(0.9);
  });
});
