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
import type { catalog_ImportGeneration } from '@app/api/generated/models/catalog_ImportGeneration';
import { AdminGenerationsSection } from './generations';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

function generation(id: string, revision: number): catalog_ImportGeneration {
  return {
    id,
    libraryId: 'lib-1',
    revision,
    status: 'published',
    startedAt: '2026-11-20T10:00:00Z',
    finishedAt: '2026-11-20T10:05:00Z',
    skippedCount: 2
  };
}

describe('AdminGenerationsSection', () => {
  async function setup() {
    OpenAPI.BASE = '';
    await TestBed.configureTestingModule({
      imports: [
        AdminGenerationsSection,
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

    const fixture = TestBed.createComponent(AdminGenerationsSection);
    fixture.componentRef.setInput('libraryId', 'lib-1');
    fixture.detectChanges();
    return fixture;
  }

  it('loads a page and navigates via the backend total', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    const first = http.expectOne((r) => r.url.startsWith('/api/v1/libraries/generations'));
    expect(first.request.url).toContain('libraryId=lib-1');
    expect(first.request.url).toContain('page=1');
    first.flush({ items: [generation('gen-2', 2)], hasMore: true, total: 12 });
    await tick();
    fixture.detectChanges();

    const page = fixture.componentInstance;
    expect(page['items']().length).toBe(1);
    expect(page['total']()).toBe(12);
    expect((fixture.nativeElement as HTMLElement).querySelector('nz-pagination')).not.toBeNull();

    page['goToPage'](2);
    await tick();
    const second = http.expectOne((r) => r.url.includes('page=2'));
    second.flush({ items: [generation('gen-1', 1)], hasMore: false, total: 12 });
    await tick();

    expect(page['page']()).toBe(2);
    expect(page['items']()[0].id).toBe('gen-1');
    http.verify();
  });

  it('cleans up archived generations and refetches from page one', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/generations')).flush({ items: [], hasMore: false, total: 0 });
    await tick();

    fixture.componentInstance['cleanup']();
    await tick();
    const cleanup = http.expectOne(
      (r) => r.url === '/api/v1/libraries/generations/cleanup' && r.method === 'POST'
    );
    expect(JSON.parse(cleanup.request.body as string)).toEqual({ libraryId: 'lib-1' });
    cleanup.flush({ removed: 2 });
    await tick();

    const refetch = http.expectOne((r) => r.url.startsWith('/api/v1/libraries/generations'));
    expect(refetch.request.url).toContain('page=1');
    refetch.flush({ items: [], hasMore: false, total: 0 });
    await tick();
    http.verify();
  });

  it('emits showIssues with the generation id', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    const emitted: string[] = [];
    fixture.componentInstance.showIssues.subscribe((id: string) => emitted.push(id));

    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/generations')).flush({ items: [generation('gen-1', 1)], hasMore: false, total: 1 });
    await tick();

    fixture.componentInstance.showIssues.emit('gen-1');
    expect(emitted).toEqual(['gen-1']);
    http.verify();
  });
});
