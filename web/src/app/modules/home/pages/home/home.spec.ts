import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { Component } from '@angular/core';
import { provideRouter, Router, Routes } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from '@app/services/auth/auth-store';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import type { SyncApplyEvent } from '@app/services/sync/sync-types';
import { CONTINUE_LIVE_DEBOUNCE_MS, HomePage } from './home';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('HomePage', () => {
  let http: HttpTestingController;
  let applyListeners: Set<(event: SyncApplyEvent) => void>;

  @Component({ template: '' })
  class StubPage {}

  async function setup(routes: Routes = []) {
    OpenAPI.BASE = '';
    applyListeners = new Set();
    const fakeSync = {
      onDidApply: (listener: (event: SyncApplyEvent) => void) => {
        applyListeners.add(listener);
        return () => applyListeners.delete(listener);
      }
    };
    await TestBed.configureTestingModule({
      imports: [
        HomePage,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideRouter(routes),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzIcons([]),
        { provide: SyncGateway, useValue: fakeSync }
      ]
    }).compileComponents();
    http = TestBed.inject(HttpTestingController);
  }

  function emitApply(entityType: string): void {
    const event = { userId: 'user-1', entityType, entityId: 'file-1', operation: 'upsert' } as SyncApplyEvent;
    for (const listener of applyListeners) {
      listener(event);
    }
  }

  function authenticate(): void {
    const authStore = TestBed.inject(AuthStore);
    authStore.state.set('authenticated');
    authStore.applyUser({ id: 'user-1', login: 'reader', role: 'reader' });
  }

  /** Доводит базовые загрузки главной (библиотеки + свежие поступления) до конца. */
  async function flushBase(): Promise<void> {
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries')).flush({ items: [] });
    const recent = http.expectOne((r) => r.url.startsWith('/api/v1/search/publications'));
    expect(recent.request.url).toContain('kind=books');
    recent.flush({ items: [], hasMore: false });
    await tick();
  }

  afterEach(() => {
    vi.useRealTimers();
    http.verify();
  });

  it('refreshes continue reading quietly after incoming progress sync', async () => {
    await setup();
    authenticate();
    const fixture = TestBed.createComponent(HomePage);
    fixture.detectChanges();
    await flushBase();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/continue')).flush({
      items: [
        {
          progress: { fileId: 'file-1', format: 'fb2', fraction: 0.42 },
          publication: { id: 'pub-1', title: 'Война и мир', file: { id: 'file-1' } }
        }
      ],
      total: 1
    });
    await tick();
    fixture.detectChanges();
    http.match((r) => r.url.startsWith('/api/v1/publications/cover')).forEach((r) => r.flush(new Blob([])));

    const page = fixture.componentInstance as unknown as {
      continueItems: () => Array<{ fraction?: number }>;
      continueLoading: () => boolean;
    };
    expect(page.continueItems()[0]?.fraction).toBe(0.42);

    // Три события подряд — один отложенный запрос, без скелетона загрузки.
    vi.useFakeTimers();
    emitApply('progress');
    emitApply('status');
    emitApply('progress');
    await vi.advanceTimersByTimeAsync(CONTINUE_LIVE_DEBOUNCE_MS - 50);
    http.expectNone((r) => r.url.startsWith('/api/v1/reading/continue'));
    // Доводим таймер дебаунса до срабатывания.
    await vi.advanceTimersByTimeAsync(100);
    vi.useRealTimers();
    await tick();

    const quiet = http.expectOne((r) => r.url.startsWith('/api/v1/reading/continue'));
    expect(page.continueLoading()).toBe(false);
    quiet.flush({
      items: [
        {
          progress: { fileId: 'file-1', format: 'fb2', fraction: 0.73 },
          publication: { id: 'pub-1', title: 'Война и мир', file: { id: 'file-1' } }
        }
      ],
      total: 1
    });
    await tick();
    expect(page.continueItems()[0]?.fraction).toBe(0.73);

    // Событие не про чтение — новых запросов не порождает.
    vi.useFakeTimers();
    emitApply('annotation');
    await vi.advanceTimersByTimeAsync(CONTINUE_LIVE_DEBOUNCE_MS + 100);
    vi.useRealTimers();
    await tick();
    http.expectNone((r) => r.url.startsWith('/api/v1/reading/continue'));
  });

  it('hides the continue section for guests', async () => {
    await setup();
    const fixture = TestBed.createComponent(HomePage);
    fixture.detectChanges();
    await flushBase();
    http.expectNone((r) => r.url.includes('/api/v1/reading/'));
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).querySelector('.home__continue')).toBeNull();
  });

  it('loads and renders continue reading for an authenticated user', async () => {
    await setup();
    authenticate();
    const fixture = TestBed.createComponent(HomePage);
    fixture.detectChanges();
    await flushBase();
    http.expectOne((r) => r.url.startsWith('/api/v1/reading/continue')).flush({
      items: [
        {
          progress: { fileId: 'file-1', format: 'fb2', fraction: 0.42 },
          publication: { id: 'pub-1', title: 'Война и мир', file: { id: 'cover-file' } }
        },
        // Книга исчезла из каталога — элемент пропускаем.
        { progress: { fileId: 'file-2', format: 'epub', fraction: 0.1 }, publication: null }
      ],
      page: 1,
      pageSize: 12,
      hasMore: false,
      total: 2
    });
    await tick();
    // Обложка карточки «Продолжить чтение».
    http.expectOne((r) => r.url.startsWith('/api/v1/publications/cover')).flush(new Blob([]));
    await tick();
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    const cards = element.querySelectorAll('.continue-card');
    expect(cards.length).toBe(1);
    expect(cards[0].textContent).toContain('Война и мир');
    expect(cards[0].getAttribute('href')).toContain('/read/file-1');
    expect(cards[0].getAttribute('href')).toContain('format=fb2');
  });

  it('hides the continue section when the list is empty', async () => {
    await setup();
    authenticate();
    const fixture = TestBed.createComponent(HomePage);
    fixture.detectChanges();
    await flushBase();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/continue'))
      .flush({ items: [], page: 1, pageSize: 12, hasMore: false, total: 0 });
    await tick();
    fixture.detectChanges();
    expect((fixture.nativeElement as HTMLElement).querySelector('.home__continue')).toBeNull();
  });

  it('navigates book libraries to /catalog and comic libraries to /comics', async () => {
    await setup([
      { path: 'catalog', component: StubPage },
      { path: 'comics', component: StubPage }
    ]);
    const fixture = TestBed.createComponent(HomePage);
    fixture.detectChanges();
    await tick();
    http.expectOne((r) => r.url.startsWith('/api/v1/libraries')).flush({
      items: [
        { id: 'lib-books', name: 'Books', kind: 'books', sourceType: 'inpx', rootPath: '/books', enabled: true },
        { id: 'lib-comics', name: 'Manga', kind: 'comics', sourceType: 'folder', rootPath: '/manga', enabled: true }
      ]
    });
    http.expectOne((r) => r.url.startsWith('/api/v1/search/publications')).flush({ items: [], hasMore: false });
    await tick();
    fixture.detectChanges();

    const cards = (fixture.nativeElement as HTMLElement).querySelectorAll<HTMLElement>('nz-card.library');
    expect(cards.length).toBe(2);
    const router = TestBed.inject(Router);

    cards[0].click();
    await fixture.whenStable();
    expect(router.url).toBe('/catalog?libraryId=lib-books');

    cards[1].click();
    await fixture.whenStable();
    expect(router.url).toBe('/comics?libraryId=lib-comics');
  });

  it('shows an error state with retry when continue loading fails', async () => {
    await setup();
    authenticate();
    const fixture = TestBed.createComponent(HomePage);
    fixture.detectChanges();
    await flushBase();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/continue'))
      .flush({ error: 'boom' }, { status: 500, statusText: 'Server Error' });
    await tick();
    fixture.detectChanges();

    const page = fixture.componentInstance as unknown as { continueError: () => boolean };
    expect(page.continueError()).toBe(true);

    // Retry повторяет запрос.
    (fixture.componentInstance as unknown as { loadContinue: () => void }).loadContinue();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/continue'))
      .flush({ items: [], page: 1, pageSize: 12, hasMore: false, total: 0 });
    await tick();
    expect(page.continueError()).toBe(false);
  });
});
