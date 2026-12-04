import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, convertToParamMap, provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  ClearOutline,
  ColumnHeightOutline,
  DeleteOutline,
  KeyOutline,
  PlayCircleOutline,
  QuestionCircleOutline,
  ReadOutline,
  ReloadOutline,
  SyncOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { JobLauncher } from '../../job-launcher';
import { AdminLibraryPage } from './library';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const FLIBUSTA: catalog_Library = {
  id: 'lib-1',
  name: 'Flibusta',
  kind: 'books',
  sourceType: 'inpx',
  rootPath: '/library/books',
  catalogPath: '/library/flibusta.inpx',
  enabled: true
};

describe('AdminLibraryPage', () => {
  async function setup(libraryId = 'lib-1') {
    OpenAPI.BASE = '';
    await TestBed.configureTestingModule({
      imports: [
        AdminLibraryPage,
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
        provideNzIcons([ColumnHeightOutline, 
          ClearOutline,
          DeleteOutline,
          KeyOutline,
          PlayCircleOutline,
          QuestionCircleOutline,
          ReadOutline,
          ReloadOutline,
          SyncOutline
        ]),
        JobLauncher,
        { provide: ActivatedRoute, useValue: { snapshot: { paramMap: convertToParamMap({ id: libraryId }) } } }
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(AdminLibraryPage);
    await fixture.whenStable();
    return fixture;
  }

  /** Ответы на запросы секций поколений и ошибок, которые рендерятся вместе со страницей. */
  function flushSections(http: HttpTestingController): void {
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/generations')).flush({ items: [], hasMore: false });
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/issues')).flush({ items: [], hasMore: false });
  }

  it('loads the library with stats and child sections', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne((r) => r.url === '/api/v1/libraries').flush({ items: [FLIBUSTA] });
    await tick();
    fixture.detectChanges();
    await tick();
    flushSections(http);

    // Пока статистика грузится, вместо неё и тегов форматов/языков — скелетон.
    expect((fixture.nativeElement as HTMLElement).querySelector('.library__stats-region')).not.toBeNull();

    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/stats')).flush({
      libraryId: 'lib-1',
      publications: 100,
      availableFiles: 98,
      missingFiles: 2,
      authors: 40,
      series: 12,
      issues: 1,
      formats: [{ name: 'fb2', count: 100 }]
    });
    await tick();
    fixture.detectChanges();
    await tick();

    const page = fixture.componentInstance;
    expect(page['library']()).toEqual(FLIBUSTA);
    expect(page['stats']()?.publications).toBe(100);
    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('.library__stats-region')).toBeNull();
    expect(host.textContent).toContain('Flibusta');
    expect(host.textContent).toContain('fb2');
    http.verify();
  });

  it('shows not found for an unknown library id', async () => {
    const fixture = await setup('missing-id');
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne((r) => r.url === '/api/v1/libraries').flush({ items: [FLIBUSTA] });
    await tick();
    fixture.detectChanges();

    expect(fixture.componentInstance['notFound']()).toBe(true);
    http.verify();
  });

  it('requires the exact library name to confirm deletion and navigates to jobs', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    const router = TestBed.inject(Router);
    const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);

    await tick();
    http.expectOne((r) => r.url === '/api/v1/libraries').flush({ items: [FLIBUSTA] });
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries/stats')).flush({ libraryId: 'lib-1' });
    await tick();
    fixture.detectChanges();
    await tick();
    flushSections(http);
    await tick();

    const page = fixture.componentInstance;
    page['openDelete']();
    page['deleteConfirm'] = 'flibusta';
    expect(page['canDelete']()).toBe(false);

    page['deleteConfirm'] = 'Flibusta';
    expect(page['canDelete']()).toBe(true);

    page['confirmDelete']();
    await tick();
    const del = http.expectOne((r) => r.url === '/api/v1/libraries/delete' && r.method === 'POST');
    expect(JSON.parse(del.request.body as string)).toEqual({ libraryId: 'lib-1', confirm: 'Flibusta' });
    del.flush({ id: 'job-1', kind: 'library.delete', status: 'queued' });
    await tick();

    expect(navigate).toHaveBeenCalledWith(['/admin/jobs']);
    http.verify();
  });
});
