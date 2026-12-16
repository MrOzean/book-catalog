import { TestBed } from '@angular/core/testing';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import {
  CATALOG_FEED_MAX_ENTRIES,
  CATALOG_FEED_TTL_MS,
  CatalogFeedCache,
} from './catalog-feed-cache';

function publication(id: string): catalog_Publication {
  return { id, title: id } as catalog_Publication;
}

describe('CatalogFeedCache', () => {
  let cache: CatalogFeedCache;
  let userId = 'user-1';

  beforeEach(() => {
    userId = 'user-1';
    TestBed.configureTestingModule({
      providers: [
        {
          provide: AuthStore,
          useValue: { user: () => ({ id: userId }) }
        }
      ]
    });
    cache = TestBed.inject(CatalogFeedCache);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('reconstructs an infinite feed from appended chunks with variable page sizes', () => {
    cache.appendFeedChunk('query', {
      requestedSize: 100,
      items: [publication('p1'), publication('p2')],
      hasMore: true,
      nextCursor: 'c1'
    });
    cache.appendFeedChunk('query', {
      requestedSize: 20,
      items: [publication('p3')],
      hasMore: false,
      nextCursor: ''
    });

    expect(cache.getFeed('query')).toEqual({
      items: [publication('p1'), publication('p2'), publication('p3')],
      hasMore: false,
      nextCursor: '',
      chunkCount: 2,
      lastRequestedSize: 20
    });
  });

  it('caches paginated pages separately and isolates users', () => {
    cache.putPage('query', 2, { items: [publication('p2')], page: 2, pageSize: 24, hasMore: true });
    expect(cache.getPage('query', 2)).toMatchObject({ page: 2, hasMore: true });
    expect(cache.getPage('query', 3)).toBeNull();

    userId = 'user-2';
    expect(cache.getPage('query', 2)).toBeNull();
    expect(cache.getFeed('query')).toBeNull();
  });

  it('expires entries after the TTL', () => {
    const now = vi.spyOn(Date, 'now').mockReturnValue(1_000);
    cache.appendFeedChunk('query', {
      requestedSize: 24,
      items: [publication('p1')],
      hasMore: false,
      nextCursor: ''
    });
    expect(cache.getFeed('query')).not.toBeNull();

    now.mockReturnValue(1_000 + CATALOG_FEED_TTL_MS + 1);
    expect(cache.getFeed('query')).toBeNull();
  });

  it('evicts least recently used entries', () => {
    for (let i = 0; i < CATALOG_FEED_MAX_ENTRIES; i++) {
      cache.appendFeedChunk(`q${i}`, {
        requestedSize: 24,
        items: [publication(`p${i}`)],
        hasMore: false,
        nextCursor: ''
      });
    }
    // Касание q0 делает его свежим, поэтому первым должен уйти q1.
    expect(cache.getFeed('q0')).not.toBeNull();
    cache.appendFeedChunk('q-new', {
      requestedSize: 24,
      items: [publication('new')],
      hasMore: false,
      nextCursor: ''
    });

    expect(cache.getFeed('q1')).toBeNull();
    expect(cache.getFeed('q0')).not.toBeNull();
    expect(cache.getFeed('q-new')).not.toBeNull();
  });
});
