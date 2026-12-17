import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from '@app/services/auth/auth-store';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { SYNC_PUSH_DEBOUNCE_MS, SyncGateway } from '@app/services/sync/sync-gateway.service';
import {
  SETTINGS_PUSH_DEBOUNCE_MS,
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
  let sync: SyncGateway;
  let authStore: AuthStore;

  beforeEach(() => {
    OpenAPI.BASE = '';
    resetLocalCollectionsForTests();
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()]
    });
    http = TestBed.inject(HttpTestingController);
    service = TestBed.inject(UserSettingsService);
    sync = TestBed.inject(SyncGateway);
    authStore = TestBed.inject(AuthStore);
  });

  afterEach(() => {
    http.verify();
    vi.useRealTimers();
  });

  function authenticate(): void {
    authStore.applyUser(USER);
    authStore.state.set('authenticated');
    // Флашим эффект SyncGateway (смена пользователя) до включения фейковых
    // таймеров теста: иначе отложенный clearTimers может снести push-таймер.
    TestBed.tick();
  }

  function flushPull(nextCursor = 1): void {
    http.expectOne((r) => r.url.startsWith('/api/v1/sync/pull')).flush({ changes: [], nextCursor, hasMore: false });
  }

  it('does nothing for a guest', async () => {
    await service.load();
    await service.saveUiLanguage('en');
    http.expectNone((r) => r.url.includes('/api/v1/settings'));
    http.expectNone((r) => r.url.includes('/api/v1/sync'));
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

  it('applies a language change locally at once and pushes it through SyncGateway', async () => {
    authenticate();
    const loading = service.load();
    await tick();
    http.expectOne('/api/v1/settings').flush({});
    await loading;

    vi.useFakeTimers();
    await service.saveUiLanguage('en');
    // Локально применено мгновенно, сети ещё нет.
    expect(await service.uiLanguage()).toBe('en');
    http.expectNone((r) => r.url.includes('/api/v1/sync'));

    await vi.advanceTimersByTimeAsync(SETTINGS_PUSH_DEBOUNCE_MS);
    await vi.advanceTimersByTimeAsync(SYNC_PUSH_DEBOUNCE_MS);
    const request = http.expectOne((r) => r.url === '/api/v1/sync/push' && r.method === 'POST');
    const body = JSON.parse(request.request.body as string);
    expect(body.operations).toHaveLength(1);
    const op = body.operations[0];
    expect(op.entityType).toBe('settings');
    expect(op.data['ui']).toEqual({ language: 'en' });
    expect(typeof op.data['_updatedAt']).toBe('string');
    request.flush({ results: [{ operationId: op.operationId, status: 'applied', entity: op.data }], nextCursor: 1 });
    await vi.advanceTimersByTimeAsync(0);
    flushPull();
    await vi.advanceTimersByTimeAsync(0);

    // Подтверждено — повторных отправок нет.
    await vi.advanceTimersByTimeAsync(20_000);
    http.expectNone((r) => r.url.includes('/api/v1/sync'));
    expect(sync.pendingCount()).toBe(0);
  });

  it('retries a failed push with the same operationId and flushes immediately on the online event', async () => {
    authenticate();
    const loading = service.load();
    await tick();
    http.expectOne('/api/v1/settings').flush({});
    await loading;

    vi.useFakeTimers();
    await service.saveUiLanguage('en');
    await vi.advanceTimersByTimeAsync(SETTINGS_PUSH_DEBOUNCE_MS);
    await vi.advanceTimersByTimeAsync(SYNC_PUSH_DEBOUNCE_MS);
    const first = http.expectOne((r) => r.url === '/api/v1/sync/push' && r.method === 'POST');
    const operationId = JSON.parse(first.request.body as string).operations[0].operationId;
    first.flush({ error: 'unavailable' }, { status: 503, statusText: 'Service Unavailable' });
    await vi.advanceTimersByTimeAsync(0);
    expect(sync.pendingCount()).toBe(1);

    // Возврат сети дожимает изменения, не дожидаясь retry-таймера.
    window.dispatchEvent(new Event('online'));
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(0);
    const retry = http.expectOne((r) => r.url === '/api/v1/sync/push' && r.method === 'POST');
    expect(JSON.parse(retry.request.body as string).operations[0].operationId).toBe(operationId);
    retry.flush({ results: [{ operationId, status: 'applied' }], nextCursor: 1 });
    await vi.advanceTimersByTimeAsync(0);
    flushPull();
    await vi.advanceTimersByTimeAsync(20_000);
    http.expectNone((r) => r.url.includes('/api/v1/sync'));
    expect(sync.pendingCount()).toBe(0);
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
    await vi.advanceTimersByTimeAsync(SYNC_PUSH_DEBOUNCE_MS);
    http
      .expectOne((r) => r.url === '/api/v1/sync/push' && r.method === 'POST')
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
    const resent = http.expectOne((r) => r.url === '/api/v1/sync/push' && r.method === 'POST');
    const body = JSON.parse(resent.request.body as string);
    resent.flush({ results: [{ operationId: body.operations[0].operationId, status: 'applied' }], nextCursor: 1 });
    await vi.advanceTimersByTimeAsync(0);
    flushPull();
    await vi.advanceTimersByTimeAsync(0);
  });
});
