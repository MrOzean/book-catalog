import { TestBed } from '@angular/core/testing';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import {
  SMART_LIST_FEED_MAX_ENTRIES,
  SMART_LIST_FEED_TTL_MS,
  SmartListsFeedCache,
} from './smart-lists-feed-cache';

function publication(id: string): catalog_Publication {
  return { id, title: id } as catalog_Publication;
}

describe('SmartListsFeedCache', () => {
  let cache: SmartListsFeedCache;
  let userId = 'user-1';

  beforeEach(() => {
    userId = 'user-1';
    TestBed.configureTestingModule({
      providers: [
        {
          provide: AuthStore,
          useValue: { user: () => ({ id: userId }) },
        },
      ],
    });
    cache = TestBed.inject(SmartListsFeedCache);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('reconstructs an infinite list from appended chunks with variable page sizes', () => {
    cache.appendFeedChunk('list-1', {
      requestedSize: 100,
      items: [publication('p1'), publication('p2')],
      hasMore: true,
      nextCursor: 'c1',
    });
    cache.appendFeedChunk('list-1', {
      requestedSize: 20,
      items: [publication('p3')],
      hasMore: false,
      nextCursor: '',
    });

    expect(cache.getFeed('list-1')).toEqual({
      items: [publication('p1'), publication('p2'), publication('p3')],
      hasMore: false,
      nextCursor: '',
      chunkCount: 2,
      lastRequestedSize: 20,
    });
  });

  it('caches pages separately, isolates users and clears one list', () => {
    cache.putPage('list-1', 2, {
      items: [publication('p2')],
      hasMore: true,
      nextCursor: 'c2',
    });
    cache.putPage('list-1', 3, { items: [publication('p3')], hasMore: false });
    cache.appendFeedChunk('list-1', {
      requestedSize: 20,
      items: [publication('p1')],
      hasMore: true,
      nextCursor: 'c1',
    });
    expect(cache.getPage('list-1', 2)).toMatchObject({ hasMore: true });
    expect(cache.getPage('list-1', 3)).not.toBeNull();
    expect(cache.getFeed('list-1')).not.toBeNull();

    userId = 'user-2';
    expect(cache.getPage('list-1', 2)).toBeNull();
    expect(cache.getFeed('list-1')).toBeNull();

    userId = 'user-1';
    cache.clearList('list-1');
    expect(cache.getPage('list-1', 2)).toBeNull();
    expect(cache.getPage('list-1', 3)).toBeNull();
    expect(cache.getFeed('list-1')).toBeNull();
  });

  it('expires entries after the TTL', () => {
    const now = vi.spyOn(Date, 'now').mockReturnValue(1_000);
    cache.appendFeedChunk('list-1', {
      requestedSize: 20,
      items: [publication('p1')],
      hasMore: false,
      nextCursor: '',
    });
    expect(cache.getFeed('list-1')).not.toBeNull();

    now.mockReturnValue(1_000 + SMART_LIST_FEED_TTL_MS + 1);
    expect(cache.getFeed('list-1')).toBeNull();
  });

  it('evicts least recently used entries', () => {
    for (let i = 0; i < SMART_LIST_FEED_MAX_ENTRIES; i++) {
      cache.appendFeedChunk(`list-${i}`, {
        requestedSize: 20,
        items: [publication(`p${i}`)],
        hasMore: false,
        nextCursor: '',
      });
    }
    expect(cache.getFeed('list-0')).not.toBeNull();
    cache.appendFeedChunk('list-new', {
      requestedSize: 20,
      items: [publication('new')],
      hasMore: false,
      nextCursor: '',
    });

    expect(cache.getFeed('list-1')).toBeNull();
    expect(cache.getFeed('list-0')).not.toBeNull();
    expect(cache.getFeed('list-new')).not.toBeNull();
  });
});
