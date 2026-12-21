import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CaretDownOutline,
  CloseCircleFill,
  InfoCircleFill,
  LeftOutline,
  LoadingOutline,
  ReadOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { OpenAPI } from '@app/api/generated';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { ComicSeriesPage } from './comic-series';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('ComicSeriesPage', () => {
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

  it('renders the reading order, progress and the continue-reading link', async () => {
    const params$ = new BehaviorSubject(convertToParamMap({ seriesId: 'series-1' }));
    await TestBed.configureTestingModule({
      imports: [
        ComicSeriesPage,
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
        provideNzIcons([CaretDownOutline, CloseCircleFill, InfoCircleFill, LeftOutline, LoadingOutline, ReadOutline]),
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: { paramMap: convertToParamMap({ seriesId: 'series-1' }), queryParamMap: convertToParamMap({}) },
            paramMap: params$.asObservable(),
            queryParamMap: new BehaviorSubject(convertToParamMap({})).asObservable()
          }
        }
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(ComicSeriesPage);
    fixture.detectChanges();
    await tick();

    const http = TestBed.inject(HttpTestingController);
    http.expectOne('/api/v1/comics/series/detail?seriesId=series-1').flush({
      series: { id: 'series-1', name: 'Onepunch-Man', sortName: 'onepunch', coverFileId: 'f1' },
      issues: [
        {
          publication: {
            id: 'pub-1',
            title: 'Chapter 1',
            comic: { issueKind: 'regular', isSpecial: false, chapter: '1', pageCount: 20 },
            file: { id: 'f1', format: 'cbz', availability: 'available', size: 1024 }
          },
          progress: { fraction: 1, isRead: true }
        },
        {
          publication: {
            id: 'pub-2',
            title: 'Chapter 2',
            comic: { issueKind: 'regular', isSpecial: false, chapter: '2', pageCount: 18 },
            file: { id: 'f2', format: 'cbr', availability: 'available', size: 2048 }
          },
          progress: { fraction: 0.25, isRead: false }
        }
      ],
      volumes: [],
      missingIssues: ['3'],
      totalPages: 38,
      readPages: 20,
      nextUnreadFileId: 'f2'
    });
    await fixture.whenStable();
    fixture.detectChanges();

    const primary = fixture.nativeElement.querySelector('.series__actions a') as HTMLAnchorElement;
    expect(primary.getAttribute('href')).toContain('/read/f2?format=cbr&publication=pub-2');

    const issueLinks = fixture.nativeElement.querySelectorAll('.series__issue-link');
    expect(issueLinks.length).toBe(2);
    expect(issueLinks[1].getAttribute('href')).toContain('/read/f2');
    expect(fixture.nativeElement.textContent).toContain('3');
    for (const req of http.match((r) => r.url.startsWith('/api/v1/publications/cover'))) {
      req.flush(new Blob(['img']));
    }
    http.verify();
  });
});
