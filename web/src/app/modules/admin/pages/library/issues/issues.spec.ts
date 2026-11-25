import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  ClearOutline,
  ColumnHeightOutline,
  LeftOutline,
  QuestionCircleOutline,
  ReloadOutline,
  RightOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import type { catalog_ScanIssue } from '@app/api/generated/models/catalog_ScanIssue';
import { AdminIssuesSection } from './issues';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

function issue(id: string): catalog_ScanIssue {
  return { id, code: 'archive_missing', path: `${id}.zip`, createdAt: '2026-11-20T10:00:00Z' };
}

describe('AdminIssuesSection', () => {
  async function setup() {
    OpenAPI.BASE = '';
    await TestBed.configureTestingModule({
      imports: [
        AdminIssuesSection,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzIcons([ClearOutline, ColumnHeightOutline, LeftOutline, QuestionCircleOutline, ReloadOutline, RightOutline])
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(AdminIssuesSection);
    fixture.componentRef.setInput('libraryId', 'lib-1');
    fixture.detectChanges();
    return fixture;
  }

  it('loads issues without a generation filter by default', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    const request = http.expectOne((r) => r.url.startsWith('/api/v1/libraries/issues'));
    expect(request.request.url).toContain('libraryId=lib-1');
    expect(request.request.url).not.toContain('generationId=');
    expect(request.request.url).toContain('page=1');
    request.flush({ items: [issue('iss-1')], hasMore: false });
    await tick();

    expect(fixture.componentInstance['items']().length).toBe(1);
    http.verify();
  });

  it('refetches from page one when the generation filter changes', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/issues')).flush({ items: [], hasMore: false });
    await tick();

    fixture.componentRef.setInput('generationId', 'gen-1');
    fixture.detectChanges();
    await tick();

    const filtered = http.expectOne((r) => r.url.startsWith('/api/v1/libraries/issues'));
    expect(filtered.request.url).toContain('generationId=gen-1');
    expect(filtered.request.url).toContain('page=1');
    filtered.flush({ items: [], hasMore: false });
    await tick();
    http.verify();
  });

  it('navigates pages via nz-pagination and replaces the rows', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/issues')).flush({
      items: Array.from({ length: 10 }, (_, i) => issue(`iss-${i}`)),
      hasMore: true,
      total: 11
    });
    await tick();
    fixture.detectChanges();

    expect(fixture.componentInstance['total']()).toBe(11);
    const pagination = (fixture.nativeElement as HTMLElement).querySelector('nz-pagination');
    expect(pagination).not.toBeNull();

    fixture.componentInstance['goToPage'](2);
    await tick();
    const second = http.expectOne((r) => r.url.includes('page=2'));
    second.flush({ items: [issue('iss-10')], hasMore: false, total: 11 });
    await tick();
    fixture.detectChanges();

    const page = fixture.componentInstance;
    expect(page['page']()).toBe(2);
    expect(page['items']().map((item) => item.id)).toEqual(['iss-10']);
    expect(page['total']()).toBe(11);
    expect((fixture.nativeElement as HTMLElement).querySelectorAll('tbody tr').length).toBe(1);

    // Переход на текущую страницу — без запроса.
    page['goToPage'](2);
    await tick();
    http.verify();
  });

  it('cleans up issues including the generation filter and resets to page one', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/issues')).flush({
      items: Array.from({ length: 10 }, (_, i) => issue(`iss-${i}`)),
      hasMore: true
    });
    await tick();

    fixture.componentRef.setInput('generationId', 'gen-1');
    fixture.detectChanges();
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/issues')).flush({
      items: Array.from({ length: 10 }, (_, i) => issue(`gen-${i}`)),
      hasMore: true
    });
    await tick();

    fixture.componentInstance['goToPage'](2);
    await tick();
    http.expectOne((r) => r.url.includes('page=2')).flush({ items: [issue('gen-10')], hasMore: false });
    await tick();

    fixture.componentInstance['cleanup']();
    await tick();
    const cleanup = http.expectOne((r) => r.url === '/api/v1/libraries/issues/cleanup' && r.method === 'POST');
    expect(JSON.parse(cleanup.request.body as string)).toEqual({ libraryId: 'lib-1', generationId: 'gen-1' });
    cleanup.flush({ removed: 5 });
    await tick();

    const refetch = http.expectOne((r) => r.url.startsWith('/api/v1/libraries/issues'));
    expect(refetch.request.url).toContain('page=1');
    refetch.flush({ items: [], hasMore: false });
    await tick();
    http.verify();
  });
});
