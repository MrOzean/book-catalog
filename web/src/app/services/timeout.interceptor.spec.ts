import { HttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { TimeoutError } from 'rxjs';

import { API_REQUEST_TIMEOUT_MS, timeoutInterceptor } from './timeout.interceptor';

describe('timeoutInterceptor', () => {
  let http: HttpClient;
  let controller: HttpTestingController;

  beforeEach(() => {
    vi.useFakeTimers();
    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(withInterceptors([timeoutInterceptor])),
        provideHttpClientTesting()
      ]
    });
    http = TestBed.inject(HttpClient);
    controller = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    controller.verify();
    vi.useRealTimers();
  });

  it('fails an API request that exceeds the timeout', () => {
    let caught: unknown = null;
    http.get('/api/v1/search/publications').subscribe({
      error: (error: unknown) => (caught = error)
    });

    const request = controller.expectOne('/api/v1/search/publications');
    vi.advanceTimersByTime(API_REQUEST_TIMEOUT_MS + 1000);

    expect(caught).toBeInstanceOf(TimeoutError);
    // rxjs timeout отписывается от запроса — HTTP-запрос отменён.
    expect(request.cancelled).toBe(true);
  });

  it('passes an API response received before the timeout', () => {
    let body: unknown = null;
    http.get('/api/v1/libraries').subscribe({
      next: (value: unknown) => (body = value)
    });

    const request = controller.expectOne('/api/v1/libraries');
    vi.advanceTimersByTime(API_REQUEST_TIMEOUT_MS - 1000);
    request.flush({ items: [] });

    expect(body).toEqual({ items: [] });
  });

  it('does not limit non-API requests', () => {
    let body: unknown = null;
    http.get('/i18n/ru.json').subscribe({
      next: (value: unknown) => (body = value)
    });

    const request = controller.expectOne('/i18n/ru.json');
    vi.advanceTimersByTime(API_REQUEST_TIMEOUT_MS * 2);
    request.flush({ ok: true });

    expect(body).toEqual({ ok: true });
  });

  it('does not limit timeout-exempt endpoints (stats, publications, streaming)', () => {
    // Тяжёлые аналитические выборки и потоковая отдача освобождены от
    // клиентского таймаута — как и от серверного API-дедлайна.
    const urls = [
      '/api/v1/libraries/stats?libraryId=abc',
      '/api/v1/libraries/publications?libraryId=abc',
      '/api/v1/publications/cover?fileId=abc'
    ];
    for (const url of urls) {
      let body: unknown = null;
      http.get(url).subscribe({
        next: (value: unknown) => (body = value)
      });

      const request = controller.expectOne(url);
      vi.advanceTimersByTime(API_REQUEST_TIMEOUT_MS * 2);
      request.flush({ ok: true });

      expect(body).toEqual({ ok: true });
    }
  });
});
