import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from '@app/services/auth/auth-store';
import {
  SETTINGS_PUSH_DEBOUNCE_MS,
  SETTINGS_PUSH_RETRY_MS,
  UserSettingsService
} from './user-settings.service';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const USER = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'reader',
  role: 'reader' as const,
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z'
};

describe('UserSettingsService', () => {
  let http: HttpTestingController;
  let service: UserSettingsService;
  let authStore: AuthStore;

  beforeEach(() => {
    OpenAPI.BASE = '';
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()]
    });
    http = TestBed.inject(HttpTestingController);
    service = TestBed.inject(UserSettingsService);
    authStore = TestBed.inject(AuthStore);
  });

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
  });

  function authenticate(): void {
    authStore.applyUser(USER);
    authStore.state.set('authenticated');
  }

  it('does nothing for a guest', async () => {
    await service.load();
    await service.saveUiLanguage('en');
    http.expectNone((r) => r.url.includes('/api/v1/settings'));
  });

  it('does nothing for the synthetic open-mode user', async () => {
    authStore.applyUser({ ...USER, id: '00000000-0000-0000-0000-000000000000', login: 'open-mode', role: 'admin' });
    authStore.state.set('authenticated');

    await service.load();
    await service.saveUiLanguage('en');
    http.expectNone((r) => r.url.includes('/api/v1/settings'));
  });

  it('loads settings from the server and exposes ui.language', async () => {
    authenticate();
    const loading = service.load();
    await tick();
    http.expectOne('/api/v1/settings').flush({ ui: { language: 'en' }, _updatedAt: '2026-11-20T10:00:00Z' });
    await loading;

    expect(await service.uiLanguage()).toBe('en');
    // Повторный load — без нового GET.
    await service.load();
    http.expectNone((r) => r.url.includes('/api/v1/settings'));
  });

  it('applies a language change locally at once and pushes it in the background', async () => {
    authenticate();
    const loading = service.load();
    await tick();
    http.expectOne('/api/v1/settings').flush({});
    await loading;

    vi.useFakeTimers();
    await service.saveUiLanguage('en');
    // Локально применено мгновенно, сети ещё нет.
    expect(await service.uiLanguage()).toBe('en');
    http.expectNone((r) => r.url.includes('/api/v1/settings'));

    await vi.advanceTimersByTimeAsync(SETTINGS_PUSH_DEBOUNCE_MS);
    await vi.advanceTimersByTimeAsync(0);
    const request = http.expectOne((r) => r.url === '/api/v1/settings' && r.method === 'PUT');
    const body = JSON.parse(request.request.body as string) as Record<string, unknown>;
    expect(body['ui']).toEqual({ language: 'en' });
    expect(typeof body['_updatedAt']).toBe('string');
    request.flush({ ok: true });
    await vi.advanceTimersByTimeAsync(0);

    // Подтверждено — повторных отправок нет.
    await vi.advanceTimersByTimeAsync(SETTINGS_PUSH_RETRY_MS * 2);
    http.expectNone((r) => r.url.includes('/api/v1/settings'));
  });

  it('retries a failed push and flushes immediately on the online event', async () => {
    authenticate();
    const loading = service.load();
    await tick();
    http.expectOne('/api/v1/settings').flush({});
    await loading;

    vi.useFakeTimers();
    await service.saveUiLanguage('en');
    await vi.advanceTimersByTimeAsync(SETTINGS_PUSH_DEBOUNCE_MS);
    await vi.advanceTimersByTimeAsync(0);
    http
      .expectOne((r) => r.url === '/api/v1/settings' && r.method === 'PUT')
      .flush({ error: 'unavailable' }, { status: 503, statusText: 'Service Unavailable' });
    await vi.advanceTimersByTimeAsync(0);

    // Возврат сети дожимает изменения, не дожидаясь retry-таймера.
    window.dispatchEvent(new Event('online'));
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(0);
    const retry = http.expectOne((r) => r.url === '/api/v1/settings' && r.method === 'PUT');
    retry.flush({ ok: true });
    await vi.advanceTimersByTimeAsync(SETTINGS_PUSH_RETRY_MS * 2);
    http.expectNone((r) => r.url.includes('/api/v1/settings'));
  });

  it('keeps a newer dirty local copy instead of an older server one', async () => {
    authenticate();
    // Первая загрузка: сервер пуст, локальная правка не уходит (сеть упала).
    vi.useFakeTimers();
    const loading = service.load();
    await vi.advanceTimersByTimeAsync(0);
    http.expectOne('/api/v1/settings').flush({});
    await vi.advanceTimersByTimeAsync(0);
    await loading;

    await service.saveUiLanguage('en');
    await vi.advanceTimersByTimeAsync(SETTINGS_PUSH_DEBOUNCE_MS);
    await vi.advanceTimersByTimeAsync(0);
    http
      .expectOne((r) => r.url === '/api/v1/settings' && r.method === 'PUT')
      .flush({ error: 'unavailable' }, { status: 503, statusText: 'Service Unavailable' });
    await vi.advanceTimersByTimeAsync(0);

    // Повторная загрузка (например, после перезахода): сервер старее локальной
    // правки — локальная копия побеждает и дожимается push'ем.
    service.reset();
    const reloading = service.load();
    await vi.advanceTimersByTimeAsync(0);
    http
      .expectOne((r) => r.url === '/api/v1/settings' && r.method === 'GET')
      .flush({ ui: { language: 'ru' }, _updatedAt: '2020-01-01T00:00:00Z' });
    await vi.advanceTimersByTimeAsync(0);
    await reloading;

    expect(await service.uiLanguage()).toBe('en');
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(0);
    http
      .expectOne((r) => r.url === '/api/v1/settings' && r.method === 'PUT')
      .flush({ ok: true });
    await vi.advanceTimersByTimeAsync(0);
  });
});
