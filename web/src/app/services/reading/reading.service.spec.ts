import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from '@app/services/auth/auth-store';
import { ReadingStateService, pickFresher } from './reading.service';
import { cfiFromLocator, cfiLocator, isReaderLocator, toLocator } from './reader-locator';

/** Сгенерированный клиент отправляет HTTP-запрос после резолва промисов — даём микротаску выполниться. */
const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('locator helpers', () => {
  it('wraps cfi into a typed locator', () => {
    expect(toLocator('/6/2!/4')).toEqual({ type: 'cfi', cfi: '/6/2!/4' });
  });

  it('creates CFI locators and validates any non-empty locator type', () => {
    expect(cfiLocator('/6/2!/4')).toEqual({ type: 'cfi', cfi: '/6/2!/4' });
    expect(isReaderLocator({ type: 'page', page: 4, total: 10 })).toBe(true);
    expect(isReaderLocator({ type: 'future', data: { offset: 2 } })).toBe(true);
    expect(isReaderLocator(null)).toBe(false);
    expect(isReaderLocator([])).toBe(false);
    expect(isReaderLocator({ type: '' })).toBe(false);
    expect(isReaderLocator({ type: '   ' })).toBe(false);
    expect(isReaderLocator({ type: 42 })).toBe(false);
  });

  it('extracts cfi from a valid locator', () => {
    expect(cfiFromLocator({ type: 'cfi', cfi: '/6/2!/4' })).toBe('/6/2!/4');
  });

  it('returns null for unknown or broken locators', () => {
    expect(cfiFromLocator(null)).toBeNull();
    expect(cfiFromLocator('cfi')).toBeNull();
    expect(cfiFromLocator({ cfi: '/6/2' })).toBeNull();
    expect(cfiFromLocator({ type: 'page', cfi: '/6/2' })).toBeNull();
    expect(cfiFromLocator({ type: 'cfi', cfi: '' })).toBeNull();
    expect(cfiFromLocator({ type: 'cfi', cfi: 42 })).toBeNull();
  });
});

describe('pickFresher', () => {
  const local = { updatedAt: '2026-12-04T10:00:00.000Z', source: 'local' };
  const server = { updatedAt: '2026-12-04T11:00:00.000Z', source: 'server' };

  it('picks the single present side', () => {
    expect(pickFresher(local, null)).toBe(local);
    expect(pickFresher(null, server)).toBe(server);
    expect(pickFresher(null, null)).toBeNull();
  });

  it('picks the newer updatedAt', () => {
    expect(pickFresher(local, server)).toBe(server);
    expect(pickFresher(server, local)).toBe(server);
  });

  it('picks the server on equal timestamps (canonical side)', () => {
    const serverCopy = { ...local };
    expect(pickFresher(local, serverCopy)).toBe(serverCopy);
  });

  it('treats missing/invalid timestamps as epoch', () => {
    expect(pickFresher({ updatedAt: 'not-a-date' }, local)).toBe(local);
    expect(pickFresher(local, {} as { updatedAt?: string })).toBe(local);
  });
});

describe('ReadingStateService', () => {
  let http: HttpTestingController;
  let service: ReadingStateService;
  let authStore: AuthStore;

  beforeEach(() => {
    OpenAPI.BASE = '';
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    service = TestBed.inject(ReadingStateService);
    authStore = TestBed.inject(AuthStore);
  });

  afterEach(() => http.verify());

  function authenticate(): void {
    authStore.state.set('authenticated');
    authStore.applyUser({ id: 'user-1', login: 'reader', role: 'reader' });
  }

  it('is disabled for guests: no HTTP, empty results', async () => {
    expect(service.enabled()).toBe(false);
    expect(await service.progressOf('f1')).toBeNull();
    expect(await service.progressByPublication('p1')).toEqual([]);
    expect(
      await service.pushProgress('f1', cfiLocator('/6/2'), 0.5, '2026-12-04T10:00:00Z'),
    ).toBeNull();
    expect(await service.statusOf('p1')).toBe('none');
    expect(await service.putStatus('p1', 'done')).toBeNull();
    expect(
      await service.createAnnotation({
        fileId: 'f1',
        kind: 'bookmark',
        locator: toLocator('/6/2'),
      }),
    ).toBeNull();
    expect(await service.updateAnnotation('a1', { color: '#ffcc00' })).toBeNull();
    expect(await service.deleteAnnotation('a1')).toBe(false);
  });

  it('fetches a single progress position', async () => {
    authenticate();
    const promise = service.progressOf('f1');
    await tick();
    http
      .expectOne((request) => request.urlWithParams === '/api/v1/reading/progress?fileId=f1')
      .flush({
        progress: {
          fileId: 'f1',
          fraction: 0.42,
          locator: { type: 'cfi', cfi: '/6/2' },
          updatedAt: '2026-12-04T10:00:00Z',
        },
        applied: true,
      });
    const progress = await promise;
    expect(progress?.fraction).toBe(0.42);
  });

  it('maps 404 progress to null', async () => {
    authenticate();
    const promise = service.progressOf('f1');
    await tick();
    http
      .expectOne((request) => request.url.startsWith('/api/v1/reading/progress'))
      .flush({ error: 'not found' }, { status: 404, statusText: 'Not Found' });
    expect(await promise).toBeNull();
  });

  it('pushes progress with deviceId and locator', async () => {
    authenticate();
    const promise = service.pushProgress('f1', cfiLocator('/6/2!/4'), 0.42, '2026-12-04T10:00:00Z');
    await tick();
    const request = http.expectOne(
      (r) => r.url.startsWith('/api/v1/reading/progress') && r.method === 'PUT',
    );
    const body = JSON.parse(request.request.body as string) as Record<string, unknown>;
    expect(body['fileId']).toBe('f1');
    expect(body['locator']).toEqual({ type: 'cfi', cfi: '/6/2!/4' });
    expect(body['fraction']).toBe(0.42);
    expect(body['updatedAt']).toBe('2026-12-04T10:00:00Z');
    expect(typeof body['deviceId']).toBe('string');
    request.flush({ progress: { fileId: 'f1', fraction: 0.42 }, applied: true });
    const result = await promise;
    expect(result?.applied).toBe(true);
  });

  it('pushes an opaque page locator without converting it to CFI', async () => {
    authenticate();
    const locator = { type: 'page', page: 17, total: 120, section: { href: 'chapter-2.xhtml' } };
    const promise = service.pushProgress('f1', locator, 0.14, '2026-12-04T10:00:00Z');
    await tick();
    const request = http.expectOne(
      (r) => r.url.startsWith('/api/v1/reading/progress') && r.method === 'PUT',
    );
    expect(JSON.parse(request.request.body as string)['locator']).toEqual(locator);
    request.flush({ progress: { fileId: 'f1', locator, fraction: 0.14 }, applied: true });
    expect((await promise)?.progress.locator).toEqual(locator);
  });

  it('reports applied=false with the effective server position', async () => {
    authenticate();
    const promise = service.pushProgress('f1', cfiLocator('/6/2'), 0.1, '2026-12-04T09:00:00Z');
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/progress') && r.method === 'PUT')
      .flush({
        progress: { fileId: 'f1', fraction: 0.9, locator: { type: 'cfi', cfi: '/6/9' } },
        applied: false,
      });
    const result = await promise;
    expect(result?.applied).toBe(false);
    expect(result?.progress.fraction).toBe(0.9);
  });

  it('maps push failures to null (best-effort)', async () => {
    authenticate();
    const promise = service.pushProgress('f1', cfiLocator('/6/2'), 0.1, '2026-12-04T09:00:00Z');
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/progress') && r.method === 'PUT')
      .flush({ error: 'boom' }, { status: 500, statusText: 'Server Error' });
    expect(await promise).toBeNull();
  });

  it('reads and writes reading statuses', async () => {
    authenticate();
    const statusPromise = service.statusOf('p1');
    await tick();
    http
      .expectOne((r) => r.urlWithParams === '/api/v1/reading/status?publicationId=p1')
      .flush({ status: { publicationId: 'p1', status: 'reading' } });
    expect(await statusPromise).toBe('reading');

    const putPromise = service.putStatus('p1', 'done');
    await tick();
    const putRequest = http.expectOne(
      (r) => r.url.startsWith('/api/v1/reading/status') && r.method === 'PUT',
    );
    const body = JSON.parse(putRequest.request.body as string) as Record<string, unknown>;
    expect(body['status']).toBe('done');
    expect(body['publicationId']).toBe('p1');
    putRequest.flush({ status: { publicationId: 'p1', status: 'done' } });
    expect(await putPromise).toBe('done');
  });

  it('lists continue/shelf/history through generated endpoints', async () => {
    authenticate();
    service.continueReading(2, 10).subscribe();
    await tick();
    const continueRequest = http.expectOne(
      (r) => r.urlWithParams === '/api/v1/reading/continue?page=2&pageSize=10',
    );
    continueRequest.flush({ items: [], page: 2, pageSize: 10, hasMore: false, total: 0 });

    service.shelf('done', 1, 20).subscribe();
    await tick();
    const shelfRequest = http.expectOne(
      (r) => r.urlWithParams === '/api/v1/reading/statuses?status=done&page=1&pageSize=20',
    );
    shelfRequest.flush({ items: [], page: 1, pageSize: 20, hasMore: false, total: 0 });

    service.shelf('done', 1, 20, undefined, 'война').subscribe();
    await tick();
    const searchRequest = http.expectOne(
      (r) =>
        r.url.startsWith('/api/v1/reading/statuses?') &&
        new URL(r.url, 'http://localhost').searchParams.get('q') === 'война',
    );
    searchRequest.flush({ items: [], page: 1, pageSize: 20, hasMore: false, total: 0 });

    service.history(1, 20).subscribe();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/reading/history'))
      .flush({ items: [], page: 1, pageSize: 20, hasMore: false, total: 0 });
  });

  it('manages reading annotations through generated endpoints', async () => {
    authenticate();

    service.annotations('f1', 1, 200).subscribe();
    await tick();
    http
      .expectOne(
        (r) => r.urlWithParams === '/api/v1/reading/annotations?fileId=f1&page=1&pageSize=200',
      )
      .flush({ items: [], page: 1, pageSize: 200, hasMore: false, total: 0 });

    const createPromise = service.createAnnotation({
      fileId: 'f1',
      kind: 'note',
      locator: toLocator('/6/2!/4'),
      excerpt: 'контекст',
      body: 'мысль',
    });
    await tick();
    const createRequest = http.expectOne(
      (r) => r.url === '/api/v1/reading/annotations' && r.method === 'POST',
    );
    const createBody = JSON.parse(createRequest.request.body as string) as Record<string, unknown>;
    expect(createBody).toMatchObject({
      fileId: 'f1',
      kind: 'note',
      locator: { type: 'cfi', cfi: '/6/2!/4' },
      excerpt: 'контекст',
      body: 'мысль',
    });
    expect(typeof createBody['deviceId']).toBe('string');
    createRequest.flush({
      annotation: { id: 'a1', kind: 'note', locator: { type: 'cfi', cfi: '/6/2!/4' } },
    });
    expect((await createPromise)?.id).toBe('a1');

    const patchPromise = service.updateAnnotation('a1', { body: 'вторая редакция' });
    await tick();
    const patchRequest = http.expectOne(
      (r) => r.url === '/api/v1/reading/annotations' && r.method === 'PATCH',
    );
    expect(JSON.parse(patchRequest.request.body as string)).toMatchObject({
      annotationId: 'a1',
      body: 'вторая редакция',
    });
    patchRequest.flush({ annotation: { id: 'a1', kind: 'note', body: 'вторая редакция' } });
    expect((await patchPromise)?.body).toBe('вторая редакция');

    const deletePromise = service.deleteAnnotation('a1');
    await tick();
    const deleteRequest = http.expectOne(
      (r) => r.url === '/api/v1/reading/annotations/delete' && r.method === 'POST',
    );
    expect(JSON.parse(deleteRequest.request.body as string)).toEqual({ annotationId: 'a1' });
    deleteRequest.flush({ ok: true });
    expect(await deletePromise).toBe(true);
  });

  it('maps annotation failures to null/false (best-effort)', async () => {
    authenticate();
    const createPromise = service.createAnnotation({
      fileId: 'f1',
      kind: 'highlight',
      locator: toLocator('/6/2'),
    });
    await tick();
    http
      .expectOne((r) => r.url === '/api/v1/reading/annotations' && r.method === 'POST')
      .flush({ error: 'boom' }, { status: 500, statusText: 'Server Error' });
    expect(await createPromise).toBeNull();

    const deletePromise = service.deleteAnnotation('a1');
    await tick();
    http
      .expectOne((r) => r.url === '/api/v1/reading/annotations/delete')
      .flush({ error: 'boom' }, { status: 500, statusText: 'Server Error' });
    expect(await deletePromise).toBe(false);
  });
});
