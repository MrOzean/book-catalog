import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from '@app/services/auth/auth-store';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { ReaderAnnotationsStore, docFromServer, newLocalId } from './reader-annotations';
import { cfiLocator } from './reader-locator';

const tick = async (): Promise<void> => {
  for (let i = 0; i < 8; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

const USER_A = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'a',
  role: 'reader' as const,
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z',
};
const USER_B = { ...USER_A, id: '22222222-2222-2222-2222-222222222222', login: 'b' };

describe('ReaderAnnotationsStore', () => {
  let store: ReaderAnnotationsStore;
  let sync: SyncGateway;
  let http: HttpTestingController;
  let authStore: AuthStore;

  beforeEach(() => {
    OpenAPI.BASE = '';
    resetLocalCollectionsForTests();
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    store = TestBed.inject(ReaderAnnotationsStore);
    sync = TestBed.inject(SyncGateway);
    http = TestBed.inject(HttpTestingController);
    authStore = TestBed.inject(AuthStore);
    authStore.state.set('authenticated');
    authStore.applyUser(USER_A);
  });

  afterEach(() => {
    http.verify();
  });

  function flushPull(changes: unknown[] = []): void {
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes, nextCursor: 1, hasMore: false });
  }

  it('generates valid unique local UUIDs', () => {
    const a = newLocalId();
    const b = newLocalId();
    expect(a).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    expect(a).not.toBe(b);
  });

  it('keeps page and unknown server locators opaque', () => {
    const page = { type: 'page', page: 7, total: 20, section: { href: 'chapter.xhtml', index: 2 } };
    expect(
      docFromServer({ id: 'page-1', kind: 'bookmark', locator: page }, USER_A.id, 'file-1'),
    ).toMatchObject({
      locator: page,
      synced: true,
      dirty: false,
    });

    const future = { type: 'future-engine', payload: { offset: 42 }, version: '1' };
    expect(
      docFromServer({ id: 'future-1', kind: 'note', locator: future }, USER_A.id, 'file-1')
        ?.locator,
    ).toEqual(future);
    expect(
      docFromServer(
        { id: 'broken', kind: 'bookmark', locator: { type: ' ' } },
        USER_A.id,
        'file-1',
      ),
    ).toBeNull();
  });

  it('queues an offline create, syncs it via push keeping local id and upgrades a highlight to a note', async () => {
    const doc = await store.create({
      fileId: 'file-1',
      kind: 'highlight',
      locator: cfiLocator('/6/2'),
      color: '#ffcc00',
      excerpt: 'текст',
    });
    expect(doc?.synced).toBe(false);
    await tick();
    http.expectNone('/api/v1/reading/annotations');

    const push = http.expectOne('/api/v1/sync/push');
    const body = JSON.parse(push.request.body as string);
    expect(body.operations).toHaveLength(1);
    expect(body.operations[0]).toMatchObject({
      entityType: 'annotation',
      entityId: doc!.id,
      operation: 'upsert',
      baseVersion: 0,
    });
    push.flush({
      results: [
        {
          operationId: body.operations[0].operationId,
          status: 'applied',
          entity: {
            id: doc!.id,
            fileId: 'file-1',
            kind: 'highlight',
            locator: { type: 'cfi', cfi: '/6/2' },
            color: '#ffcc00',
            excerpt: 'текст',
            version: 1,
            createdAt: '2026-12-09T10:00:00.000Z',
            updatedAt: '2026-12-09T10:00:00.000Z',
          },
        },
      ],
      nextCursor: 1,
    });
    await tick();
    flushPull();
    await tick();

    // Локальный UUID сохранился — подмена серверным id больше не нужна.
    const syncedDocs = await store.listLocal('file-1');
    expect(syncedDocs).toHaveLength(1);
    expect(syncedDocs[0]).toMatchObject({ id: doc!.id, version: 1, dirty: false, synced: true });

    // Добавление текста к выделению локально делает его заметкой.
    const updated = await store.update(doc!.id, { body: 'комментарий' });
    expect(updated?.kind).toBe('note');
    await tick();
    const patch = http.expectOne('/api/v1/sync/push');
    const patchBody = JSON.parse(patch.request.body as string);
    expect(patchBody.operations[0]).toMatchObject({
      entityType: 'annotation',
      entityId: doc!.id,
      operation: 'upsert',
      baseVersion: 1,
      data: { body: 'комментарий', kind: 'note' },
    });
    patch.flush({
      results: [
        {
          operationId: patchBody.operations[0].operationId,
          status: 'applied',
          entity: {
            id: doc!.id,
            fileId: 'file-1',
            kind: 'note',
            locator: { type: 'cfi', cfi: '/6/2' },
            color: '#ffcc00',
            body: 'комментарий',
            version: 2,
            createdAt: '2026-12-09T10:00:00.000Z',
            updatedAt: '2026-12-09T10:05:00.000Z',
          },
        },
      ],
      nextCursor: 2,
    });
    await tick();
    flushPull();
    await tick();
    expect((await store.listLocal('file-1'))[0]).toMatchObject({
      kind: 'note',
      body: 'комментарий',
      dirty: false,
      version: 2,
    });
  });

  it('removes an unsynced annotation locally without sending a delete', async () => {
    const doc = await store.create({
      fileId: 'file-1',
      kind: 'bookmark',
      locator: cfiLocator('/6/4'),
    });
    await tick();
    // Автоматический push после create упал (офлайн) — операция осталась в outbox.
    http
      .expectOne('/api/v1/sync/push')
      .flush({ error: 'offline' }, { status: 0, statusText: 'Offline' });
    await tick();

    expect(await store.remove(doc!.id)).toBe(true);
    const flushing = store.flush();
    await tick();
    flushPull();
    await flushing;
    expect(await store.listLocal('file-1')).toEqual([]);
    expect(sync.pendingCount()).toBe(0);
    http.expectNone('/api/v1/sync/push');
  });

  it('keeps offline edits when the server is unreachable and isolates users', async () => {
    const pending = store.reconcile('file-1');
    await tick();
    http
      .expectOne((req) => req.url.startsWith('/api/v1/reading/annotations'))
      .flush({ error: 'offline' }, { status: 0, statusText: 'Offline' });
    await tick();
    expect(await pending).toEqual([]);

    await store.create({
      fileId: 'file-1',
      kind: 'bookmark',
      locator: cfiLocator('/6/4'),
      excerpt: 'метка',
    });
    await tick();
    http
      .expectOne('/api/v1/sync/push')
      .flush({ error: 'offline' }, { status: 0, statusText: 'Offline' });
    await tick();

    authStore.applyUser(USER_B);
    expect(await store.listLocal('file-1')).toEqual([]);
    authStore.applyUser(USER_A);
    const restored = await store.listLocal('file-1');
    expect(restored).toHaveLength(1);
    expect(restored[0].dirty).toBe(true);
  });
});
