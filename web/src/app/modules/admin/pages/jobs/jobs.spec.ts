import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, ParamMap, Router, convertToParamMap, provideRouter } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { CloseOutline, ColumnHeightOutline, FilterOutline, ReloadOutline, StopOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import type { jobs_Job } from '@app/api/generated/models/jobs_Job';
import { NetworkStatus } from '@app/services/network-status.service';
import { AdminJobsPage, parseJobsFilters } from './jobs';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const SUCCEEDED_IMPORT: jobs_Job = {
  id: 'job-1',
  kind: 'library.import',
  status: 'succeeded',
  libraryId: 'lib-1',
  createdAt: '2026-11-25T10:00:00Z',
  finishedAt: '2026-11-25T10:05:00Z'
};

const RUNNING_REINDEX: jobs_Job = {
  id: 'job-2',
  kind: 'search.reindex',
  status: 'running',
  libraryId: 'lib-1',
  createdAt: '2026-11-25T11:00:00Z'
};

const RUNNING_IMPORT: jobs_Job = {
  id: 'job-3',
  kind: 'library.import',
  status: 'running',
  libraryId: 'lib-1',
  createdAt: '2026-11-25T12:00:00Z'
};

describe('parseJobsFilters', () => {
  it('parses known values and drops garbage', () => {
    expect(parseJobsFilters(convertToParamMap({ status: 'running', kind: 'search.reindex', libraryId: 'lib-1' }))).toEqual({
      status: 'running',
      kind: 'search.reindex',
      libraryId: 'lib-1'
    });
    expect(parseJobsFilters(convertToParamMap({ kind: 'library.enrich' }))).toEqual({
      status: '',
      kind: 'library.enrich',
      libraryId: ''
    });
    expect(parseJobsFilters(convertToParamMap({ status: 'nope', kind: 'nope' }))).toEqual({
      status: '',
      kind: '',
      libraryId: ''
    });
  });
});

describe('AdminJobsPage', () => {
  let params$: BehaviorSubject<ParamMap>;

  beforeEach(() => {
    // Изолируем снимки ViewState между тестами: иначе сохранённые фильтры
    // прошлого теста восстанавливаются в следующем как query-параметры.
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

  async function setup(initialParams: Record<string, string> = {}) {
    OpenAPI.BASE = '';
    params$ = new BehaviorSubject(convertToParamMap(initialParams));

    await TestBed.configureTestingModule({
      imports: [
        AdminJobsPage,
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
        provideNzIcons([CloseOutline, ColumnHeightOutline, FilterOutline, ReloadOutline, StopOutline]),
        { provide: ActivatedRoute, useValue: { queryParamMap: params$.asObservable() } }
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(AdminJobsPage);
    await fixture.whenStable();
    return fixture;
  }

  function flushInitial(http: HttpTestingController, jobs: jobs_Job[]): void {
    http
      .expectOne((r) => r.url === '/api/v1/libraries' && r.method === 'GET')
      .flush({ items: [{ id: 'lib-1', name: 'Flibusta' }] });
    http.expectOne((r) => r.url.startsWith('/api/v1/jobs?') && r.method === 'GET').flush({ items: jobs });
  }

  it('loads jobs with library names and does not poll when nothing is active', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    flushInitial(http, [SUCCEEDED_IMPORT]);
    await tick();
    fixture.detectChanges();

    const page = fixture.componentInstance;
    expect(page['jobs']()).toEqual([SUCCEEDED_IMPORT]);
    expect(page['libraryLabel'](SUCCEEDED_IMPORT)).toBe('Flibusta');
    expect((fixture.nativeElement as HTMLElement).textContent).toContain('Flibusta');
    // Завершённых задач не опрашиваем повторно: http.verify() упал бы на следующем запросе.
    fixture.destroy();
    http.verify();
  });

  it('passes URL filters to the API and shows chips', async () => {
    const fixture = await setup({ status: 'succeeded', libraryId: 'lib-1' });
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne((r) => r.url === '/api/v1/libraries' && r.method === 'GET').flush({
      items: [{ id: 'lib-1', name: 'Flibusta' }]
    });
    const jobsRequest = http.expectOne((r) => r.url.startsWith('/api/v1/jobs?') && r.method === 'GET');
    expect(jobsRequest.request.url).toContain('status=succeeded');
    expect(jobsRequest.request.url).toContain('libraryId=lib-1');
    jobsRequest.flush({ items: [SUCCEEDED_IMPORT] });
    await tick();
    fixture.detectChanges();

    const page = fixture.componentInstance;
    expect(page['chips']().map((chip) => chip.id)).toEqual(['status', 'libraryId']);
    expect(page['chips']()[1].value).toBe('Flibusta');
    expect((fixture.nativeElement as HTMLElement).querySelectorAll('nz-tag[nzmode="closeable"], .ant-tag-closeable').length)
      .toBeGreaterThan(0);
    fixture.destroy();
    http.verify();
  });

  it('applies the draft via router navigation', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    const router = TestBed.inject(Router);
    const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);

    await tick();
    flushInitial(http, []);
    await tick();

    const page = fixture.componentInstance;
    page['syncDraft']();
    page['draft'].status = 'failed';
    page['draft'].kind = 'search.reindex';
    page['applyFilters']();

    expect(navigate).toHaveBeenCalledWith([], {
      relativeTo: expect.anything(),
      queryParams: { status: 'failed', kind: 'search.reindex', libraryId: null },
      queryParamsHandling: 'merge'
    });
    fixture.destroy();
    http.verify();
  });

  it('removes a single filter from the URL', async () => {
    const fixture = await setup({ status: 'failed' });
    const http = TestBed.inject(HttpTestingController);
    const router = TestBed.inject(Router);
    const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);

    await tick();
    http.expectOne((r) => r.url === '/api/v1/libraries' && r.method === 'GET').flush({ items: [] });
    http.expectOne((r) => r.url.startsWith('/api/v1/jobs?')).flush({ items: [] });
    await tick();

    fixture.componentInstance['removeFilter']('status');

    expect(navigate).toHaveBeenCalledWith([], {
      relativeTo: expect.anything(),
      queryParams: { status: null },
      queryParamsHandling: 'merge'
    });
    fixture.destroy();
    http.verify();
  });

  it('cancels a running job and applies the returned status', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    flushInitial(http, [RUNNING_REINDEX]);
    await tick();

    fixture.componentInstance['cancel'](RUNNING_REINDEX);
    await tick();
    const cancel = http.expectOne((r) => r.url === '/api/v1/jobs/cancel' && r.method === 'POST');
    expect(JSON.parse(cancel.request.body as string)).toEqual({ jobId: 'job-2' });
    cancel.flush({ ...RUNNING_REINDEX, status: 'canceled' });
    await tick();

    expect(fixture.componentInstance['jobs']()[0].status).toBe('canceled');
    fixture.destroy();
    http.verify();
  });

  it('merges live import counters for a running import', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    flushInitial(http, [RUNNING_IMPORT]);
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/import/status')).flush({
      items: [
        { libraryId: 'lib-1', status: 'staging', startedAt: '2026-11-25T12:00:00Z', importedCount: 4200, skippedCount: 10, issueCount: 3 }
      ]
    });
    await tick();

    const progress = fixture.componentInstance['progressOf'](RUNNING_IMPORT);
    expect(progress?.importedCount).toBe(4200);
    expect(progress?.issueCount).toBe(3);
    expect(fixture.componentInstance['progressOf'](SUCCEEDED_IMPORT)).toBeNull();
    fixture.destroy();
    http.verify();
  });

  it('blocks cancelling a job while offline', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    flushInitial(http, [RUNNING_REINDEX]);
    await tick();

    const network = TestBed.inject(NetworkStatus);
    const wasOnline = network.online();
    try {
      network.online.set(false);
      fixture.detectChanges();

      fixture.componentInstance['cancel'](RUNNING_REINDEX);
      await tick();
      http.verify();

      fixture.detectChanges();
      await tick();
      const cancelButton = (fixture.nativeElement as HTMLElement).querySelector<HTMLButtonElement>('tbody button');
      expect(cancelButton?.disabled).toBe(true);
    } finally {
      network.online.set(wasOnline);
      fixture.destroy();
    }
  });
});
