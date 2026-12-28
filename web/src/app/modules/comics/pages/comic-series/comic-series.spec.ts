import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CaretDownOutline,
  CheckOutline,
  CloseCircleFill,
  CloseOutline,
  DownloadOutline,
  InfoCircleFill,
  LeftOutline,
  LoadingOutline,
  PlusOutline,
  ReadOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { signal } from '@angular/core';

import { OpenAPI } from '@app/api/generated';
import type { DownloadDoc } from '@app/services/books/download-manager.service';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { NetworkStatus } from '@app/services/network-status.service';
import { NzMessageService } from 'ng-zorro-antd/message';
import { AuthStore } from '@app/services/auth/auth-store';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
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
        provideNzIcons([CaretDownOutline, CheckOutline, CloseCircleFill, CloseOutline, DownloadOutline, InfoCircleFill, LeftOutline, LoadingOutline, PlusOutline, ReadOutline]),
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
        provideNzIcons([CaretDownOutline, CheckOutline, CloseCircleFill, CloseOutline, DownloadOutline, InfoCircleFill, LeftOutline, LoadingOutline, PlusOutline, ReadOutline]),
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

  it('offers per-issue save buttons, range selects and tap-tap range selection', async () => {
    const params$ = new BehaviorSubject(convertToParamMap({ seriesId: 'series-dl' }));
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
        provideNzIcons([CaretDownOutline, CheckOutline, CloseCircleFill, CloseOutline, DownloadOutline, InfoCircleFill, LeftOutline, LoadingOutline, PlusOutline, ReadOutline]),
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: { paramMap: convertToParamMap({ seriesId: 'series-dl' }), queryParamMap: convertToParamMap({}) },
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
    const mkIssue = (id: string, number: string | null, size: number, availability = 'available') => ({
      publication: {
        id: `pub-${id}`,
        title: `Chapter ${id}`,
        seriesNumber: number ?? undefined,
        comic: { issueKind: 'regular', isSpecial: false, chapter: id, pageCount: 20 },
        file: { id: `file-${id}`, format: 'cbz', availability, size }
      },
      progress: { fraction: 0, isRead: false }
    });
    http.expectOne('/api/v1/comics/series/detail?seriesId=series-dl').flush({
      series: { id: 'series-dl', name: 'Download Series' },
      issues: [
        mkIssue('1', '1', 100),
        mkIssue('2', '2', 100),
        mkIssue('3', '3', 100),
        mkIssue('3b', '3', 100),
        mkIssue('sp', 'SP1', 100),
        mkIssue('x', '4', 100, 'missing')
      ],
      volumes: [],
      totalPages: 100,
      readPages: 0
    });
    await fixture.whenStable();
    fixture.detectChanges();

    const page = fixture.componentInstance as unknown as {
      rangeOptions: () => Array<{ value: string; label: string }>;
      rangeTargets: () => { count: number; pending: number } | null;
      onRangeFromChange: (v: string | null) => void;
      onRangeToChange: (v: string | null) => void;
      toggleSelecting: () => void;
      selecting: () => boolean;
      toggleIssueSelect: (issue: unknown) => void;
      selected: () => ReadonlySet<string>;
      clearSelection: () => void;
      selectAll: () => void;
      selectionSummary: () => { count: number; pending: number } | null;
      downloadSelected: () => void;
      downloadAllMissing: () => void;
      missingTargets: () => { count: number } | null;
    };

    // Опции диапазона — все доступные выпуски в порядке чтения, метки —
    // названия глав (не числа: у манги главы «A0», «B1.1» и т.п.).
    expect(page.rangeOptions().map((o) => o.value)).toEqual(['file-1', 'file-2', 'file-3', 'file-3b', 'file-sp']);
    expect(page.rangeOptions().every((o) => o.label)).toBe(true);
    // Позиционный диапазон: границы нормализуются («с file-3b по file-2»).
    page.onRangeFromChange('file-3b');
    page.onRangeToChange('file-2');
    expect(page.rangeTargets()).toMatchObject({ count: 3, pending: 3 });

    // Кнопка сохранения на каждой доступной строке, у missing-строки нет.
    expect(fixture.nativeElement.querySelectorAll('bc-save-offline-button').length).toBe(5);

    // Включение режима выбора при заданном диапазоне синхронизирует чекбоксы.
    page.toggleSelecting();
    fixture.detectChanges();
    expect(page.selecting()).toBe(true);
    expect(page.selected().size).toBe(3);
    expect([...page.selected()].sort()).toEqual(['file-2', 'file-3', 'file-3b']);
    expect(fixture.nativeElement.querySelectorAll('.series__issue-row-host--selecting').length).toBe(6);
    // Оверлей выбора только у доступных строк (missing — без оверлея).
    expect(fixture.nativeElement.querySelectorAll('.series__issue-pick').length).toBe(5);

    // Ручной выбор: тап-тап выделяет диапазон «с/по» от якоря.
    page.clearSelection();
    const issues = (fixture.componentInstance as unknown as { detail: () => { issues: unknown[] } }).detail().issues;
    page.toggleIssueSelect(issues[0]);
    expect([...page.selected()]).toEqual(['file-1']);
    page.toggleIssueSelect(issues[3]);
    expect(page.selected().size).toBe(4);
    expect(page.selectionSummary()).toMatchObject({ count: 4, pending: 4 });

    // Смена селектов в режиме выбора снова синхронизирует чекбоксы.
    page.onRangeFromChange('file-1');
    page.onRangeToChange('file-3b');
    expect(page.selected().size).toBe(4);
    expect(page.selected().has('file-sp')).toBe(false);

    // «Скачать выбранные» ставит файлы в очередь и выходит из режима.
    const download = vi.spyOn(TestBed.inject((await import('@app/services/books/download-manager.service')).DownloadManager), 'download')
      .mockResolvedValue(undefined);
    page.downloadSelected();
    expect(download).toHaveBeenCalledTimes(4);
    expect(page.selecting()).toBe(false);

    // «Выбрать все» берёт все доступные выпуски текущего вида, «все
    // недостающие» — же множество (готовых на устройстве нет).
    page.toggleSelecting();
    page.selectAll();
    expect(page.selected().size).toBe(5);
    expect(page.missingTargets()).toMatchObject({ count: 5 });
    download.mockClear();
    page.downloadAllMissing();
    expect(download).toHaveBeenCalledTimes(5);

    // CoverLoader пропускает по 4 запроса обложек одновременно — вычитываем все порции.
    for (let batch = 0; batch < 10; batch++) {
      await tick();
      for (const req of http.match((r) => r.url.startsWith('/api/v1/publications/cover'))) {
        if (!req.cancelled) {
          req.flush(new Blob(['img']));
        }
      }
    }
    http.verify();
  });

  it('renders offline downloaded issues of cached series instead of false 404 and retries online', async () => {
    sessionStorage.clear();
    sessionStorage.setItem('bc:comic-series-name:series-offline', 'Batman');
    const params$ = new BehaviorSubject(convertToParamMap({ seriesId: 'series-offline' }));
    const online = signal(false);
    const doc: DownloadDoc = {
      id: 'user:file-12',
      userId: 'user',
      publicationId: 'pub-12',
      fileId: 'file-12',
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
        provideNzIcons([CaretDownOutline, CheckOutline, CloseCircleFill, CloseOutline, DownloadOutline, InfoCircleFill, LeftOutline, LoadingOutline, PlusOutline, ReadOutline]),
        { provide: NetworkStatus, useValue: { online } },
        {
          provide: DownloadManager,
          useValue: {
            items: signal<DownloadDoc[]>([
              doc,
              { ...doc, id: 'other-doc', publicationId: 'pub-other', fileId: 'file-other', seriesName: 'Superman', title: 'Superman #1' }
            ]),
            ready: vi.fn(async () => undefined),
            download: vi.fn(async () => undefined)
          }
        },
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: { paramMap: convertToParamMap({ seriesId: 'series-offline' }), queryParamMap: convertToParamMap({}) },
            paramMap: params$.asObservable(),
            queryParamMap: new BehaviorSubject(convertToParamMap({})).asObservable()
          }
        }
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(ComicSeriesPage);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const http = TestBed.inject(HttpTestingController);
    http.expectNone((r) => r.url.startsWith('/api/v1/comics/series/detail'));
    expect(fixture.nativeElement.querySelector('nz-result')).toBeNull();
    expect(fixture.nativeElement.textContent).toContain('comics.offlineSeriesUnavailable');
    expect(fixture.nativeElement.textContent).toContain('Batman');
    const cards = fixture.nativeElement.querySelectorAll('bc-publication-card');
    expect(cards.length).toBe(1);
    expect(cards[0].textContent).toContain('Batman #12');

    // Когда сеть появилась — автоповтор загружает серию и кэширует её имя.
    online.set(true);
    fixture.detectChanges();
    await tick();
    const req = http.expectOne('/api/v1/comics/series/detail?seriesId=series-offline');
    req.flush({
      series: { id: 'series-offline', name: 'Batman' },
      issues: [],
      volumes: [],
      totalPages: 0,
      readPages: 0
    });
    await fixture.whenStable();
    fixture.detectChanges();
    expect(sessionStorage.getItem('bc:comic-series-name:series-offline')).toBe('Batman');
    expect(fixture.nativeElement.querySelector('nz-result')).toBeNull();
    http.verify();
  });

  it('sets explicit series status locally and marks all issues read via bulk endpoint then reloads detail', async () => {
    const params$ = new BehaviorSubject(convertToParamMap({ seriesId: 'series-status-1' }));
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
        provideNzIcons([CaretDownOutline, CheckOutline, CloseCircleFill, CloseOutline, DownloadOutline, InfoCircleFill, LeftOutline, LoadingOutline, PlusOutline, ReadOutline]),
        {
          provide: ActivatedRoute,
          useValue: {
            snapshot: { paramMap: convertToParamMap({ seriesId: 'series-status-1' }), queryParamMap: convertToParamMap({}) },
            paramMap: params$.asObservable(),
            queryParamMap: new BehaviorSubject(convertToParamMap({})).asObservable()
          }
        }
      ]
    }).compileComponents();

    const auth = TestBed.inject(AuthStore);
    auth.applyUser({
      id: '11111111-1111-1111-1111-111111111111',
      login: 'reader',
      role: 'reader',
      createdAt: '2026-11-01T10:00:00Z',
      updatedAt: '2026-11-01T10:00:00Z',
    });
    auth.state.set('authenticated');
    vi.spyOn(TestBed.inject(SyncGateway), 'syncNow').mockResolvedValue(undefined);

    const fixture = TestBed.createComponent(ComicSeriesPage);
    fixture.detectChanges();
    await tick();

    const http = TestBed.inject(HttpTestingController);
    const detailPayload = (read: boolean) => ({
      series: { id: 'series-status-1', name: 'Status Series', coverFileId: 'cover-file' },
      issues: [
        {
          publication: {
            id: 'pub-1',
            title: 'Chapter 1',
            comic: { issueKind: 'regular', isSpecial: false, chapter: '1', pageCount: 20 },
            file: { id: 'f1', format: 'cbz', availability: 'available', size: 1024 }
          },
          progress: { fraction: read ? 1 : 0, isRead: read }
        },
        {
          publication: {
            id: 'pub-2',
            title: 'Chapter 2',
            comic: { issueKind: 'regular', isSpecial: false, chapter: '2', pageCount: 18 },
            file: { id: 'f2', format: 'cbz', availability: 'available', size: 1024 }
          },
          progress: { fraction: read ? 1 : 0, isRead: read }
        }
      ],
      volumes: [],
      totalPages: 38,
      readPages: read ? 38 : 0,
      nextUnreadFileId: read ? undefined : 'f1'
    });
    http.expectOne('/api/v1/comics/series/detail?seriesId=series-status-1').flush(detailPayload(false));
    await fixture.whenStable();
    fixture.detectChanges();

    const page = fixture.componentInstance as unknown as {
      setSeriesStatus: (raw: string) => Promise<void>;
      markAllIssuesRead: () => Promise<void>;
      currentSeriesStatus: () => string;
      markingAllRead: () => boolean;
    };
    expect(fixture.nativeElement.querySelector('.series__series-tools bc-radio-group')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('.series__series-tools bc-confirm')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('.series__series-tools bc-add-to-shelf')).not.toBeNull();

    await page.setSeriesStatus('reading');
    expect(page.currentSeriesStatus()).toBe('reading');

    const messages = TestBed.inject(NzMessageService);
    const successSpy = vi.spyOn(messages, 'success').mockReturnValue({} as never);
    const errorSpy = vi.spyOn(messages, 'error').mockReturnValue({} as never);

    const bulk = page.markAllIssuesRead();
    expect(page.markingAllRead()).toBe(true);
    await tick();
    const bulkReq = http.expectOne('/api/v1/reading/series/issues/status');
    expect(bulkReq.request.method).toBe('POST');
    expect(JSON.parse(bulkReq.request.body as string)).toEqual({
      seriesId: 'series-status-1',
      status: 'done',
    });
    bulkReq.flush({ updated: 2 });
    await bulk;
    await tick();

    // После успешного массового отмечания карточка серии перезагружается.
    http.expectOne('/api/v1/comics/series/detail?seriesId=series-status-1').flush(detailPayload(true));
    await fixture.whenStable();
    fixture.detectChanges();
    expect(page.markingAllRead()).toBe(false);
    expect(successSpy).toHaveBeenCalledTimes(1);
    // Явный статус серии массовая операция не меняет.
    expect(page.currentSeriesStatus()).toBe('reading');

    // Ошибка массовой операции показывает toast и сбрасывает busy.
    const failedBulk = page.markAllIssuesRead();
    await tick();
    http.expectOne('/api/v1/reading/series/issues/status').flush({ error: 'boom' }, { status: 500, statusText: 'Error' });
    await failedBulk;
    expect(page.markingAllRead()).toBe(false);
    expect(errorSpy).toHaveBeenCalledTimes(1);

    for (let batch = 0; batch < 5; batch++) {
      await tick();
      for (const req of http.match((r) => r.url.startsWith('/api/v1/publications/cover'))) {
        if (!req.cancelled) req.flush(new Blob(['img']));
      }
    }
    http.verify();
  });
});
