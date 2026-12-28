import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService } from '@app/services/device/device.service';
import { createLocalCollection, resetLocalCollectionsForTests } from '@app/services/local-db';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import type { SyncApplyEvent } from '@app/services/sync/sync-types';
import { SyncClock } from '@app/services/sync/sync-clock.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { SeriesStatusStore, type SeriesStatusDoc } from './series-status.service';

const USER = { id: 'user-series-1', login: 'reader', role: 'reader' };
const SERIES_A = '84658de5-a3a2-4f86-abe1-7575b872852c';
const SERIES_B = '01a1f1c7-3cb7-7cd8-bef5-64fc2cdfa666';

describe('SeriesStatusStore', () => {
  let seq = 0;
  let applyListener: ((event: SyncApplyEvent) => void) | null = null;
  let syncMock: {
    enqueue: ReturnType<typeof vi.fn>;
    syncNow: ReturnType<typeof vi.fn>;
    onDidApply: ReturnType<typeof vi.fn>;
  };
  let enabled: ReturnType<typeof signal<boolean>>;
  let online: ReturnType<typeof signal<boolean>>;

  beforeEach(() => {
    resetLocalCollectionsForTests();
    seq = 0;
    applyListener = null;
    enabled = signal(true);
    online = signal(true);
    syncMock = {
      enqueue: vi.fn(async () => undefined),
      syncNow: vi.fn(async () => undefined),
      onDidApply: vi.fn((listener: (event: SyncApplyEvent) => void) => {
        applyListener = listener;
        return () => {
          applyListener = null;
        };
      }),
    };

    TestBed.configureTestingModule({
      providers: [
        { provide: AuthStore, useValue: { user: signal(USER) } },
        { provide: DeviceService, useValue: { id: 'device-test' } },
        { provide: ReadingStateService, useValue: { enabled } },
        { provide: NetworkStatus, useValue: { online } },
        { provide: SyncGateway, useValue: syncMock },
        {
          provide: SyncClock,
          useValue: {
            stamp: () => {
              seq += 1;
              const ms = Date.UTC(2026, 11, 20, 12, 0, seq);
              return {
                updatedAt: new Date(ms).toISOString(),
                hlc: `${String(BigInt(ms) * 1_000_000n).padStart(20, '0')}:000000000:device-test`,
              };
            },
          },
        },
      ],
    });
  });

  it('writes status locally and immediately and enqueues seriesStatus upsert keyed by series UUID', async () => {
    const store = TestBed.inject(SeriesStatusStore);
    TestBed.flushEffects();
    await store.setStatus(SERIES_A, 'reading', 'Batman');

    expect(store.statusOf(SERIES_A)).toBe('reading');
    expect(store.bySeriesId().get(SERIES_A)?.seriesName).toBe('Batman');
    expect(store.bySeriesId().get(SERIES_A)?.dirty).toBe(true);
    expect(syncMock.enqueue).toHaveBeenCalledTimes(1);
    const input = syncMock.enqueue.mock.calls[0][0];
    expect(input).toMatchObject({
      entityType: 'seriesStatus',
      entityId: SERIES_A,
      operation: 'upsert',
      data: { status: 'reading' },
    });
    expect(input.entityId).toBe(SERIES_A);
    expect(input.data).toEqual({ status: 'reading' });
    expect(syncMock.syncNow).toHaveBeenCalledTimes(1);

    const collection = createLocalCollection<SeriesStatusDoc>('seriesStatuses');
    expect(await collection.findOne({ id: `${USER.id}:${SERIES_A}` }, { async: true })).toMatchObject({
      seriesId: SERIES_A,
      status: 'reading',
      seriesName: 'Batman',
    });
  });

  it('preserves seriesName on status change and lists by status sorted by updatedAt desc', async () => {
    const store = TestBed.inject(SeriesStatusStore);
    await store.setStatus(SERIES_A, 'want', 'Series A');
    await store.setStatus(SERIES_B, 'want', 'Series B');
    await store.setStatus(SERIES_B, 'reading');

    expect(store.bySeriesId().get(SERIES_B)?.seriesName).toBe('Series B');
    const want = await store.listByStatus('want');
    expect(want.map((doc) => doc.seriesId)).toEqual([SERIES_A]);
    const reading = await store.listByStatus('reading');
    expect(reading.map((doc) => doc.seriesId)).toEqual([SERIES_B]);
  });

  it('clears status locally and enqueues a delete without data', async () => {
    const store = TestBed.inject(SeriesStatusStore);
    await store.setStatus(SERIES_A, 'done');
    expect(store.statusOf(SERIES_A)).toBe('done');
    syncMock.enqueue.mockClear();

    await store.setStatus(SERIES_A, 'none');
    expect(store.statusOf(SERIES_A)).toBe('none');
    expect(store.bySeriesId().has(SERIES_A)).toBe(false);
    expect(syncMock.enqueue).toHaveBeenCalledTimes(1);
    const input = syncMock.enqueue.mock.calls[0][0];
    expect(input).toMatchObject({
      entityType: 'seriesStatus',
      entityId: SERIES_A,
      operation: 'delete',
    });
    expect(input.data).toBeUndefined();

    const collection = createLocalCollection<SeriesStatusDoc>('seriesStatuses');
    expect(await collection.findOne({ id: `${USER.id}:${SERIES_A}` }, { async: true })).toBeFalsy();
  });

  it('reloads on coalesced sync apply events and clears when disabled', async () => {
    const store = TestBed.inject(SeriesStatusStore);
    TestBed.flushEffects();
    await vi.waitFor(() => expect(store.bySeriesId().size).toBe(0));

    const collection = createLocalCollection<SeriesStatusDoc>('seriesStatuses');
    await collection.ready();
    await collection.insert({
      id: `${USER.id}:${SERIES_A}`,
      userId: USER.id,
      seriesId: SERIES_A,
      status: 'want',
      updatedAt: '2026-12-20T10:00:00.000Z',
      deviceId: 'other-device',
      dirty: false,
    });
    applyListener?.({
      userId: USER.id,
      entityType: 'seriesStatus',
      entityId: SERIES_A,
      operation: 'upsert',
    });
    applyListener?.({
      userId: USER.id,
      entityType: 'seriesStatus',
      entityId: SERIES_A,
      operation: 'upsert',
    });
    await new Promise((resolve) => setTimeout(resolve, 140));
    await vi.waitFor(() => expect(store.statusOf(SERIES_A)).toBe('want'));

    enabled.set(false);
    TestBed.flushEffects();
    expect(store.bySeriesId().size).toBe(0);
    await store.setStatus(SERIES_B, 'done');
    expect(store.statusOf(SERIES_B)).toBe('none');
  });
});
