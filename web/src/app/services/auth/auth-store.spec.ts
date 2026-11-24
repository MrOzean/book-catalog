import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from './auth-store';

/** Сгенерированный клиент отправляет HTTP-запрос после резолва промисов — даём микротаску выполниться. */
const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('AuthStore', () => {
  let http: HttpTestingController;
  let store: AuthStore;

  beforeEach(() => {
    OpenAPI.BASE = '';
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()]
    });
    http = TestBed.inject(HttpTestingController);
    store = TestBed.inject(AuthStore);
  });

  afterEach(() => http.verify());

  it('starts in unknown state', () => {
    expect(store.state()).toBe('unknown');
    expect(store.user()).toBeNull();
  });

  it('becomes authenticated when /auth/me succeeds', async () => {
    const promise = store.ensureLoaded();
    await tick();
    http.expectOne('/api/v1/auth/me').flush({ id: '1', login: 'admin', role: 'admin' });
    const user = await promise;

    expect(user?.login).toBe('admin');
    expect(store.state()).toBe('authenticated');
    expect(store.isAdmin()).toBe(true);
  });

  it('becomes guest when /auth/me answers 401', async () => {
    const promise = store.load();
    await tick();
    http
      .expectOne('/api/v1/auth/me')
      .flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    const user = await promise;

    expect(user).toBeNull();
    expect(store.state()).toBe('guest');
  });

  it('logs in and reloads the user', async () => {
    const promise = store.login('admin', 'secret');
    await tick();

    const loginRequest = http.expectOne('/api/v1/auth/login');
    expect(loginRequest.request.method).toBe('POST');
    // Сгенерированный клиент отправляет тело уже сериализованным в JSON.
    expect(JSON.parse(loginRequest.request.body)).toEqual({ login: 'admin', password: 'secret' });
    loginRequest.flush({ token: 'token' });
    await tick();

    http.expectOne('/api/v1/auth/me').flush({ id: '1', login: 'admin', role: 'admin' });
    await promise;

    expect(store.state()).toBe('authenticated');
  });

  it('clears the user on logout even when the request fails', async () => {
    const loadPromise = store.load();
    await tick();
    http.expectOne('/api/v1/auth/me').flush({ id: '1', login: 'admin' });
    await loadPromise;

    const logoutPromise = store.logout();
    await tick();
    http
      .expectOne('/api/v1/auth/logout')
      .flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    await logoutPromise;

    expect(store.user()).toBeNull();
    expect(store.state()).toBe('guest');
  });
});
