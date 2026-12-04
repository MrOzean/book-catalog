import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from '@app/services/auth/auth-store';
import { HomePage } from './home';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('HomePage', () => {
  let http: HttpTestingController;

  async function setup() {
    OpenAPI.BASE = '';
    await TestBed.configureTestingModule({
      imports: [
        HomePage,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting(), provideNzIcons([])]
    }).compileComponents();
    http = TestBed.inject(HttpTestingController);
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
    http.expectOne((r) => r.url.startsWith('/api/v1/search/publications')).flush({ items: [], hasMore: false });
    await tick();
  }

  afterEach(() => http.verify());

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
