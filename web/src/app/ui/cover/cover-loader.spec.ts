import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { CoverLoader } from './cover-loader';

describe('CoverLoader', () => {
  let loader: CoverLoader;
  let http: HttpTestingController;

  beforeEach(() => {
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()]
    });
    loader = TestBed.inject(CoverLoader);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    http.verify();
  });

  it('limits concurrent requests and starts queued ones as slots free up', () => {
    const subscriptions = [1, 2, 3, 4, 5, 6].map((i) =>
      loader.load(`/cover/${i}`).subscribe()
    );

    // Одновременно не больше 4 запросов, остальные ждут в очереди.
    const active = http.match((request) => request.url.startsWith('/cover/'));
    expect(active.map((request) => request.request.url)).toEqual([
      '/cover/1',
      '/cover/2',
      '/cover/3',
      '/cover/4'
    ]);

    // Освобождение слота запускает следующий из очереди (FIFO).
    active[0].flush(new Blob(['x']));
    http.expectOne('/cover/5').flush(new Blob(['x']));
    http.expectOne('/cover/6').flush(new Blob(['x']));
    for (const request of active.slice(1)) {
      request.flush(new Blob(['x']));
    }

    subscriptions.forEach((subscription) => subscription.unsubscribe());
  });

  it('removes an unsubscribed request from the queue before it starts', () => {
    const subscriptions = [1, 2, 3, 4].map((i) => loader.load(`/cover/${i}`).subscribe());
    const queued = loader.load('/cover/queued').subscribe();

    queued.unsubscribe();

    const active = http.match((request) => request.url.startsWith('/cover/'));
    active[0].flush(new Blob(['x']));
    // Слот освободился, но отменённый запрос так и не стартовал.
    http.expectNone('/cover/queued');

    for (const request of active.slice(1)) {
      request.flush(new Blob(['x']));
    }
    subscriptions.forEach((subscription) => subscription.unsubscribe());
  });

  it('cancelPending aborts active requests and completes queued ones without starting', () => {
    const completed: number[] = [];
    const subscriptions = [1, 2, 3, 4, 5, 6].map((i) =>
      loader.load(`/cover/${i}`).subscribe({ complete: () => completed.push(i) })
    );

    const active = http.match((request) => request.url.startsWith('/cover/'));
    expect(active).toHaveLength(4);

    loader.cancelPending();

    // Активные запросы отменены, очередь не стартует.
    for (const request of active) {
      expect(request.cancelled).toBe(true);
    }
    http.expectNone((request) => request.url.startsWith('/cover/'));
    // Все подписчики (и активные, и ожидающие) завершены.
    expect(completed.sort()).toEqual([1, 2, 3, 4, 5, 6]);

    // Слоты освобождены: новые загрузки стартуют сразу.
    const fresh = loader.load('/cover/fresh').subscribe();
    http.expectOne('/cover/fresh').flush(new Blob(['x']));
    fresh.unsubscribe();
    subscriptions.forEach((subscription) => subscription.unsubscribe());
  });

  it('frees the slot when an active request fails', () => {
    const first = loader.load('/cover/fail').subscribe({ error: () => undefined });
    const second = loader.load('/cover/next').subscribe();
    const blocked = loader.load('/cover/blocked').subscribe();

    // maxConcurrent = 4, но проверяем, что error тоже освобождает слот:
    // заполняем пул до предела.
    loader.load('/cover/3').subscribe();
    loader.load('/cover/4').subscribe();
    http.expectOne('/cover/fail').flush(new Blob(['x']), {
      status: 500,
      statusText: 'Server Error'
    });

    http.expectOne('/cover/blocked').flush(new Blob(['x']));
    http.expectOne('/cover/next').flush(new Blob(['x']));
    http.expectOne('/cover/3').flush(new Blob(['x']));
    http.expectOne('/cover/4').flush(new Blob(['x']));
    first.unsubscribe();
    second.unsubscribe();
    blocked.unsubscribe();
  });
});
