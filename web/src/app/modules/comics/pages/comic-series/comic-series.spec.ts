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
    expect(primary.textContent).toContain('comics.continueReading');
    // Прогресс в выпусках: один прочитан из двух доступных (частичный не считается).
    expect(fixture.nativeElement.querySelector('.series__progress-text')?.textContent).toContain('comics.progress');

    const issueLinks = fixture.nativeElement.querySelectorAll('.series__issue-link');
    expect(issueLinks.length).toBe(2);
    expect(issueLinks[1].getAttribute('href')).toContain('/read/f2');
    expect(fixture.nativeElement.textContent).toContain('3');
    for (const req of http.match((r) => r.url.startsWith('/api/v1/publications/cover'))) {
      req.flush(new Blob(['img']));
    }
    http.verify();
  });

  it('renders large series in batches and switches the primary action by progress', async () => {
    const params$ = new BehaviorSubject(convertToParamMap({ seriesId: 'series-big' }));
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
            snapshot: { paramMap: convertToParamMap({ seriesId: 'series-big' }), queryParamMap: convertToParamMap({}) },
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
    const issues = Array.from({ length: 30 }, (_, index) => ({
      publication: {
        id: `pub-${index + 1}`,
        title: `Chapter ${index + 1}`,
        comic: { issueKind: 'regular', isSpecial: false, chapter: String(index + 1), pageCount: 20 },
        file: { id: `file-${index + 1}`, format: 'cbz', availability: 'available', size: 1024 }
      },
      progress: { fraction: 0, isRead: false }
    }));
    http.expectOne('/api/v1/comics/series/detail?seriesId=series-big').flush({
      series: { id: 'series-big', name: 'Long Series' },
      issues,
      volumes: [],
      totalPages: 600,
      readPages: 0
    });
    await fixture.whenStable();
    fixture.detectChanges();

    // Без прогресса — «Начать чтение» и только первая порция из 24 выпусков.
    const primary = fixture.nativeElement.querySelector('.series__actions a') as HTMLAnchorElement;
    expect(primary.textContent).toContain('comics.startReading');
    expect(fixture.nativeElement.querySelectorAll('.series__issue').length).toBe(24);

    const moreButton = fixture.nativeElement.querySelector('.series__more button') as HTMLButtonElement;
    moreButton.click();
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelectorAll('.series__issue').length).toBe(30);
    expect(fixture.nativeElement.querySelector('.series__more')).toBeNull();
    // CoverLoader пропускает по 4 запроса обложек одновременно — вычитываем все порции.
    for (let batch = 0; batch < 10; batch++) {
      await tick();
      for (const req of http.match((r) => r.url.startsWith('/api/v1/publications/cover'))) {
        req.flush(new Blob(['img']));
      }
    }
    http.verify();
  });
});
