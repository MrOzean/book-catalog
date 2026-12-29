import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CloseOutline,
  ColumnHeightOutline,
  EditOutline,
  PlayCircleOutline,
  PlusOutline,
  ReloadOutline,
  SyncOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { NzMessageService } from 'ng-zorro-antd/message';

import { OpenAPI } from '@app/api/generated';
import type { catalog_Library } from '@app/api/generated/models/catalog_Library';
import { NetworkStatus } from '@app/services/network-status.service';
import { JobLauncher } from '../../job-launcher';
import { AdminLibrariesPage } from './libraries';
import {
  buildCreateInput,
  buildUpdateInput,
  canSaveLibrary,
  emptyLibraryForm,
  libraryFormFrom,
  rootPathHintKey,
  rootPathLabelKey
} from './library-form';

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

describe('library-form helpers', () => {
  it('requires name, rootPath and catalogPath for inpx sources', () => {
    const form = emptyLibraryForm();
    expect(canSaveLibrary(form)).toBe(false);

    form.name = 'Flibusta';
    form.rootPath = '/library';
    expect(canSaveLibrary(form)).toBe(false);

    form.catalogPath = '/library/flibusta.inpx';
    expect(canSaveLibrary(form)).toBe(true);
  });

  it('requires a parser profile for comics and drops inpx-only fields from folder payload', () => {
    const form = emptyLibraryForm();
    form.name = 'Manga';
    form.kind = 'comics';
    form.sourceType = 'folder';
    form.rootPath = '/comics';
    expect(canSaveLibrary(form)).toBe(false);

    form.parserProfile = 'manga';
    expect(canSaveLibrary(form)).toBe(true);

    const input = buildCreateInput(form);
    expect(input).toEqual({
      name: 'Manga',
      kind: 'comics',
      sourceType: 'folder',
      rootPath: '/comics',
      catalogPath: undefined,
      coversPath: undefined,
      parserProfile: 'manga'
    });
  });

  it('changes rootPath label and hint by library kind and source type', () => {
    const form = emptyLibraryForm();
    expect(rootPathLabelKey(form)).toBe('admin.libraries.fieldRootPath');
    expect(rootPathHintKey(form)).toBe('admin.libraries.rootPathHintInpx');

    form.sourceType = 'folder';
    expect(rootPathLabelKey(form)).toBe('admin.libraries.fieldRootPathFolder');
    expect(rootPathHintKey(form)).toBe('admin.libraries.rootPathHintFolder');

    form.kind = 'comics';
    expect(rootPathLabelKey(form)).toBe('admin.libraries.fieldRootPathComics');
    expect(rootPathHintKey(form)).toBe('admin.libraries.rootPathHintComics');
  });

  it('builds an update payload without immutable kind/sourceType', () => {
    const form = libraryFormFrom(FLIBUSTA);
    form.enabled = false;

    const input = buildUpdateInput(form, 'lib-1');
    expect(input).toEqual({
      id: 'lib-1',
      name: 'Flibusta',
      rootPath: '/library/books',
      enabled: false,
      catalogPath: '/library/flibusta.inpx',
      coversPath: undefined,
      parserProfile: undefined
    });
    expect(input).not.toHaveProperty('kind');
    expect(input).not.toHaveProperty('sourceType');
  });
});

describe('AdminLibrariesPage', () => {
  async function setup(initiallyOffline = false) {
    OpenAPI.BASE = '';
    const onLineSpy = initiallyOffline
      ? vi.spyOn(window.navigator, 'onLine', 'get').mockReturnValue(false)
      : undefined;
    await TestBed.configureTestingModule({
      imports: [
        AdminLibrariesPage,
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
        provideNzIcons([
          CloseOutline,
          ColumnHeightOutline,
          EditOutline,
          PlayCircleOutline,
          PlusOutline,
          ReloadOutline,
          SyncOutline
        ]),
        JobLauncher
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(AdminLibrariesPage);
    onLineSpy?.mockRestore();
    await fixture.whenStable();
    return fixture;
  }

  function flushLibraries(http: HttpTestingController, items: catalog_Library[] = [FLIBUSTA]): void {
    http.expectOne((r) => r.url === '/api/v1/libraries' && r.method === 'GET').flush({ items });
  }

  it('loads libraries into the table', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    flushLibraries(http);
    await tick();
    fixture.detectChanges();

    expect(fixture.componentInstance['libraries']()).toEqual([FLIBUSTA]);
    const cell = (fixture.nativeElement as HTMLElement).querySelector('tbody td');
    expect(cell?.textContent).toContain('Flibusta');
    http.verify();
  });

  it('creates a source and reloads the list', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    await tick();
    flushLibraries(http, []);
    await tick();

    const page = fixture.componentInstance;
    page['openCreate']();
    page['form'].name = 'Flibusta';
    page['form'].rootPath = '/library/books';
    page['form'].catalogPath = '/library/flibusta.inpx';

    const saved = page['save']();
    await tick();
    const create = http.expectOne((r) => r.url === '/api/v1/libraries' && r.method === 'POST');
    expect(JSON.parse(create.request.body as string)).toEqual({
      name: 'Flibusta',
      kind: 'books',
      sourceType: 'inpx',
      rootPath: '/library/books',
      catalogPath: '/library/flibusta.inpx'
    });
    create.flush(FLIBUSTA, { status: 201, statusText: 'Created' });
    await tick();

    flushLibraries(http);
    await tick();
    await saved;

    expect(page['drawerOpen']()).toBe(false);
    http.verify();
  });

  it('warns about a conflicting job instead of failing silently', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    const message = TestBed.inject(NzMessageService);
    const warning = vi.spyOn(message, 'warning').mockImplementation(() => ({}) as never);

    await tick();
    flushLibraries(http);
    await tick();

    fixture.componentInstance['startImport'](FLIBUSTA);
    await tick();
    http
      .expectOne((r) => r.url === '/api/v1/libraries/import' && r.method === 'POST')
      .flush({ error: 'job already running' }, { status: 409, statusText: 'Conflict' });
    await tick();

    expect(warning).toHaveBeenCalled();
    expect(fixture.componentInstance['launcher'].isLaunching('lib-1:import')).toBe(false);
    http.verify();
  });

  it('queues a full reindex for all sources', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    const message = TestBed.inject(NzMessageService);
    const success = vi.spyOn(message, 'success').mockImplementation(() => ({}) as never);

    await tick();
    flushLibraries(http);
    await tick();

    fixture.componentInstance['startFullReindex']();
    await tick();
    const reindex = http.expectOne((r) => r.url === '/api/v1/search/reindex' && r.method === 'POST');
    expect(JSON.parse(reindex.request.body as string)).toEqual({});
    reindex.flush(
      { id: 'job-1', kind: 'search.reindex', status: 'queued' },
      { status: 202, statusText: 'Accepted' }
    );
    await tick();

    expect(success).toHaveBeenCalledWith('admin.libraries.fullReindexQueued');
    expect(fixture.componentInstance['launcher'].isLaunching('all:reindex')).toBe(false);
    http.verify();
  });

  it('toggles the enabled flag via PATCH', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    flushLibraries(http);
    await tick();

    fixture.componentInstance['toggleEnabled'](FLIBUSTA, false);
    await tick();
    const patch = http.expectOne((r) => r.url === '/api/v1/libraries' && r.method === 'PATCH');
    expect(JSON.parse(patch.request.body as string)).toEqual({ id: 'lib-1', enabled: false });
    patch.flush({ ...FLIBUSTA, enabled: false });
    await tick();

    expect(fixture.componentInstance['libraries']()[0].enabled).toBe(false);
    http.verify();
  });

  it('does not send requests offline, blocks actions and reloads when back online', async () => {
    const fixture = await setup(true);
    const network = TestBed.inject(NetworkStatus);
    const http = TestBed.inject(HttpTestingController);
    try {
      await tick();
      fixture.detectChanges();

      const page = fixture.componentInstance;
      expect(page['loading']()).toBe(false);
      expect(page['drawerOpen']()).toBe(false);

      // Действия без сети заблокированы и не открывают дровер / не шлют запросы.
      page['openCreate']();
      page['startImport'](FLIBUSTA);
      page['toggleEnabled'](FLIBUSTA, false);
      expect(page['drawerOpen']()).toBe(false);
      expect(page['launcher'].isLaunching('lib-1:import')).toBe(false);
      http.verify();

      fixture.detectChanges();
      await tick();
      const host = fixture.nativeElement as HTMLElement;
      expect(host.querySelector('.data-table__empty--offline')).not.toBeNull();
      const addButton = host.querySelector<HTMLButtonElement>('[dataTableActions] button:nth-child(2)');
      expect(addButton?.disabled).toBe(true);

      // Возврат сети автоматически загружает список источников.
      network.online.set(true);
      await fixture.whenStable();
      await tick();
      flushLibraries(http);
      await tick();
      fixture.detectChanges();

      expect(page['libraries']()).toEqual([FLIBUSTA]);
      const enabledAddButton = host.querySelector<HTMLButtonElement>('[dataTableActions] button:nth-child(2)');
      expect(enabledAddButton?.disabled).toBe(false);
      http.verify();
    } finally {
      network.online.set(true);
    }
  });
});
