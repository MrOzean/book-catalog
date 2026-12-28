import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { of } from 'rxjs';

import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import { ComicsService } from '@app/api/generated/services/ComicsService';
import { PublicationsService } from '@app/api/generated/services/PublicationsService';
import { AuthStore } from '@app/services/auth/auth-store';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { DeviceService } from '@app/services/device/device.service';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingCacheService } from '@app/services/reading/reading-cache.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SyncClock } from '@app/services/sync/sync-clock.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { ShelvesStore, seriesShelfItemId, shelfItemId } from './shelves.service';

const USER = { id: 'user-shelves-series', login: 'reader', role: 'reader' };
const SHELF_ID = '84658de5-a3a2-4f86-abe1-7575b872852c';
const SERIES_A = '01a1f1c7-3cb7-7cd8-bef5-64fc2cdfa666';
const SERIES_B = 'a7c9d1c8-1381-53de-b778-28ab9b42a8f8';

describe('ShelvesStore series items', () => {
  let enqueue: ReturnType<typeof vi.fn>;
  let comicsApi: { postApiV1ComicsSeriesBatch: ReturnType<typeof vi.fn> };
  let online: ReturnType<typeof signal<boolean>>;

  beforeEach(() => {
    resetLocalCollectionsForTests();
    enqueue = vi.fn(async () => undefined);
    comicsApi = {
      postApiV1ComicsSeriesBatch: vi.fn(({ request }: { request: { ids: string[] } }) =>
        of({ items: request.ids.map((id) => ({ id, name: `Series ${id}` })) }),
      ),
    };
    online = signal(false);

    let stampSeq = 0;
    TestBed.configureTestingModule({
      providers: [
        { provide: AuthStore, useValue: { user: signal(USER) } },
        { provide: DeviceService, useValue: { id: 'device-shelves' } },
        { provide: ReadingStateService, useValue: { enabled: signal(true) } },
        { provide: NetworkStatus, useValue: { online } },
        {
          provide: SyncGateway,
          useValue: {
            enqueue,
            migrateLegacyShelfItemIds: vi.fn(async () => undefined),
            onDidApply: () => () => undefined,
          },
        },
        {
          provide: SyncClock,
          useValue: {
            stamp: () => {
              stampSeq += 1;
              return {
                updatedAt: new Date(Date.UTC(2026, 11, 20, 10, 0, stampSeq)).toISOString(),
                hlc: `${String(1_000_000n * BigInt(stampSeq)).padStart(20, '0')}:000000000:device-shelves`,
              };
            },
          },
        },
        { provide: ComicsService, useValue: comicsApi },
        { provide: PublicationsService, useValue: {} },
        { provide: ReadingCacheService, useValue: { findPublication: vi.fn(async () => null) } },
        { provide: DownloadManager, useValue: { items: signal([]), ready: vi.fn(async () => undefined) } },
      ],
    });
  });

  it('adds a series idempotently and pushes only seriesId (never publicationId) in shelfItem data', async () => {
    const store = TestBed.inject(ShelvesStore);
    const created = await store.addSeriesToShelf(SHELF_ID, SERIES_A, {
      name: 'One Piece',
      coverFileId: 'cover-1',
    });

    expect(created).toMatchObject({
      id: seriesShelfItemId(SHELF_ID, SERIES_A),
      shelfId: SHELF_ID,
      seriesId: SERIES_A,
      seriesName: 'One Piece',
      seriesCoverFileId: 'cover-1',
    });
    expect(created?.publicationId).toBeUndefined();

    const itemData = enqueue.mock.calls[0][0].data as Record<string, unknown>;
    expect(itemData['seriesId']).toBe(SERIES_A);
    expect('publicationId' in itemData).toBe(false);

    // Повторное добавление идемпотентно — нового элемента и операции нет.
    enqueue.mockClear();
    const again = await store.addSeriesToShelf(SHELF_ID, SERIES_A);
    expect(again?.id).toBe(created?.id);
    expect(enqueue).not.toHaveBeenCalled();

    expect(await store.seriesMembership(SERIES_A)).toEqual(new Set([SHELF_ID]));
    expect(await store.membership(SERIES_A)).toEqual(new Set());

    await store.setSeriesMembership(SHELF_ID, SERIES_A, false);
    expect(await store.seriesMembership(SERIES_A)).toEqual(new Set());
    expect(enqueue).toHaveBeenCalledWith(expect.objectContaining({ entityType: 'shelfItem', operation: 'delete' }));
  });

  it('preserves seriesId on reorder outbox data for series items and publicationId for issues', async () => {
    const store = TestBed.inject(ShelvesStore);
    const seriesItem = await store.addSeriesToShelf(SHELF_ID, SERIES_A);
    const issueItem = await store.addToShelf(SHELF_ID, 'pub-100');
    enqueue.mockClear();

    await store.reorderShelf(SHELF_ID, [issueItem!.id, seriesItem!.id]);

    const upserts = enqueue.mock.calls
      .map(([call]) => call as { entityId: string; data?: Record<string, unknown> })
      .filter((call) => call.data?.['position']);
    expect(upserts).toHaveLength(2);
    const seriesUpsert = upserts.find((call) => call.entityId === seriesItem!.id);
    const issueUpsert = upserts.find((call) => call.entityId === issueItem!.id);
    expect(seriesUpsert?.data?.['seriesId']).toBe(SERIES_A);
    expect(seriesUpsert?.data && 'publicationId' in seriesUpsert.data).toBe(false);
    expect(issueUpsert?.data?.['publicationId']).toBe('pub-100');
    expect(issueUpsert?.data && 'seriesId' in issueUpsert.data).toBe(false);
    expect(shelfItemId(SHELF_ID, SERIES_A)).not.toBe(seriesShelfItemId(SHELF_ID, SERIES_A));
  });

  it('hydrates series via batch API (chunks of 200), caches snapshots and serves offline cache', async () => {
    online.set(true);
    const ids = Array.from({ length: 205 }, (_, index) => `series-${index}`);
    const store = TestBed.inject(ShelvesStore);
    const hydrated = await store.hydrateSeries(ids);
    expect(hydrated.size).toBe(205);
    expect(comicsApi.postApiV1ComicsSeriesBatch).toHaveBeenCalledTimes(2);
    expect(comicsApi.postApiV1ComicsSeriesBatch.mock.calls[0][0].request.ids).toHaveLength(200);
    expect(comicsApi.postApiV1ComicsSeriesBatch.mock.calls[1][0].request.ids).toHaveLength(5);

    // Офлайн: новые серии не грузятся, ранее увиденные берутся из снимка.
    online.set(false);
    comicsApi.postApiV1ComicsSeriesBatch.mockClear();
    const offline = await store.hydrateSeries(['series-1', 'never-seen']);
    expect(comicsApi.postApiV1ComicsSeriesBatch).not.toHaveBeenCalled();
    expect(offline.get('series-1')?.id).toBe('series-1');
    expect(offline.has('never-seen')).toBe(false);
  });

  it('survives hydrateSeries chunk API failures using cached snapshot', async () => {
    online.set(true);
    const store = TestBed.inject(ShelvesStore);
    await store.hydrateSeries([SERIES_A]);
    comicsApi.postApiV1ComicsSeriesBatch.mockImplementationOnce(() => {
      throw new Error('network');
    });
    const map = await store.hydrateSeries([SERIES_A]);
    expect(map.get(SERIES_A)?.id).toBe(SERIES_A);
  });

  it('uses catalog_ComicSeries shape from batch responses', async () => {
    online.set(true);
    const items: catalog_ComicSeries[] = [{ id: SERIES_B, name: 'Chainsaw Man' }];
    comicsApi.postApiV1ComicsSeriesBatch.mockReturnValueOnce(of({ items }));
    const store = TestBed.inject(ShelvesStore);
    expect((await store.hydrateSeries([SERIES_B])).get(SERIES_B)?.name).toBe('Chainsaw Man');
  });
});
