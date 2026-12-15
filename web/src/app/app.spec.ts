import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { CloseOutline, DownOutline, LogoutOutline, SyncOutline, UserOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { OpenAPI } from './api/generated';
import { App, isReaderUrl } from './app';
import { LanguageService } from './services/i18n/language.service';
import { resetLocalCollectionsForTests } from './services/local-db';
import { SETTINGS_PUSH_DEBOUNCE_MS } from './services/settings/user-settings.service';
import { SYNC_PUSH_DEBOUNCE_MS } from './services/sync/sync-gateway.service';
import { VersionCheckService } from './services/version-check.service';

/** Сгенерированный клиент отправляет HTTP-запрос после резолва промисов — даём микротаску выполниться. */
const tick = async (): Promise<void> => {
  for (let i = 0; i < 3; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

/** Первичный pull SyncGateway после загрузки сессии. */
function flushInitialSyncPull(http: HttpTestingController): void {
  http.expectOne((r) => r.url.startsWith('/api/v1/sync/pull')).flush({ changes: [], nextCursor: 0, hasMore: false });
}

const TEST_LANGS = {
  ru: {
    nav: { home: 'Главная', catalog: 'Каталог' },
    action: { login: 'Войти', logout: 'Выйти' },
    topbar: { mainNav: 'Основная навигация', language: 'Язык интерфейса' },
    update: { available: 'Доступна новая версия интерфейса.', reload: 'Обновить', dismiss: 'Скрыть' }
  },
  en: {}
};

describe('App', () => {
  let http: HttpTestingController;

  beforeEach(async () => {
    OpenAPI.BASE = '';
    resetLocalCollectionsForTests();
    await TestBed.configureTestingModule({
      imports: [
        App,
        TranslocoTestingModule.forRoot({
          langs: TEST_LANGS,
          preloadLangs: true,
          translocoConfig: { defaultLang: 'ru', availableLangs: ['ru', 'en'] }
        })
      ],
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        // Без зарегистрированных иконок NzIconService дёргает HTTP за svg-файлами.
        provideNzIcons([CloseOutline, DownOutline, LogoutOutline, SyncOutline, UserOutline]),
        provideNzI18n(ru_RU)
      ]
    }).compileComponents();

    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('should create the app and load the current user', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    const request = http.expectOne('/api/v1/auth/me');
    expect(request.request.method).toBe('GET');
    request.flush({ id: '1', login: 'admin', displayName: 'Админ', role: 'admin' });
    await tick();
    http.expectOne('/api/v1/settings').flush({});
    await tick();
    flushInitialSyncPull(http);
    await fixture.whenStable();

    expect(fixture.componentInstance).toBeTruthy();
  });

  it('should render navigation and the user name', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    http.expectOne('/api/v1/auth/me').flush({ id: '1', login: 'admin', displayName: 'Админ' });
    await tick();
    http.expectOne('/api/v1/settings').flush({});
    await tick();
    flushInitialSyncPull(http);
    await fixture.whenStable();
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.topbar__brand')?.textContent).toContain('Book Catalog');
    expect(compiled.querySelector('.topbar__nav')?.textContent).toContain('Каталог');
    expect(compiled.querySelector('.topbar__username')?.textContent).toContain('Админ');
  });

  it('should apply the language saved in the user profile', async () => {
    const fixture = TestBed.createComponent(App);
    const language = TestBed.inject(LanguageService);
    const target = language.current() === 'ru' ? 'en' : 'ru';

    await tick();
    http.expectOne('/api/v1/auth/me').flush({ id: '1', login: 'admin', role: 'reader' });
    await tick();
    http.expectOne('/api/v1/settings').flush({ ui: { language: target } });
    await tick();
    flushInitialSyncPull(http);

    await vi.waitFor(() => expect(language.current()).toBe(target));
  });

  it('should persist a language change into the user profile in the background', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    http.expectOne('/api/v1/auth/me').flush({ id: '1', login: 'admin', role: 'reader' });
    await tick();
    http.expectOne('/api/v1/settings').flush({ ui: { language: 'ru' }, reader: { fontSize: 18 } });
    await tick();
    flushInitialSyncPull(http);
    await tick();

    vi.useFakeTimers();
    try {
      fixture.componentInstance['onLanguageChange']('en');
      // Локальное применение мгновенное, операция уходит через SyncGateway после debounce.
      expect(TestBed.inject(LanguageService).current()).toBe('en');
      await vi.advanceTimersByTimeAsync(SETTINGS_PUSH_DEBOUNCE_MS);
      await vi.advanceTimersByTimeAsync(SYNC_PUSH_DEBOUNCE_MS);
      const request = http.expectOne('/api/v1/sync/push');
      expect(request.request.method).toBe('POST');
      const body = JSON.parse(request.request.body as string) as {
        operations: Array<{ operationId: string; entityType: string; data: Record<string, unknown> }>;
      };
      const op = body.operations[0];
      expect(op.entityType).toBe('settings');
      // Merge на клиенте: чужие секции (reader) не затираются.
      expect(op.data['ui']).toEqual({ language: 'en' });
      expect(op.data['reader']).toEqual({ fontSize: 18 });
      expect(typeof op.data['_updatedAt']).toBe('string');
      request.flush({ results: [{ operationId: op.operationId, status: 'applied' }], nextCursor: 1 });
      await vi.advanceTimersByTimeAsync(0);
      flushInitialSyncPull(http);
      await vi.advanceTimersByTimeAsync(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it('should hide navigation for a guest', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    http
      .expectOne('/api/v1/auth/me')
      .flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    await tick();
    await fixture.whenStable();
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.topbar__nav')).toBeNull();
  });

  it('should hide logout for the synthetic open-mode user', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    http
      .expectOne('/api/v1/auth/me')
      .flush({ id: '00000000-0000-0000-0000-000000000000', login: 'open-mode', role: 'admin' });
    await tick();
    flushInitialSyncPull(http);
    await fixture.whenStable();
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.topbar__username')).toBeNull();
    expect(compiled.querySelector('.topbar__user button')).toBeNull();
    expect(compiled.querySelector('.topbar__login')).toBeNull();
  });

  it('should show a login link when the session is missing', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    http
      .expectOne('/api/v1/auth/me')
      .flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    await tick();
    await fixture.whenStable();
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.topbar__login')?.textContent).toContain('Войти');
  });

  it('should show an update banner when the server build differs', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    http
      .expectOne('/api/v1/auth/me')
      .flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    await tick();

    // В jsdom нет своих хешированных ассетов: любой непустой манифест — другая сборка.
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response(JSON.stringify({ assets: ['main-NEWBUILD1.js'] }), { status: 200 }))
    );
    try {
      await TestBed.inject(VersionCheckService).check();
      await fixture.whenStable();
      fixture.detectChanges();

      const compiled = fixture.nativeElement as HTMLElement;
      expect(compiled.querySelector('.update-banner')?.textContent).toContain(
        'Доступна новая версия интерфейса.'
      );
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe('isReaderUrl', () => {
  it('matches only the reader route /read/:fileId', () => {
    expect(isReaderUrl('/read/file-1?format=fb2')).toBe(true);
    expect(isReaderUrl('/read/file-1')).toBe(true);
    // «Моё чтение» — не читалка: topbar и обычная вёрстка остаются.
    expect(isReaderUrl('/reading')).toBe(false);
    expect(isReaderUrl('/reading?tab=done')).toBe(false);
    expect(isReaderUrl('/catalog')).toBe(false);
  });
});
