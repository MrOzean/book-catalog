import { TestBed } from '@angular/core/testing';
import { signal, type WritableSignal } from '@angular/core';

import { ReaderPositionService } from '@app/services/reading/reader-position';
import { CacheGc } from './cache-gc.service';
import {
  DownloadManager,
  type DownloadDoc,
  type DownloadOrigin,
} from './download-manager.service';
import { StoragePolicyService } from './storage-policy';

const USER_ID = 'user-1';

function mkDoc(overrides: Partial<DownloadDoc> & { fileId: string }): DownloadDoc {
  const { fileId, ...rest } = overrides;
  return {
    id: `${USER_ID}:${fileId}`,
    userId: USER_ID,
    publicationId: `pub-${fileId}`,
    fileId,
    format: 'cbz',
    localFormat: 'cbz',
    title: fileId,
    authors: [],
    language: '',
    genres: [],
    annotation: '',
    state: 'ready',
    origin: 'auto',
    kind: 'comics',
    bytesTotal: 100,
    bytesReceived: 100,
    createdAt: '2026-12-01T10:00:00Z',
    updatedAt: '2026-12-01T10:00:00Z',
    ...rest,
  };
}

/** lastAccessedAt «дней назад». */
function accessedDaysAgo(days: number): string {
  return new Date(Date.now() - days * 24 * 60 * 60 * 1000).toISOString();
}

describe('CacheGc', () => {
  let docs: WritableSignal<DownloadDoc[]>;
  let evict: ReturnType<typeof vi.fn>;
  let positions: Map<string, number>;
  let gc: CacheGc;
  let policy: StoragePolicyService;
  let storage: Map<string, string>;

  beforeEach(() => {
    storage = new Map();
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => void storage.set(key, value),
      removeItem: (key: string) => void storage.delete(key),
      clear: () => storage.clear(),
    });
    docs = signal<DownloadDoc[]>([]);
    evict = vi.fn(async (id: string) => {
      docs.set(docs().filter((doc) => doc.id !== id));
    });
    positions = new Map();
    TestBed.configureTestingModule({
      providers: [
        CacheGc,
        StoragePolicyService,
        {
          provide: DownloadManager,
          useValue: {
            items: docs.asReadonly(),
            evict,
            isCurrent: (fileId: string) => fileId === 'current',
            storageInfo: vi.fn(async () => ({ supported: true, persisted: true, usage: 0, quota: 0 })),
            onBeforeTransfer: vi.fn(() => () => undefined),
          },
        },
        {
          provide: ReaderPositionService,
          useValue: {
            positionOf: vi.fn(async (fileId: string) => {
              const fraction = positions.get(fileId);
              return fraction === undefined ? null : { locator: { type: 'page', page: 1 }, fraction, updatedAt: '' };
            }),
          },
        },
      ],
    });
    gc = TestBed.inject(CacheGc);
    policy = TestBed.inject(StoragePolicyService);
    policy.update({ evictionGraceDays: 0, autoCacheLimitComicsMb: 0, autoCacheLimitBooksMb: 0 });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  const evictedFileIds = (): string[] => evict.mock.calls.map((call) => call[0] as string);

  it('evicts read comics before unread ones regardless of recency', async () => {
    docs.set([
      mkDoc({ fileId: 'unread-old', lastAccessedAt: accessedDaysAgo(30) }),
      mkDoc({ fileId: 'read-fresh', lastAccessedAt: accessedDaysAgo(1) }),
    ]);
    positions.set('read-fresh', 1);
    positions.set('unread-old', 0.4);

    await gc.evictBytes(100);

    expect(evictedFileIds()).toEqual([`${USER_ID}:read-fresh`]);
  });

  it('never evicts explicit downloads and the currently open file', async () => {
    docs.set([
      mkDoc({ fileId: 'pinned', origin: 'explicit' as DownloadOrigin }),
      mkDoc({ fileId: 'current' }),
    ]);
    positions.set('pinned', 1);
    positions.set('current', 1);

    await gc.evictBytes(10_000);

    expect(evict).not.toHaveBeenCalled();
  });

  it('respects the grace period: fresh auto-cache temporarily lives over the limit', async () => {
    policy.update({ autoCacheLimitComicsMb: 1, evictionGraceDays: 3 });
    docs.set([
      mkDoc({ fileId: 'fresh', bytesTotal: 2 * 1024 * 1024, lastAccessedAt: accessedDaysAgo(0) }),
    ]);

    await gc.enforceLimit('comics');
    expect(evict).not.toHaveBeenCalled();

    docs.set([
      mkDoc({ fileId: 'old', bytesTotal: 2 * 1024 * 1024, lastAccessedAt: accessedDaysAgo(10) }),
    ]);
    await gc.enforceLimit('comics');
    expect(evictedFileIds()).toEqual([`${USER_ID}:old`]);
  });

  it('enforces limits per kind: book limit does not touch comics', async () => {
    policy.update({ autoCacheLimitBooksMb: 1 });
    docs.set([
      mkDoc({ fileId: 'comic-heavy', kind: 'comics', bytesTotal: 5 * 1024 * 1024, lastAccessedAt: accessedDaysAgo(10) }),
      mkDoc({ fileId: 'book-heavy', kind: 'books', bytesTotal: 5 * 1024 * 1024, lastAccessedAt: accessedDaysAgo(10) }),
    ]);

    await gc.enforceLimit('books');

    expect(evictedFileIds()).toEqual([`${USER_ID}:book-heavy`]);
  });

  it('canAccommodate frees space first and then checks the quota', async () => {
    const manager = TestBed.inject(DownloadManager);
    let usage = 900;
    vi.mocked(manager.storageInfo).mockImplementation(async () => ({
      supported: true,
      persisted: true,
      usage,
      quota: 1000,
    }));
    evict.mockImplementation(async (id: string) => {
      usage -= 500;
      docs.set(docs().filter((doc) => doc.id !== id));
    });
    docs.set([mkDoc({ fileId: 'auto-old', bytesTotal: 500, lastAccessedAt: accessedDaysAgo(30) })]);

    // 100 свободно + 500 освободим ≥ 550.
    await expect(gc.canAccommodate(550)).resolves.toBe(true);
    expect(evictedFileIds()).toEqual([`${USER_ID}:auto-old`]);

    // Кандидатов нет и места нет — предзагрузку пропускаем.
    evict.mockClear();
    usage = 980;
    await expect(gc.canAccommodate(550)).resolves.toBe(false);
    expect(evict).not.toHaveBeenCalled();
  });

  it('registers a beforeTransfer hook on construction', () => {
    const manager = TestBed.inject(DownloadManager);
    expect(manager.onBeforeTransfer).toHaveBeenCalled();
  });
});
