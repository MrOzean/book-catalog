import { Location } from '@angular/common';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, convertToParamMap, provideRouter } from '@angular/router';
import { of } from 'rxjs';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { CloseOutline, DownloadOutline, ReadOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { PublicationPage } from './publication';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const PUBLICATION: catalog_Publication = {
  id: 'pub-1',
  title: 'Война и мир',
  annotation: 'Первый абзац.\nВторой абзац.',
  file: { id: 'file-1', format: 'fb2', availability: 'available', size: 1024 }
};

describe('PublicationPage', () => {
  let http: HttpTestingController;

  async function setup(queryParams: Record<string, string> = {}) {
    OpenAPI.BASE = '';
    await TestBed.configureTestingModule({
      imports: [
        PublicationPage,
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
        provideNzIcons([CloseOutline, DownloadOutline, ReadOutline]),
        {
          provide: ActivatedRoute,
          useValue: {
            paramMap: of(convertToParamMap({ id: 'pub-1' })),
            queryParamMap: of(convertToParamMap(queryParams))
          }
        }
      ]
    }).compileComponents();
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(GenreDictionary);
    await tick();
    http.expectOne('/api/v1/genres').flush({ languages: ['ru'], groups: [] });
    await tick();
  }

  function authenticate(): void {
    const authStore = TestBed.inject(AuthStore);
    authStore.state.set('authenticated');
    authStore.applyUser({ id: 'user-1', login: 'reader', role: 'reader' });
  }

  /** Создаёт компонент и доводит загрузку публикации до конца. */
  async function openPage() {
    const fixture = TestBed.createComponent(PublicationPage);
    fixture.detectChanges();
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/publications') && r.method === 'GET').flush(PUBLICATION);
    await tick();
    // Обложка грузится eager — отвечаем «нет обложки» (пустое тело).
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    await tick();
    fixture.detectChanges();
    return fixture;
  }

  afterEach(() => {
    http.verify();
    vi.unstubAllGlobals();
  });

  function stubStorage(entries: Record<string, string> = {}): void {
    const store = new Map<string, string>(Object.entries(entries));
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => store.get(key) ?? null,
      setItem: (key: string, value: string) => void store.set(key, String(value)),
      removeItem: (key: string) => void store.delete(key),
      clear: () => store.clear(),
      key: (index: number) => [...store.keys()][index] ?? null,
      length: 0
    });
  }

  it('returns to the catalog with saved filters from view state', async () => {
    stubStorage({
      'bookcatalog.viewState.guest': JSON.stringify({
        catalog: { query: { q: 'лем', genre: ['sf'] }, scrollY: 320 }
      })
    });
    await setup();
    const fixture = await openPage();
    const back = (fixture.nativeElement as HTMLElement).querySelector('.publication__back');
    const href = back?.getAttribute('href') ?? '';
    expect(href).toContain('/catalog');
    expect(href).toContain('q=');
    expect(href).toContain('genre=sf');
  });

  it('returns to a clean catalog link when state saving is off', async () => {
    stubStorage({
      'bookcatalog.viewStateModes': JSON.stringify({
        catalog: 'none',
        reading: 'always',
        facets: 'always',
        admin: 'always'
      })
    });
    await setup();
    const fixture = await openPage();
    const back = (fixture.nativeElement as HTMLElement).querySelector('.publication__back');
    expect(back?.getAttribute('href')).toBe('/catalog');
  });

  it('returns to the internal returnTo source (shelf/smart list/state in URL)', async () => {
    await setup({
      returnTo: '/reading?tab=smartLists&list=list-1&page=2'
    });
    const fixture = await openPage();
    const back = (fixture.nativeElement as HTMLElement).querySelector(
      '.publication__back'
    ) as HTMLAnchorElement | null;
    expect(back?.getAttribute('href')).toBe('/reading?tab=smartLists&list=list-1&page=2');
  });

  it('ignores external returnTo and falls back to the catalog', async () => {
    stubStorage();
    await setup({ returnTo: 'https://evil.example/steal' });
    const fixture = await openPage();
    const back = (fixture.nativeElement as HTMLElement).querySelector('.publication__back');
    expect(back?.getAttribute('href')).toBe('/catalog');
  });

  it('uses router navigation as fallback when the previous history entry is not the target', async () => {
    await setup({ returnTo: '/reading?tab=shelves&shelf=shelf-1' });
    const fixture = await openPage();
    const location = TestBed.inject(Location);
    const router = TestBed.inject(Router);
    const backSpy = vi.spyOn(location, 'back').mockImplementation(() => undefined);
    const navigateSpy = vi.spyOn(router, 'navigateByUrl').mockResolvedValue(true);
    const back = (fixture.nativeElement as HTMLElement).querySelector(
      '.publication__back'
    ) as HTMLAnchorElement;
    back.click();
    expect(backSpy).not.toHaveBeenCalled();
    expect(navigateSpy).toHaveBeenCalledWith('/reading?tab=shelves&shelf=shelf-1');
  });

  it('hides the reading block for guests and makes no reading requests', async () => {
    await setup();
    const fixture = await openPage();
    http.expectNone((r) => r.url.includes('/api/v1/reading/'));
    expect((fixture.nativeElement as HTMLElement).querySelector('.publication__reading')).toBeNull();
  });

  it('renders the annotation block', async () => {
    await setup();
    const fixture = await openPage();
    const annotation = (fixture.nativeElement as HTMLElement).querySelector('.publication__annotation');
    expect(annotation?.textContent).toContain('Первый абзац.');
    expect(annotation?.textContent).toContain('Второй абзац.');
  });

  it('loads status and progress for an authenticated user', async () => {
    await setup();
    authenticate();
    const fixturePromise = openPage();
    const fixture = await fixturePromise;
    http
      .expectOne((r) => r.urlWithParams === '/api/v1/reading/status?publicationId=pub-1')
      .flush({ status: { publicationId: 'pub-1', status: 'reading' } });
    http
      .expectOne((r) => r.urlWithParams === '/api/v1/reading/progress?publicationId=pub-1')
      .flush({ items: [{ fileId: 'file-1', fraction: 0.42 }] });
    await tick();
    fixture.detectChanges();

    const page = fixture.componentInstance as unknown as {
      status: () => string;
      progressPercent: () => number | null;
    };
    expect(page.status()).toBe('reading');
    expect(page.progressPercent()).toBe(42);
    expect((fixture.nativeElement as HTMLElement).querySelector('.publication__reading')).not.toBeNull();
  });

  it('renders personal shelves as a separate list block with its own add form', async () => {
    await setup();
    authenticate();
    const fixture = await openPage();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/status')).flush({ status: { publicationId: 'pub-1', status: 'none' } });
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/progress')).flush({ items: [] });
    await tick();
    await tick();

    const page = fixture.componentInstance as unknown as {
      shelves: { set(value: Array<{ id: string; name: string }>): void };
      shelfMembership: { set(value: Set<string>): void };
    };
    page.shelves.set([{ id: 's1', name: 'Читаю' }, { id: 's2', name: 'Любимое' }]);
    page.shelfMembership.set(new Set(['s1']));
    await fixture.whenStable();
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    const shelves = host.querySelector('.publication__shelves')!;
    const list = shelves.querySelector('.publication__shelves-list')!;
    expect(shelves.parentElement?.classList.contains('publication__reading')).toBe(true);
    expect(list.querySelectorAll('label[nz-checkbox]').length).toBe(2);
    expect(shelves.querySelector(':scope > .publication__shelf-add')).not.toBeNull();
  });

  it('updates the status optimistically and keeps it on success', async () => {
    await setup();
    authenticate();
    const fixture = await openPage();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/status') && r.method === 'GET')
      .flush({ status: { publicationId: 'pub-1', status: 'none' } });
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/progress')).flush({ items: [] });
    await tick();

    const page = fixture.componentInstance as unknown as { setStatus: (s: string) => void; status: () => string };
    page.setStatus('done');
    expect(page.status()).toBe('done');

    await tick();
    const put = http.expectOne((r) => r.url.startsWith('/api/v1/reading/status') && r.method === 'PUT');
    const body = JSON.parse(put.request.body as string) as Record<string, unknown>;
    expect(body['publicationId']).toBe('pub-1');
    expect(body['status']).toBe('done');
    put.flush({ status: { publicationId: 'pub-1', status: 'done' } });
    await tick();
    expect(page.status()).toBe('done');
  });

  it('rolls the status back when saving fails', async () => {
    await setup();
    authenticate();
    const fixture = await openPage();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/status') && r.method === 'GET')
      .flush({ status: { publicationId: 'pub-1', status: 'want' } });
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/progress')).flush({ items: [] });
    await tick();

    const page = fixture.componentInstance as unknown as { setStatus: (s: string) => void; status: () => string };
    page.setStatus('reading');
    expect(page.status()).toBe('reading');

    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/status') && r.method === 'PUT')
      .flush({ error: 'boom' }, { status: 500, statusText: 'Server Error' });
    await tick();
    expect(page.status()).toBe('want');
  });

  it('disables the download file button offline when the file is not in OPFS', async () => {
    await setup();
    const fixture = await openPage();
    const { DownloadManager } = await import('@app/services/books/download-manager.service');
    const { NetworkStatus } = await import('@app/services/network-status.service');
    const checkLocal = vi.spyOn(TestBed.inject(DownloadManager), 'checkLocal').mockResolvedValue(new Set());

    TestBed.inject(NetworkStatus).online.set(false);
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    const downloadButton = element.querySelector('button[disabled]');
    expect(downloadButton?.textContent).toContain('publication.download');
    expect(element.querySelector('a[download]')).toBeNull();

    // Когда файл есть в OPFS — ссылка скачивания остаётся активной.
    checkLocal.mockResolvedValue(new Set(['file-1']));
    const manager = TestBed.inject(DownloadManager);
    (manager as unknown as { itemsSignal: { set: (docs: unknown[]) => void } }).itemsSignal.set([]);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();
    expect(element.querySelector('a[download]')).not.toBeNull();
  });
});
