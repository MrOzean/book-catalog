import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { OpenAPI } from '@app/api/generated';
import type { syncer_Entry } from '@app/api/generated/models/syncer_Entry';
import { AuthStore } from '@app/services/auth/auth-store';
import { createLocalCollection, resetLocalCollectionsForTests } from '@app/services/local-db';
import type { ShelfDoc, ShelfItemDoc, SmartListDoc } from '@app/services/reading/shelves.service';
import type { SeriesStatusDoc } from '@app/services/reading/series-status.service';
import type { OutboxDoc } from './sync-types';
import { ReaderPositionService } from '@app/services/reading/reader-position';
import { ReaderAnnotationsStore } from '@app/services/reading/reader-annotations';
import { cfiLocator } from '@app/services/reading/reader-locator';
import { SyncGateway } from './sync-gateway.service';
import { SyncClock } from './sync-clock.service';

const tick = async (): Promise<void> => {
  for (let i = 0; i < 8; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

const USER = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'reader',
  role: 'reader' as const,
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z',
};

describe('SyncGateway', () => {
  let http: HttpTestingController;
  let gateway: SyncGateway;
  let authStore: AuthStore;

  beforeEach(() => {
    OpenAPI.BASE = '';
    resetLocalCollectionsForTests();
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()],
    });
    http = TestBed.inject(HttpTestingController);
    gateway = TestBed.inject(SyncGateway);
    authStore = TestBed.inject(AuthStore);
    authStore.applyUser(USER);
    authStore.state.set('authenticated');
  });

  afterEach(() => {
    http.verify();
  });

  it('coalesces repeated updates into one outbox operation and pushes then pulls', async () => {
    const first = gateway.enqueue({
      entityType: 'progress',
      entityId: 'file-1',
      operation: 'upsert',
      updatedAt: '2026-12-12T10:00:00.000Z',
      data: { locator: cfiLocator('/6/2'), fraction: 0.1 },
    });
    const second = gateway.enqueue({
      entityType: 'progress',
      entityId: 'file-1',
      operation: 'upsert',
      updatedAt: '2026-12-12T10:01:00.000Z',
      data: { locator: cfiLocator('/6/4'), fraction: 0.2 },
    });
    await Promise.all([first, second]);
    expect(gateway.pendingCount()).toBe(1);

    const cycle = gateway.syncNow();
    await tick();
    const push = http.expectOne('/api/v1/sync/push');
    const body = JSON.parse(push.request.body as string);
    expect(body.operations).toHaveLength(1);
    expect(body.operations[0].data).toEqual({
      locator: { type: 'cfi', cfi: '/6/4' },
      fraction: 0.2,
    });
    push.flush({
      results: [{ operationId: body.operations[0].operationId, status: 'applied' }],
      nextCursor: 1,
    });
    await tick();

    const remoteProgress: syncer_Entry = {
      seq: 1,
      entityType: 'progress',
      entityId: 'file-2',
      operation: 'upsert',
      payload: {
        fileId: 'file-2',
        fraction: 0.75,
        locator: { type: 'cfi', cfi: '/6/10' },
        updatedAt: '2026-12-12T11:00:00.000Z',
        deviceId: 'other-device',
      },
      createdAt: '2026-12-12T11:00:00.000Z',
    };
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [remoteProgress],
        nextCursor: 1,
        hasMore: false,
      });
    await cycle;

    expect(gateway.pendingCount()).toBe(0);
    const position = await TestBed.inject(ReaderPositionService).positionOf('file-2');
    expect(position).toMatchObject({
      locator: { type: 'cfi', cfi: '/6/10' },
      fraction: 0.75,
      updatedAt: '2026-12-12T11:00:00.000Z',
    });
  });

  it('migrates legacy 44-character shelfItem ids in the local cache and outbox', async () => {
    const legacyId = 'a7c9d1c8-1381-53de-b778-28ab9b42a8f8547d1c76';
    const canonicalId = 'a7c9d1c8-1381-53de-b778-28ab9b42a8f8';
    const shelfId = '84658de5-a3a2-4f86-abe1-7575b872852c';
    const publicationId = '01a1f1c7-3cb7-7cd8-bef5-64fc2cdfa666';
    const shelfItems = createLocalCollection<ShelfItemDoc>('shelfItems');
    const outbox = createLocalCollection<OutboxDoc>('syncOutbox');
    await shelfItems.ready();
    await outbox.ready();
    await shelfItems.insert({
      id: legacyId,
      userId: USER.id,
      shelfId,
      publicationId,
      position: '00000001',
      addedAt: '2026-12-17T04:25:23.315Z',
      version: 0,
      updatedAt: '2026-12-17T04:25:23.315Z',
      deviceId: 'device-1',
      dirty: true,
    });
    await outbox.insert({
      id: `${USER.id}:shelfItem:${legacyId}`,
      operationId: '3c37930e-dda7-44f4-8ec8-3c0cfbcef271',
      userId: USER.id,
      entityType: 'shelfItem',
      entityId: legacyId,
      operation: 'upsert',
      baseVersion: 0,
      updatedAt: '2026-12-17T04:25:23.315Z',
      deviceId: 'device-1',
      data: { shelfId, publicationId, position: '00000001' },
      createdAt: '2026-12-17T04:25:23.315Z',
    });

    await gateway.migrateLegacyShelfItemIds();

    expect(await shelfItems.findOne({ id: legacyId }, { async: true })).toBeFalsy();
    expect(await shelfItems.findOne({ id: canonicalId }, { async: true })).toMatchObject({
      id: canonicalId,
      shelfId,
      publicationId,
    });
    expect(
      await outbox.findOne({ id: `${USER.id}:shelfItem:${legacyId}` }, { async: true }),
    ).toBeFalsy();
    expect(
      await outbox.findOne({ id: `${USER.id}:shelfItem:${canonicalId}` }, { async: true }),
    ).toMatchObject({ entityId: canonicalId });

    const cycle = gateway.syncNow();
    await tick();
    const push = http.expectOne('/api/v1/sync/push');
    const body = JSON.parse(push.request.body as string);
    expect(body.operations).toHaveLength(1);
    expect(body.operations[0].entityId).toBe(canonicalId);
    push.flush({
      results: [{ operationId: body.operations[0].operationId, status: 'applied' }],
      nextCursor: 1,
    });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes: [], nextCursor: 1, hasMore: false });
    await cycle;
  });

  it('round-trips opaque page locators for progress and annotations', async () => {
    const progressLocator = {
      type: 'page',
      page: 12,
      total: 80,
      section: { href: 'chapter-2.xhtml', index: 1 },
    };
    const annotationLocator = { type: 'page', page: 13, total: 80, label: 'закладка' };
    const cycle = gateway.syncNow();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [
          {
            seq: 1,
            entityType: 'progress',
            entityId: 'file-page',
            operation: 'upsert',
            payload: {
              fileId: 'file-page',
              fraction: 0.15,
              locator: progressLocator,
              updatedAt: '2026-12-12T11:00:00.000Z',
              deviceId: 'other-device',
            },
          },
          {
            seq: 2,
            entityType: 'annotation',
            entityId: 'ann-page',
            operation: 'upsert',
            payload: {
              id: 'ann-page',
              fileId: 'file-page',
              kind: 'bookmark',
              locator: annotationLocator,
              version: 1,
              createdAt: '2026-12-12T11:01:00.000Z',
              updatedAt: '2026-12-12T11:01:00.000Z',
            },
          },
        ],
        nextCursor: 2,
        hasMore: false,
      });
    await cycle;

    expect((await TestBed.inject(ReaderPositionService).positionOf('file-page'))?.locator).toEqual(
      progressLocator,
    );
    const annotations = await TestBed.inject(ReaderAnnotationsStore).listLocal('file-page');
    expect(annotations).toHaveLength(1);
    expect(annotations[0].locator).toEqual(annotationLocator);
  });

  it('applies remote annotation deletes and does not overwrite a newer pending local edit', async () => {
    const annotations = TestBed.inject(ReaderAnnotationsStore);
    const local = await annotations.create({
      fileId: 'file-1',
      kind: 'bookmark',
      locator: cfiLocator('/6/2'),
      excerpt: 'локальная правка',
    });
    await tick();
    http
      .expectOne('/api/v1/sync/push')
      .flush({ error: 'offline' }, { status: 0, statusText: 'Offline' });
    await tick();

    const localEditTime = local!.updatedAt;
    const cycle = gateway.syncNow();
    await tick();
    // Входящая правка СТАРЕЕ неотправленной локальной — не затирает её.
    const staleEdit: syncer_Entry = {
      seq: 2,
      entityType: 'annotation',
      entityId: local!.id,
      operation: 'upsert',
      payload: {
        id: local!.id,
        fileId: 'file-1',
        kind: 'bookmark',
        locator: { type: 'cfi', cfi: '/6/99' },
        excerpt: 'старая серверная',
        updatedAt: '2020-01-01T00:00:00.000Z',
      },
    };
    const remoteDelete: syncer_Entry = {
      seq: 3,
      entityType: 'annotation',
      entityId: 'ann-deleted',
      operation: 'delete',
      payload: { id: 'ann-deleted', deletedAt: '2026-12-12T12:00:00.000Z' },
    };
    http
      .expectOne('/api/v1/sync/push')
      .flush({ error: 'offline' }, { status: 0, statusText: 'Offline' });
    await cycle;

    // Повторный цикл: push снова упал, pull получил изменения.
    const cycle2 = gateway.syncNow();
    await tick();
    http.expectOne('/api/v1/sync/push').flush({ results: [], nextCursor: 0 });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [staleEdit, remoteDelete],
        nextCursor: 3,
        hasMore: false,
      });
    await cycle2;

    const list = await annotations.listLocal('file-1');
    expect(list).toHaveLength(1);
    expect(list[0]).toMatchObject({
      id: local!.id,
      updatedAt: localEditTime,
      excerpt: 'локальная правка',
      dirty: true,
    });
  });

  it('wakes pull on SSE change events and closes the stream when the session ends', async () => {
    class FakeEventSource {
      static instances: FakeEventSource[] = [];
      private readonly listeners = new Map<string, () => void>();
      closed = false;
      constructor(readonly url: string) {
        FakeEventSource.instances.push(this);
      }
      addEventListener(type: string, listener: () => void): void {
        this.listeners.set(type, listener);
      }
      emit(type: string): void {
        this.listeners.get(type)?.();
      }
      close(): void {
        this.closed = true;
      }
    }
    vi.stubGlobal('EventSource', FakeEventSource);
    try {
      // Смена userId перезапускает effect и открывает SSE-поток нового пользователя.
      authStore.applyUser({ ...USER, id: '22222222-2222-2222-2222-222222222222' });
      await tick();
      const source = FakeEventSource.instances.at(-1);
      expect(source?.url).toBe('/api/v1/sync/events');

      const remote: syncer_Entry = {
        seq: 5,
        entityType: 'progress',
        entityId: 'file-sse',
        operation: 'upsert',
        payload: {
          fileId: 'file-sse',
          fraction: 0.6,
          locator: { type: 'cfi', cfi: '/6/8' },
          updatedAt: '2026-12-12T12:00:00.000Z',
        },
      };
      source?.emit('change');
      await tick();
      http
        .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
        .flush({
          changes: [remote],
          nextCursor: 5,
          hasMore: false,
        });
      await tick();
      expect(await TestBed.inject(ReaderPositionService).positionOf('file-sse')).toMatchObject({
        locator: { type: 'cfi', cfi: '/6/8' },
      });

      authStore.markGuest();
      await tick();
      expect(source?.closed).toBe(true);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('preserves a newer pending edit by rebasing it over the acknowledged in-flight op', async () => {
    const firstTime = '2026-12-12T10:00:00.000Z';
    const secondTime = '2026-12-12T10:00:01.000Z';
    await gateway.enqueue({
      entityType: 'annotation',
      entityId: 'ann-1',
      operation: 'upsert',
      baseVersion: 1,
      updatedAt: firstTime,
      data: {
        fileId: 'file-1',
        kind: 'highlight',
        locator: cfiLocator('/6/2'),
        color: '#ffcc00',
        excerpt: 'quote',
        body: 'первая правка',
      },
    });
    const cycle = gateway.syncNow();
    await tick();
    const push1 = http.expectOne('/api/v1/sync/push');
    const firstOpId = JSON.parse(push1.request.body as string).operations[0].operationId;

    // Пользователь успел изменить аннотацию ещё раз, пока первая операция в полёте.
    await gateway.enqueue({
      entityType: 'annotation',
      entityId: 'ann-1',
      operation: 'upsert',
      baseVersion: 1,
      updatedAt: secondTime,
      data: {
        fileId: 'file-1',
        kind: 'highlight',
        locator: cfiLocator('/6/2'),
        color: '#00ff00',
        excerpt: 'quote',
        body: 'вторая правка',
      },
    });
    push1.flush({
      serverTime: '2026-12-12T10:00:05.000Z',
      results: [
        {
          operationId: firstOpId,
          status: 'applied',
          entity: {
            id: 'ann-1',
            fileId: 'file-1',
            kind: 'highlight',
            locator: cfiLocator('/6/2'),
            color: '#ffcc00',
            excerpt: 'quote',
            body: 'первая правка',
            version: 2,
            createdAt: firstTime,
            updatedAt: firstTime,
          },
        },
      ],
      nextCursor: 1,
    });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes: [], nextCursor: 1, hasMore: false, serverTime: '2026-12-12T10:00:05.000Z' });
    await cycle;

    expect(gateway.pendingCount()).toBe(1);

    const cycle2 = gateway.syncNow();
    await tick();
    const push2 = http.expectOne('/api/v1/sync/push');
    const secondOp = JSON.parse(push2.request.body as string).operations[0];
    expect(secondOp.baseVersion).toBe(2);
    expect(secondOp.data.body).toBe('вторая правка');
    push2.flush({
      serverTime: '2026-12-12T10:00:06.000Z',
      results: [{ operationId: secondOp.operationId, status: 'applied' }],
      nextCursor: 2,
    });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes: [], nextCursor: 2, hasMore: false, serverTime: '2026-12-12T10:00:06.000Z' });
    await cycle2;
    expect(gateway.pendingCount()).toBe(0);
  });

  it('ignores late responses after logout and keeps the outbox for the next login', async () => {
    await gateway.enqueue({
      entityType: 'progress',
      entityId: 'file-logout',
      operation: 'upsert',
      updatedAt: '2026-12-12T10:00:00.000Z',
      data: { locator: cfiLocator('/6/2'), fraction: 0.4 },
    });
    const cycle = gateway.syncNow();
    await tick();
    const push = http.expectOne('/api/v1/sync/push');
    const opId = JSON.parse(push.request.body as string).operations[0].operationId;

    authStore.markGuest();
    await tick();
    push.flush({
      serverTime: '2026-12-12T10:00:05.000Z',
      results: [
        {
          operationId: opId,
          status: 'applied',
          entity: {
            fileId: 'file-logout',
            fraction: 0.4,
            locator: cfiLocator('/6/2'),
            updatedAt: '2026-12-12T10:00:00.000Z',
          },
        },
      ],
      nextCursor: 1,
    });
    await cycle;

    const positions = TestBed.inject(ReaderPositionService);
    expect(await positions.positionOf('file-logout')).toBeNull();
    expect(gateway.pendingCount()).toBe(0);

    authStore.applyUser(USER);
    authStore.state.set('authenticated');
    await tick();
    expect(gateway.pendingCount()).toBe(1);
  });

  it('removes a pending local annotation upsert when the server tombstone arrives', async () => {
    const annotations = TestBed.inject(ReaderAnnotationsStore);
    const local = await annotations.create({
      fileId: 'file-1',
      kind: 'bookmark',
      locator: cfiLocator('/6/2'),
      excerpt: 'закладка',
    });
    await tick();
    http
      .expectOne('/api/v1/sync/push')
      .flush({ error: 'offline' }, { status: 0, statusText: 'Offline' });
    await tick();

    const cycle = gateway.syncNow();
    await tick();
    http.expectOne('/api/v1/sync/push').flush({ results: [], nextCursor: 0 });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [
          {
            seq: 1,
            entityType: 'annotation',
            entityId: local!.id,
            operation: 'delete',
            // Метка удаления заведомо старше уехавших часов устройства —
            // tombstone всё равно сильнее офлайн-правки.
            payload: { id: local!.id, deletedAt: '2020-01-01T00:00:00.000Z' },
          },
        ],
        nextCursor: 1,
        hasMore: false,
      });
    await cycle;

    expect(await annotations.listLocal('file-1')).toHaveLength(0);
    expect(gateway.pendingCount()).toBe(0);
  });

  it('clears clean caches on reset from the server while keeping dirty edits', async () => {
    const positions = TestBed.inject(ReaderPositionService);
    await positions.save('file-clean', cfiLocator('cfi-old'), 0.5, '2026-12-01T10:00:00.000Z');
    await positions.save('file-dirty', cfiLocator('cfi-local'), 0.4, '2026-12-12T10:00:00.000Z', {
      dirty: true,
    });
    await gateway.enqueue({
      entityType: 'progress',
      entityId: 'file-dirty',
      operation: 'upsert',
      updatedAt: '2026-12-12T10:00:00.000Z',
      data: { locator: cfiLocator('/6/4'), fraction: 0.4 },
    });

    const cycle = gateway.syncNow();
    await tick();
    http
      .expectOne('/api/v1/sync/push')
      .flush({ error: 'offline' }, { status: 0, statusText: 'Offline' });
    await cycle;

    const cycle2 = gateway.syncNow();
    await tick();
    http.expectOne('/api/v1/sync/push').flush({ results: [], nextCursor: 0 });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        reset: true,
        changes: [],
        nextCursor: 0,
        hasMore: false,
      });
    await cycle2;

    expect(await positions.positionOf('file-clean')).toBeNull();
    expect(await positions.positionOf('file-dirty')).toMatchObject({
      locator: cfiLocator('cfi-local'),
    });
  });

  it('sends HLC in push operations and observes server HLC from responses', async () => {
    const clock = TestBed.inject(SyncClock);
    clock.resetForTests();
    const stamp = clock.stamp();
    await gateway.enqueue({
      entityType: 'progress',
      entityId: 'file-hlc',
      operation: 'upsert',
      updatedAt: stamp.updatedAt,
      hlc: stamp.hlc,
      data: { locator: cfiLocator('/6/2'), fraction: 0.3 },
    });
    const cycle = gateway.syncNow();
    await tick();
    const push = http.expectOne('/api/v1/sync/push');
    const body = JSON.parse(push.request.body as string);
    expect(body.operations[0].hlc).toBe(stamp.hlc);
    const serverPhysical = (BigInt(Date.now()) + 1_000_000n) * 1_000_000n;
    const serverHlc = `${serverPhysical.toString().padStart(20, '0')}:000000001:server`;
    push.flush({
      serverHlc,
      serverTime: new Date(Date.now() + 1_000_000).toISOString(),
      results: [{ operationId: body.operations[0].operationId, status: 'applied' }],
      nextCursor: 1,
    });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes: [], nextCursor: 1, hasMore: false, serverHlc });
    await cycle;
    expect(clock.stamp().hlc > serverHlc).toBe(true);
  });

  it('notifies listeners about pulled status changes without dropping them', async () => {
    const events: string[] = [];
    const unsubscribe = gateway.onDidApply((event) => {
      if (event.entityType === 'status') {
        events.push(`${event.operation}:${event.entityId}`);
      }
    });
    try {
      const cycle = gateway.syncNow();
      await tick();
      http
        .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
        .flush({
          changes: [
            {
              seq: 1,
              entityType: 'status',
              entityId: 'pub-1',
              operation: 'upsert',
              payload: {
                publicationId: 'pub-1',
                status: 'done',
                updatedAt: '2026-12-12T11:00:00.000Z',
                hlc: '00000175000000000000000000:000000000:device-a',
              },
            },
          ],
          nextCursor: 1,
          hasMore: false,
        });
      await cycle;
      expect(events).toEqual(['upsert:pub-1']);
    } finally {
      unsubscribe();
    }
  });

  it('applies pulled shelf entities and cascades a remote shelf delete locally', async () => {
    const shelves = createLocalCollection<ShelfDoc>('shelves');
    const shelfItems = createLocalCollection<ShelfItemDoc>('shelfItems');
    const smartLists = createLocalCollection<SmartListDoc>('smartLists');
    await Promise.all([shelves.ready(), shelfItems.ready(), smartLists.ready()]);
    const shelfId = '84658de5-a3a2-4f86-abe1-7575b872852c';
    const itemId = 'a7c9d1c8-1381-53de-b778-28ab9b42a8f8';
    const listId = 'c5f8a8f0-7f3d-4aa2-9a43-6f5f0f6f0f11';

    const cycle = gateway.syncNow();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [
          {
            seq: 1,
            entityType: 'shelf',
            entityId: shelfId,
            operation: 'upsert',
            payload: {
              id: shelfId,
              name: 'Полка',
              description: '',
              version: 1,
              createdAt: '2026-12-12T10:00:00.000Z',
              updatedAt: '2026-12-12T10:00:00.000Z',
              hlc: '00000170000000000000000000:000000000:device-a',
              deviceId: 'device-a',
            },
          },
          {
            seq: 2,
            entityType: 'shelfItem',
            entityId: itemId,
            operation: 'upsert',
            payload: {
              id: itemId,
              shelfId,
              publicationId: 'pub-1',
              position: '00000001',
              addedAt: '2026-12-12T10:00:00.000Z',
              version: 1,
              updatedAt: '2026-12-12T10:00:00.000Z',
              hlc: '00000170000000000000000001:000000000:device-a',
              deviceId: 'device-a',
            },
          },
          {
            seq: 3,
            entityType: 'smartList',
            entityId: listId,
            operation: 'upsert',
            payload: {
              id: listId,
              name: 'Список',
              rule: { genre: ['sf'] },
              version: 1,
              createdAt: '2026-12-12T10:00:00.000Z',
              updatedAt: '2026-12-12T10:00:00.000Z',
              hlc: '00000170000000000000000002:000000000:device-a',
              deviceId: 'device-a',
            },
          },
        ],
        nextCursor: 3,
        hasMore: false,
      });
    await cycle;

    expect(await shelves.findOne({ id: shelfId }, { async: true })).toMatchObject({
      name: 'Полка',
      dirty: false,
    });
    expect(await shelfItems.findOne({ id: itemId }, { async: true })).toMatchObject({
      shelfId,
      publicationId: 'pub-1',
    });
    expect(await smartLists.findOne({ id: listId }, { async: true })).toMatchObject({
      name: 'Список',
      rule: { genre: ['sf'] },
    });

    const cycle2 = gateway.syncNow();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [
          {
            seq: 4,
            entityType: 'shelf',
            entityId: shelfId,
            operation: 'delete',
            payload: { id: shelfId, deleted: true },
          },
          {
            seq: 5,
            entityType: 'smartList',
            entityId: listId,
            operation: 'delete',
            payload: { id: listId, deleted: true },
          },
        ],
        nextCursor: 5,
        hasMore: false,
      });
    await cycle2;

    expect(await shelves.findOne({ id: shelfId }, { async: true })).toBeFalsy();
    expect(await shelfItems.findOne({ id: itemId }, { async: true })).toBeFalsy();
    expect(await smartLists.findOne({ id: listId }, { async: true })).toBeFalsy();
  });

  it('applies pulled settings and does not overwrite a newer dirty local document', async () => {
    const settings = createLocalCollection<{
      id: string;
      data: Record<string, unknown>;
      dirty: boolean;
    }>('settings');
    await settings.ready();
    await settings.insert({
      id: USER.id,
      data: { ui: { language: 'ru' }, _updatedAt: '2026-12-15T10:00:00.000Z' },
      dirty: true,
    });
    const events: unknown[] = [];
    const unsubscribe = gateway.onDidApply((event) => {
      if (event.entityType === 'settings') {
        events.push(event.data);
      }
    });
    try {
      const cycle = gateway.syncNow();
      await tick();
      http
        .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
        .flush({
          changes: [
            {
              seq: 1,
              entityType: 'settings',
              entityId: USER.id,
              operation: 'upsert',
              payload: {
                userId: USER.id,
                settings: { ui: { language: 'en' }, _updatedAt: '2026-12-12T10:00:00.000Z' },
                updatedAt: '2026-12-12T10:00:00.000Z',
              },
            },
          ],
          nextCursor: 1,
          hasMore: false,
        });
      await cycle;
      expect(events).toHaveLength(0);
      expect(await settings.findOne({ id: USER.id }, { async: true })).toMatchObject({
        data: { ui: { language: 'ru' } },
        dirty: true,
      });

      // Серверный документ новее — применяется и уведомляет подписчиков.
      await settings.updateOne(
        { id: USER.id },
        { $set: { dirty: false, data: { ui: { language: 'ru' }, _updatedAt: '2026-12-01T10:00:00.000Z' } } },
      );
      const cycle2 = gateway.syncNow();
      await tick();
      http
        .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
        .flush({
          changes: [
            {
              seq: 2,
              entityType: 'settings',
              entityId: USER.id,
              operation: 'upsert',
              payload: {
                userId: USER.id,
                settings: { ui: { language: 'en' }, _updatedAt: '2026-12-12T10:00:00.000Z' },
                updatedAt: '2026-12-12T10:00:00.000Z',
              },
            },
          ],
          nextCursor: 2,
          hasMore: false,
        });
      await cycle2;
      expect(events).toHaveLength(1);
      expect(await settings.findOne({ id: USER.id }, { async: true })).toMatchObject({
        data: { ui: { language: 'en' } },
        dirty: false,
      });
    } finally {
      unsubscribe();
    }
  });

  it('keeps a newer pending shelfItem re-add when an older tombstone arrives', async () => {
    const shelfId = '84658de5-a3a2-4f86-abe1-7575b872852c';
    const itemId = 'a7c9d1c8-1381-53de-b778-28ab9b42a8f8';
    const newerHlc = '00000170000000000000000001:000000000:device-a';
    const olderHlc = '00000170000000000000000000:000000000:device-a';
    const shelfItems = createLocalCollection<ShelfItemDoc>('shelfItems');
    await shelfItems.ready();
    await shelfItems.insert({
      id: itemId,
      userId: USER.id,
      shelfId,
      publicationId: 'pub-1',
      position: '00000001',
      addedAt: '2026-12-12T10:00:01.000Z',
      version: 0,
      updatedAt: '2026-12-12T10:00:01.000Z',
      hlc: newerHlc,
      deviceId: 'device-a',
      dirty: true,
    });
    await gateway.enqueue({
      entityType: 'shelfItem',
      entityId: itemId,
      operation: 'upsert',
      updatedAt: '2026-12-12T10:00:01.000Z',
      hlc: newerHlc,
      data: { shelfId, publicationId: 'pub-1', position: '00000001' },
    });

    const cycle = gateway.syncNow();
    await tick();
    // Ответ без результата операции — pending остаётся в outbox до pull.
    http.expectOne('/api/v1/sync/push').flush({ results: [], nextCursor: 0 });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [
          {
            seq: 1,
            entityType: 'shelfItem',
            entityId: itemId,
            operation: 'delete',
            payload: {
              id: itemId,
              shelfId,
              deletedAt: '2026-12-12T10:00:00.000Z',
              hlc: olderHlc,
            },
          },
        ],
        nextCursor: 1,
        hasMore: false,
      });
    await cycle;

    expect(await shelfItems.findOne({ id: itemId }, { async: true })).toBeTruthy();
    expect(gateway.pendingCount()).toBe(1);
  });

  it('keeps an operation in the outbox when the push response has no result for it', async () => {
    await gateway.enqueue({
      entityType: 'progress',
      entityId: 'file-missing-result',
      operation: 'upsert',
      updatedAt: '2026-12-12T10:00:00.000Z',
      data: { locator: cfiLocator('/6/2'), fraction: 0.2 },
    });
    const cycle = gateway.syncNow();
    await tick();
    http.expectOne('/api/v1/sync/push').flush({ results: [], nextCursor: 0 });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes: [], nextCursor: 0, hasMore: false });
    await cycle;
    expect(gateway.pendingCount()).toBe(1);
  });

  it('pushes seriesStatus upsert with series UUID and applies server ack and tombstone', async () => {
    const seriesId = '84658de5-a3a2-4f86-abe1-7575b872852c';
    const hlc = '00000170000000000000000010:000000000:device-a';
    const collection = createLocalCollection<SeriesStatusDoc>('seriesStatuses');
    await collection.ready();
    await collection.insert({
      id: `${USER.id}:${seriesId}`,
      userId: USER.id,
      seriesId,
      status: 'want',
      updatedAt: '2026-12-12T10:00:00.000Z',
      hlc,
      deviceId: 'device-a',
      seriesName: 'Local label',
      dirty: true,
    });
    await gateway.enqueue({
      entityType: 'seriesStatus',
      entityId: seriesId,
      operation: 'upsert',
      updatedAt: '2026-12-12T10:00:00.000Z',
      hlc,
      data: { status: 'want' },
    });

    const cycle = gateway.syncNow();
    await tick();
    const push = http.expectOne('/api/v1/sync/push');
    const body = JSON.parse(push.request.body as string);
    expect(body.operations).toHaveLength(1);
    expect(body.operations[0]).toMatchObject({
      entityType: 'seriesStatus',
      entityId: seriesId,
      operation: 'upsert',
      data: { status: 'want' },
    });
    push.flush({
      results: [
        {
          operationId: body.operations[0].operationId,
          status: 'applied',
          entity: {
            seriesId,
            status: 'want',
            updatedAt: '2026-12-12T10:00:00.000Z',
            hlc,
            deviceId: 'device-a',
          },
        },
      ],
      nextCursor: 1,
    });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [
          {
            seq: 2,
            entityType: 'seriesStatus',
            entityId: seriesId,
            operation: 'upsert',
            payload: {
              seriesId,
              status: 'done',
              updatedAt: '2026-12-12T11:00:00.000Z',
              hlc: '00000170000000000000000011:000000000:device-a',
              deviceId: 'device-b',
            },
          },
        ],
        nextCursor: 2,
        hasMore: false,
      });
    await cycle;

    expect(gateway.pendingCount()).toBe(0);
    // seriesName сохраняется локальным снимком при серверных upsert.
    expect(await collection.findOne({ id: `${USER.id}:${seriesId}` }, { async: true })).toMatchObject({
      status: 'done',
      dirty: false,
      seriesName: 'Local label',
    });

    // Tombstone из pull удаляет локальную запись.
    const cycle2 = gateway.syncNow();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [
          {
            seq: 3,
            entityType: 'seriesStatus',
            entityId: seriesId,
            operation: 'delete',
            payload: {
              seriesId,
              deleted: true,
              deletedAt: '2026-12-12T12:00:00.000Z',
              hlc: '00000170000000000000000012:000000000:device-b',
            },
          },
        ],
        nextCursor: 3,
        hasMore: false,
      });
    await cycle2;
    expect(await collection.findOne({ id: `${USER.id}:${seriesId}` }, { async: true })).toBeFalsy();
  });

  it('guards seriesStatus with pending LWW and removes local doc on conflict status none / reset', async () => {
    const seriesId = '01a1f1c7-3cb7-7cd8-bef5-64fc2cdfa666';
    const localHlc = '00000170000000000000000020:000000000:device-a';
    const oldHlc = '00000170000000000000000010:000000000:device-b';
    const collection = createLocalCollection<SeriesStatusDoc>('seriesStatuses');
    await collection.ready();

    await gateway.enqueue({
      entityType: 'seriesStatus',
      entityId: seriesId,
      operation: 'upsert',
      updatedAt: '2026-12-12T10:00:00.000Z',
      hlc: localHlc,
      data: { status: 'reading' },
    });
    // Отправка уходит без результата по операции — pending остаётся в outbox.
    const cycle = gateway.syncNow();
    await tick();
    http.expectOne('/api/v1/sync/push').flush({ results: [], nextCursor: 0 });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [
          {
            seq: 1,
            entityType: 'seriesStatus',
            entityId: seriesId,
            operation: 'upsert',
            payload: {
              seriesId,
              status: 'done',
              updatedAt: '2026-12-11T10:00:00.000Z',
              hlc: oldHlc,
            },
          },
        ],
        nextCursor: 1,
        hasMore: false,
      });
    await cycle;
    // Pending правка не затёрта старой серверной.
    expect(await collection.findOne({ id: `${USER.id}:${seriesId}` }, { async: true })).toBeFalsy();
    expect(gateway.pendingCount()).toBe(1);

    // Свежий ответ push (conflict/tombstone blocked upsert с status 'none') снимает локальный статус.
    await collection.insert({
      id: `${USER.id}:${seriesId}`,
      userId: USER.id,
      seriesId,
      status: 'reading',
      updatedAt: '2026-12-12T10:00:00.000Z',
      hlc: localHlc,
      deviceId: 'device-a',
      dirty: true,
    });
    const cycle2 = gateway.syncNow();
    await tick();
    const push = http.expectOne('/api/v1/sync/push');
    const body = JSON.parse(push.request.body as string);
    push.flush({
      results: [
        {
          operationId: body.operations[0].operationId,
          status: 'conflict',
          entity: { seriesId, status: 'none', deleted: true, updatedAt: '2026-12-12T10:05:00.000Z', hlc: localHlc },
        },
      ],
      nextCursor: 2,
    });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes: [], nextCursor: 2, hasMore: false });
    await cycle2;
    expect(await collection.findOne({ id: `${USER.id}:${seriesId}` }, { async: true })).toBeFalsy();

    // reset=true чистит только чистые seriesStatuses, dirty сохраняет.
    await collection.insert({
      id: `${USER.id}:clean-series`,
      userId: USER.id,
      seriesId: 'clean-series',
      status: 'want',
      updatedAt: '2026-12-12T10:00:00.000Z',
      deviceId: 'device-b',
      dirty: false,
    });
    await collection.insert({
      id: `${USER.id}:dirty-series`,
      userId: USER.id,
      seriesId: 'dirty-series',
      status: 'done',
      updatedAt: '2026-12-12T10:00:00.000Z',
      deviceId: 'device-a',
      dirty: true,
    });
    const cycle3 = gateway.syncNow();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes: [], nextCursor: 2, hasMore: false, reset: true });
    await cycle3;
    expect(await collection.findOne({ id: `${USER.id}:clean-series` }, { async: true })).toBeFalsy();
    expect(await collection.findOne({ id: `${USER.id}:dirty-series` }, { async: true })).toBeTruthy();
  });

  it('coalesces seriesStatus upsert followed by delete into a clean delete without stale data', async () => {
    const seriesId = '84658de5-a3a2-4f86-abe1-7575b872852c';
    await gateway.enqueue({
      entityType: 'seriesStatus',
      entityId: seriesId,
      operation: 'upsert',
      updatedAt: '2026-12-12T10:00:00.000Z',
      data: { status: 'want' },
    });
    await gateway.enqueue({
      entityType: 'seriesStatus',
      entityId: seriesId,
      operation: 'delete',
      updatedAt: '2026-12-12T10:01:00.000Z',
    });

    const cycle = gateway.syncNow();
    await tick();
    const push = http.expectOne('/api/v1/sync/push');
    const body = JSON.parse(push.request.body as string);
    expect(body.operations).toHaveLength(1);
    expect(body.operations[0].operation).toBe('delete');
    expect(body.operations[0].entityId).toBe(seriesId);
    expect('data' in body.operations[0]).toBe(false);
    push.flush({
      results: [{ operationId: body.operations[0].operationId, status: 'applied' }],
      nextCursor: 1,
    });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes: [], nextCursor: 1, hasMore: false });
    await cycle;
  });

  it('applies shelfItem seriesId payloads and unsets the opposite target field on update', async () => {
    const shelfId = '84658de5-a3a2-4f86-abe1-7575b872852c';
    const itemId = 'a7c9d1c8-1381-53de-b778-28ab9b42a8f8';
    const seriesId = '01a1f1c7-3cb7-7cd8-bef5-64fc2cdfa666';
    const shelfItems = createLocalCollection<ShelfItemDoc>('shelfItems');
    await shelfItems.ready();
    await shelfItems.insert({
      id: itemId,
      userId: USER.id,
      shelfId,
      publicationId: 'old-pub',
      position: '00000001',
      addedAt: '2026-12-12T09:00:00.000Z',
      version: 1,
      updatedAt: '2026-12-12T09:00:00.000Z',
      deviceId: 'device-a',
      dirty: false,
    });

    const cycle = gateway.syncNow();
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({
        changes: [
          {
            seq: 1,
            entityType: 'shelfItem',
            entityId: itemId,
            operation: 'upsert',
            payload: {
              shelfId,
              seriesId,
              position: '00000002',
              addedAt: '2026-12-12T10:00:00.000Z',
              updatedAt: '2026-12-12T10:00:00.000Z',
              hlc: '00000170000000000000000030:000000000:device-b',
            },
          },
        ],
        nextCursor: 1,
        hasMore: false,
      });
    await cycle;

    const item = await shelfItems.findOne({ id: itemId }, { async: true });
    expect(item).toMatchObject({ shelfId, seriesId, position: '00000002' });
    expect(item?.publicationId).toBeUndefined();
  });
});
