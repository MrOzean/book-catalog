import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter, Router } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CaretDownOutline,
  CloseCircleFill,
  CloseOutline,
  ColumnWidthOutline,
  DoubleLeftOutline,
  DoubleRightOutline,
  ExclamationCircleFill,
  FilterOutline,
  FlagOutline,
  InfoCircleFill,
  LeftOutline,
  LoadingOutline,
  MinusOutline,
  RightOutline,
  SearchOutline,
  SettingOutline,
  SortAscendingOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { OpenAPI } from '@app/api/generated';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { ComicFeedCache } from '../../comic-feed-cache';
import { ComicsPrefs } from '../../comics-prefs';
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
    view: 'series' | 'issues' = 'series'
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
          CaretDownOutline,
          CloseCircleFill,
          CloseOutline,
          ColumnWidthOutline,
          DoubleLeftOutline,
          DoubleRightOutline,
          ExclamationCircleFill,
          FilterOutline,
          FlagOutline,
          InfoCircleFill,
          LeftOutline,
          LoadingOutline,
          MinusOutline,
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
        }
      ]
    }).compileComponents();

    beforeCreate?.();
    const fixture = TestBed.createComponent(ComicsPage);
    fixture.detectChanges();
    await tick();
    return fixture;
  }

  function flushLibraries(http: HttpTestingController): void {
    const req = http.expectOne('/api/v1/libraries');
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
});
