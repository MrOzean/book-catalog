import { convertToParamMap } from '@angular/router';

import { parseReadingQuery, readingQueryToParams } from './reading-query';

describe('reading-query scope', () => {
  it('round-trips scope=series on status tabs and ignores it on non-status tabs', () => {
    const q = parseReadingQuery(convertToParamMap({ tab: 'want', scope: 'series', page: '3' }));
    expect(q.scope).toBe('series');
    expect(readingQueryToParams(q)).toMatchObject({ tab: 'want', scope: 'series', page: '3' });

    const books = parseReadingQuery(convertToParamMap({ tab: 'want' }));
    expect(books.scope).toBe('books');
    expect(readingQueryToParams(books)).not.toHaveProperty('scope');

    const shelves = parseReadingQuery(convertToParamMap({ tab: 'shelves', scope: 'series' }));
    expect(shelves.scope).toBe('books');
    expect(readingQueryToParams(shelves)).not.toHaveProperty('scope');
  });
});
