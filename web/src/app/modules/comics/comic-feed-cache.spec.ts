import { TestBed } from '@angular/core/testing';
import { ComicFeedCache } from './comic-feed-cache';

describe('ComicFeedCache', () => {
  it('stores and restores feed chunks and pages per view', () => {
    const cache = TestBed.inject(ComicFeedCache);
    cache.clear();

    cache.appendFeedChunk('series', 'q1', { items: [{ id: 's1' }], hasMore: true, nextCursor: '', page: 1 });
    cache.appendFeedChunk('series', 'q1', { items: [{ id: 's2' }], hasMore: false, nextCursor: '', page: 2 });
    cache.putPage('issues', 'q1', 1, { items: [{ id: 'i1' }], hasMore: false });

    const feed = cache.getFeed<{ id: string }>('series', 'q1');
    expect(feed?.items).toEqual([{ id: 's1' }, { id: 's2' }]);
    expect(feed?.hasMore).toBe(false);
    expect(feed?.lastPage).toBe(2);
    expect(cache.getFeed('issues', 'q1')).toBeNull();
    expect(cache.getPage<{ items: Array<{ id: string }> }>('issues', 'q1', 1)?.items[0].id).toBe('i1');

    cache.clear();
    expect(cache.getFeed('series', 'q1')).toBeNull();
  });
});
