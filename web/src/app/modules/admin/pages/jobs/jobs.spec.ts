import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { ReloadOutline, StopOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import type { jobs_Job } from '@app/api/generated/models/jobs_Job';
import { AdminJobsPage } from './jobs';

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

describe('AdminJobsPage', () => {
  async function setup() {
    OpenAPI.BASE = '';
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
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzIcons([ReloadOutline, StopOutline])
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
});
