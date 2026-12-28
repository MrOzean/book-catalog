import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter, Router } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  AppstoreOutline,
  BankOutline,
  CaretDownOutline,
  CheckOutline,
  CloseCircleFill,
  CloseOutline,
  ColumnWidthOutline,
  DoubleLeftOutline,
  DoubleRightOutline,
  ExclamationCircleFill,
  FilterOutline,
  FlagOutline,
  FolderOpenOutline,
  InfoCircleFill,
  LeftOutline,
  LoadingOutline,
  MinusOutline,
  QuestionCircleOutline,
  ReadOutline,
  RightOutline,
  SearchOutline,
  SettingOutline,
  SortAscendingOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { signal, type Provider } from '@angular/core';

import { OpenAPI } from '@app/api/generated';
import type { DownloadDoc } from '@app/services/books/download-manager.service';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { DeviceService } from '@app/services/device/device.service';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { NetworkStatus } from '@app/services/network-status.service';
import { ComicFeedCache } from '../../comic-feed-cache';
import { ComicsPrefs } from '../../comics-prefs';
import { ComicToolbar } from '../../components/comic-toolbar/comic-toolbar';
import { ComicsPage } from './comics';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('ComicsPage', () => {
  let params$: BehaviorSubject<ReturnType<typeof convertToParamMap>>;

  beforeEach(() => {
    resetLocalCollectionsForTests();
    OpenAPI.BASE = '';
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
  });

  async function setup(
    initialParams: Record<string, string> = {},
    beforeCreate?: () => void,
    view: 'series' | 'issues' = 'series',
    extraProviders: Provider[] = []
  ): Promise<ComponentFixture<ComicsPage>> {
    params$ = new BehaviorSubject(convertToParamMap(initialParams));
    await TestBed.configureTestingModule({
      imports: [
        ComicsPage,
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
        provideNzI18n(ru_RU),
        provideNzIcons([
          AppstoreOutline,
          BankOutline,
          CaretDownOutline,
          CheckOutline,
          CloseCircleFill,
          CloseOutline,
          ColumnWidthOutline,
          DoubleLeftOutline,
          DoubleRightOutline,
          ExclamationCircleFill,
          FilterOutline,
          FlagOutline,
          FolderOpenOutline,
          InfoCircleFill,
          LeftOutline,
          LoadingOutline,
          MinusOutline,
          QuestionCircleOutline,
          ReadOutline,
          RightOutline,
          SearchOutline,
          SettingOutline,
          SortAscendingOutline
        ]),
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: { data: { view }, queryParamMap: convertToParamMap(initialParams) },
            queryParamMap: params$.asObservable()
          }
        },
        ...extraProviders
      ]
    }).compileComponents();

    beforeCreate?.();
    const fixture = TestBed.createComponent(ComicsPage);
    fixture.detectChanges();
    await tick();
    return fixture;
  }

  function flushLibraries(http: HttpTestingController): void {
    const req = http.expectOne((r) => r.url === '/api/v1/libraries?kind=comics');
    req.flush({ items: [{ id: 'lib-1', name: 'Comics', kind: 'comics' }] });
  }

  it('loads the series grid with medium filter and covers', async () => {
    const fixture = await setup({ publisher: 'Marvel', medium: 'comic' });
    const http = TestBed.inject(HttpTestingController);

    flushLibraries(http);
    const list = http.expectOne(
      (req) => req.url.startsWith('/api/v1/comics/series') && req.url.includes('medium=comic')
    );
    expect(list.request.url).toContain('publisher=Marvel');
    list.flush({
      items: [{ id: 'series-1', name: 'Punisher', sortName: 'punisher', coverFileId: 'file-1', medium: 'comic' }],
      total: 1,
      page: 1,
      pageSize: 36,
      hasMore: false
    });
    await fixture.whenStable();
    fixture.detectChanges();

    const links = fixture.nativeElement.querySelectorAll('.series-card');
    expect(links.length).toBe(1);
    expect(links[0].textContent).toContain('Punisher');
    expect(links[0].getAttribute('href')).toContain('/comics/series/series-1');
    http.expectOne('/api/v1/publications/cover?fileId=file-1').flush(new Blob(['img']));
    http.verify();
  });

  it('renders issue cards instead of empty state when browse response omits total', async () => {
    const fixture = await setup({}, undefined, 'issues');
    const http = TestBed.inject(HttpTestingController);

    flushLibraries(http);
    const list = http.expectOne((req) => req.url.startsWith('/api/v1/comics/issues'));
    list.flush({
      items: [
        { id: 'pub-1', title: 'Batman #1', file: { id: 'file-1', format: 'cbr', availability: 'available' } },
        { id: 'pub-2', title: 'Batman #2', file: { id: 'file-2', format: 'cbr', availability: 'available' } }
      ],
      page: 1,
      pageSize: 36,
      hasMore: true
    });
    await fixture.whenStable();
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('nz-empty')).toBeNull();
    expect(host.querySelectorAll('bc-publication-card').length).toBe(2);
    expect(fixture.componentInstance['total']()).toBe(37);
    http.match((r) => r.url.startsWith('/api/v1/publications/cover')).forEach((req) => req.flush(new Blob(['img'])));
    http.match('/api/v1/genres').forEach((req) => req.flush({ languages: ['ru'], groups: [] }));
    http.verify();
  });

  it('loads the issues view via /api/v1/comics/issues', async () => {
    const fixture = await setup({ medium: 'manga', readingStatus: 'reading', hideRead: 'true' }, undefined, 'issues');
    const http = TestBed.inject(HttpTestingController);

    flushLibraries(http);
    const list = http.expectOne(
      (req) => req.url.startsWith('/api/v1/comics/issues') && req.url.includes('medium=manga')
    );
    expect(list.request.url).toContain('hideRead=true');
    expect(list.request.url).toContain('readingStatus=reading');
    list.flush({
      items: [
        {
          id: 'pub-1',
          title: 'One Piece #1',
          sortTitle: 'one piece #1',
          seriesName: 'One Piece',
          comic: { issueKind: 'regular', medium: 'manga' },
          file: { id: 'file-1', format: 'cbz', availability: 'available' }
        }
      ],
      total: 1,
      page: 1,
      pageSize: 36,
      hasMore: false
    });
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelectorAll('bc-publication-card').length).toBe(1);
    http.expectOne('/api/v1/publications/cover?fileId=file-1').flush(new Blob(['img']));
    http.expectOne('/api/v1/genres').flush({ languages: ['ru'], groups: [] });
    http.verify();
  });

  it('updates the URL when the search or filters change', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);
    http.expectOne((req) => req.url.startsWith('/api/v1/comics/series')).flush({
      items: [],
      total: 0,
      page: 1,
      pageSize: 36,
      hasMore: false
    });
    await fixture.whenStable();

    const router = TestBed.inject(Router);
    const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);
    const page = fixture.componentInstance as unknown as {
      onSearch: (value: string) => void;
      onMediumChange: (value: '' | 'comic' | 'manga') => void;
    };
    page.onSearch('batman');
    expect(navigate).toHaveBeenLastCalledWith(
      [],
      expect.objectContaining({ queryParams: { search: 'batman' } })
    );
    page.onMediumChange('manga');
    expect(navigate).toHaveBeenLastCalledWith(
      [],
      expect.objectContaining({ queryParams: { medium: 'manga' } })
    );
    http.verify();
  });

  it('accumulates series pages in infinite scroll mode', async () => {
    const fixture = await setup({}, () => TestBed.inject(ComicsPrefs).setInfiniteScroll(true));
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);
    http.expectOne((req) => req.url.startsWith('/api/v1/comics/series')).flush({
      items: [{ id: 'series-1', name: 'Punisher', sortName: 'punisher', medium: 'comic' }],
      total: 2,
      page: 1,
      pageSize: 36,
      hasMore: true
    });
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelectorAll('.series-card').length).toBe(1);

    const page = fixture.componentInstance as unknown as { loadMore: () => void };
    page.loadMore();
    await tick();
    const next = http.expectOne((req) => req.url.startsWith('/api/v1/comics/series') && req.url.includes('page=2'));
    next.flush({
      items: [{ id: 'series-2', name: 'Batman', sortName: 'batman', medium: 'comic' }],
      total: 2,
      page: 2,
      pageSize: 36,
      hasMore: false
    });
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelectorAll('.series-card').length).toBe(2);
    expect(fixture.nativeElement.querySelector('.results__pagination')).toBeNull();
    http.verify();
  });

  it('renders boolean and reading status chips without raw ": true" or missing i18n keys', async () => {
    const fixture = await setup({ hideRead: 'true', readingStatus: 'want', specialOnly: 'true' }, undefined, 'issues');
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);
    http.expectOne((req) => req.url.startsWith('/api/v1/comics/issues')).flush({
      items: [],
      total: 0,
      page: 1,
      pageSize: 36,
      hasMore: false
    });
    await fixture.whenStable();
    fixture.detectChanges();

    const page = fixture.componentInstance as unknown as {
      chips: () => Array<{ id: string; labelKey: string; value: string; valueKey?: string }>;
    };
    const chips = page.chips();
    expect(chips.find((chip) => chip.id === 'hideRead')).toEqual({
      id: 'hideRead',
      labelKey: 'filter.hideRead',
      value: ''
    });
    expect(chips.find((chip) => chip.id === 'specialOnly')?.value).toBe('');
    expect(chips.find((chip) => chip.id === 'readingStatus:want')?.valueKey).toBe('reading.status.want');
    http.verify();
  });

  it('switches to compact card layout from the panel settings drawer', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);
    http.expectOne((req) => req.url.startsWith('/api/v1/comics/series')).flush({
      items: [{ id: 'series-1', name: 'Punisher', sortName: 'punisher', medium: 'comic' }],
      total: 1,
      page: 1,
      pageSize: 36,
      hasMore: false
    });
    await fixture.whenStable();

    const prefs = TestBed.inject(ComicsPrefs);
    prefs.setCardLayout('compact');
    prefs.setCompactPanel(true);
    fixture.detectChanges();
    await fixture.whenStable();

    expect(fixture.nativeElement.querySelector('.toolbar--compact')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('.results__grid--compact')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('.series-card--compact')).not.toBeNull();
    http.verify();
  });

  it('shows credit quick filters on the toolbar and sends them to the issues API', async () => {
    const fixture = await setup(
      { writer: 'Alan Moore' },
      () => TestBed.inject(ComicsPrefs).setQuickFilters(['medium', 'writer', 'specialOnly']),
      'issues'
    );
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);
    http.expectOne((req) => req.url.startsWith('/api/v1/comics/issues') && decodeURIComponent(req.url).includes('writer=Alan Moore')).flush({
      items: [],
      total: 0,
      page: 1,
      pageSize: 36,
      hasMore: false
    });
    const top = http.expectOne((req) => req.url.startsWith('/api/v1/comics/filters'));
    expect(top.request.url).toContain('field=comicWriters');
    top.flush({ items: [] });
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.toolbar bc-suggest-input')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('.toolbar .ant-checkbox-wrapper')).not.toBeNull();
    http.verify();
  });

  it('restores saved filters and scroll position from the in-memory feed cache without network', async () => {
    vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined);
    const queryKey = JSON.stringify({
      view: 'series',
      search: '',
      libraryId: '',
      medium: 'manga',
      group: 'none',
      folder: '',
      includeSubfolders: false,
      emptyPublisher: false,
      publishers: [],
      imprints: [],
      ageRatings: [],
      comicFormats: [],
      storyArcs: [],
      characters: [],
      teams: [],
      locations: [],
      writers: [],
      artists: [],
      inkers: [],
      colorists: [],
      letterers: [],
      editors: [],
      translators: [],
      issueKinds: [],
      readingDirections: [],
      specialOnly: false,
      yearMin: 0,
      yearMax: 0,
      hideRead: false,
      readingStatuses: [],
      seriesStatus: '',
      sort: '',
      order: 'asc',
      page: 0
    });
    localStorage.setItem(
      'bookcatalog.viewState.guest',
      JSON.stringify({ 'comics:series': { query: { medium: 'manga' }, scrollY: 320 } })
    );
    const navigate = vi.spyOn(Router.prototype, 'navigate').mockResolvedValue(true);

    const fixture = await setup({}, () => {
      TestBed.inject(ComicFeedCache).putPage('series', queryKey, 1, {
        items: [{ id: 'series-1', name: 'Berserk', sortName: 'berserk', medium: 'manga' }],
        total: 1,
        page: 1,
        pageSize: 36,
        hasMore: false
      });
    });
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);
    http.expectNone((req) => req.url.startsWith('/api/v1/comics/series'));
    await fixture.whenStable();

    expect(navigate).toHaveBeenCalledWith(
      [],
      expect.objectContaining({ queryParams: { medium: 'manga' }, replaceUrl: true })
    );
    expect(fixture.nativeElement.querySelector('.series-card')?.textContent).toContain('Berserk');
    await tick();
    expect(window.scrollTo).toHaveBeenCalledWith(0, 320);
    http.verify();
  });

  it('shows comics libraries at folder root and navigates into the selected library', async () => {
    const fixture = await setup({ group: 'folder' });
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);

    const rootReq = http.expectOne((req) => req.url.startsWith('/api/v1/comics/folders'));
    expect(rootReq.request.url).not.toContain('libraryId=');
    rootReq.flush({
      libraries: [{ libraryId: 'lib-1', name: 'Comics', parserProfile: 'comic', seriesCount: 2, folderCount: 1 }],
      parent: '',
      folders: [],
      series: { items: [], page: 1, pageSize: 36, total: 0, hasMore: false }
    });
    await fixture.whenStable();
    fixture.detectChanges();

    const libCard = fixture.nativeElement.querySelector('.hierarchy-card') as HTMLButtonElement;
    expect(libCard.textContent).toContain('Comics');
    expect(libCard.querySelector('nz-tag')?.textContent).toContain('admin.libraries.profile.comic');
    expect(fixture.nativeElement.querySelector('.results__grid')).toBeNull();

    const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    libCard.click();
    expect(navigate).toHaveBeenCalledWith(
      [],
      expect.objectContaining({ queryParams: { group: 'folder', libraryId: 'lib-1' } })
    );
    http.verify();
  });

  it('shows folder cards with subfolder toggle and series inside a folder', async () => {
    const fixture = await setup({ group: 'folder', libraryId: 'lib-1', folder: 'DC' });
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);

    const dcReq = http.expectOne((req) => req.url.startsWith('/api/v1/comics/folders'));
    expect(dcReq.request.url).toContain('libraryId=lib-1');
    expect(dcReq.request.url).toContain('parent=DC');
    expect(dcReq.request.url).not.toContain('includeSubfolders=true');
    dcReq.flush({
      parent: 'DC',
      folders: [{ path: 'DC/Batman', name: 'Batman', seriesCount: 1, issuesCount: 2, coverFileId: 'file-b' }],
      series: {
        items: [{ id: 'series-batman', name: 'Batman', sortName: 'batman', folderPath: 'DC/Batman', publisher: 'DC' }],
        page: 1,
        pageSize: 36,
        total: 1,
        hasMore: false
      }
    });
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.hierarchy__current')?.textContent).toContain('DC');
    expect(fixture.nativeElement.querySelector('.hierarchy-card__title')?.textContent).toContain('Batman');
    expect(fixture.nativeElement.querySelector('.series-card')?.textContent).toContain('Batman');
    http.expectOne('/api/v1/publications/cover?fileId=file-b').flush(new Blob(['img']));

    const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    const checkbox = fixture.nativeElement.querySelector('.hierarchy__toggle input') as HTMLInputElement;
    checkbox.click();
    await tick();
    expect(navigate).toHaveBeenCalledWith(
      [],
      expect.objectContaining({
        queryParams: expect.objectContaining({ group: 'folder', libraryId: 'lib-1', folder: 'DC', includeSubfolders: 'true' })
      })
    );
    http.verify();
  });

  it('renders grouping as a button with modal on mobile compact panel', async () => {
    TestBed.overrideComponent(ComicToolbar, {
      set: {
        providers: [{ provide: DeviceService, useValue: { id: 'dev-1', formFactor: 'mobile', touch: true } }]
      }
    });
    const fixture = await setup({}, () => TestBed.inject(ComicsPrefs).setCompactPanel(true));
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);
    http.expectOne((req) => req.url.startsWith('/api/v1/comics/series')).flush({
      items: [],
      total: 0,
      page: 1,
      pageSize: 36,
      hasMore: false
    });
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.toolbar__group')).toBeNull();
    const btn = fixture.nativeElement.querySelector('.toolbar__group-btn') as HTMLButtonElement;
    expect(btn).not.toBeNull();

    const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    btn.click();
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const options = document.querySelectorAll<HTMLButtonElement>('.ant-modal .toolbar__sort-list button');
    expect(options.length).toBe(3);
    options[1].click();
    await tick();
    expect(navigate).toHaveBeenCalledWith(
      [],
      expect.objectContaining({ queryParams: { group: 'folder' } })
    );
    http.verify();
  });

  it('lists publishers and loads exact publisher series on selection', async () => {
    const fixture = await setup({ group: 'publisher' });
    const http = TestBed.inject(HttpTestingController);
    flushLibraries(http);

    const pubReq = http.expectOne('/api/v1/comics/publishers');
    pubReq.flush({
      items: [
        { name: 'Marvel', seriesCount: 1, issuesCount: 4, coverFileId: 'file-m' },
        { name: '', seriesCount: 2, issuesCount: 5 }
      ]
    });
    await fixture.whenStable();
    fixture.detectChanges();

    const cards = fixture.nativeElement.querySelectorAll('.hierarchy-card');
    expect(cards.length).toBe(2);
    expect(cards[1].textContent).toContain('comics.group.emptyPublisher');
    http.expectOne('/api/v1/publications/cover?fileId=file-m').flush(new Blob(['img']));

    const router = TestBed.inject(Router);
    const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);
    (cards[0] as HTMLButtonElement).click();
    expect(navigate).toHaveBeenCalledWith(
      [],
      expect.objectContaining({ queryParams: { group: 'publisher', publisher: ['Marvel'] } })
    );
    navigate.mockRestore();

    params$.next(convertToParamMap({ group: 'publisher', publisher: 'Marvel' }));
    await tick();
    const seriesReq = http.expectOne((req) => req.url.startsWith('/api/v1/comics/series'));
    expect(seriesReq.request.url).toContain('publisherExact=Marvel');
    expect(seriesReq.request.url).not.toContain('publisher=');
    seriesReq.flush({
      items: [{ id: 'series-1', name: 'Punisher', sortName: 'punisher', publisher: 'Marvel' }],
      total: 1,
      page: 1,
      pageSize: 36,
      hasMore: false
    });
    await fixture.whenStable();
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.hierarchy__current')?.textContent).toContain('Marvel');
    expect(fixture.nativeElement.querySelector('.series-card')?.textContent).toContain('Punisher');
    http.verify();
  });

  it('shows downloaded comic issues offline filtered by search and makes no list requests', async () => {
    const readyComic: DownloadDoc = {
      id: 'user:file-cb1',
      userId: 'user',
      publicationId: 'pub-cb1',
      fileId: 'file-cb1',
      format: 'cbz',
      localFormat: 'cbz',
      title: 'Batman #12',
      authors: [],
      language: 'en',
      genres: [],
      annotation: '',
      state: 'ready',
      origin: 'explicit',
      kind: 'comics',
      seriesName: 'Batman',
      seriesNumber: '12',
      bytesTotal: 1024,
      bytesReceived: 1024,
      createdAt: '2026-01-01T00:00:00Z',
      updatedAt: '2026-01-01T00:00:00Z'
    };
    const online = signal(false);
    const fixture = await setup({ search: 'batman' }, undefined, 'series', [
      { provide: NetworkStatus, useValue: { online } },
      {
        provide: DownloadManager,
        useValue: {
          items: signal<DownloadDoc[]>([
            readyComic,
            { ...readyComic, id: 'other', publicationId: 'pub-other', fileId: 'file-other', title: 'Superman #1', seriesName: 'Superman' },
            { ...readyComic, id: 'pending', publicationId: 'pub-pending', fileId: 'file-pending', state: 'downloading' }
          ]),
          ready: vi.fn(async () => undefined)
        }
      }
    ]);
    const http = TestBed.inject(HttpTestingController);
    // Офлайн фасетка библиотек и списки комиксов не шлют HTTP-запросов.
    http.expectNone((r) => r.url.startsWith('/api/v1/libraries'));
    http.expectNone((r) => r.url.startsWith('/api/v1/comics/series'));
    http.expectNone((r) => r.url.startsWith('/api/v1/comics/issues'));
    await fixture.whenStable();
    fixture.detectChanges();

    const cards = fixture.nativeElement.querySelectorAll('bc-publication-card');
    expect(cards.length).toBe(1);
    expect(cards[0].textContent).toContain('Batman #12');
    expect(cards[0].textContent).toContain('Batman');

    online.set(true);
    fixture.detectChanges();
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/comics/series')).flush({ items: [], total: 0, page: 1, pageSize: 36, hasMore: false });
    http.verify();
  });
});
