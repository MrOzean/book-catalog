import { DEFAULT_CATALOG_QUERY } from '../../catalog-query';
import {
  CATALOG_PAGE_SIZE,
  CATALOG_RESTORE_PAGE_SIZE,
  backendErrorMessage,
  catalogSearchParams,
} from './catalog-search';

describe('catalogSearchParams', () => {
  it('maps filters and never sends page together with cursor', () => {
    const query = {
      ...DEFAULT_CATALOG_QUERY,
      q: 'wizard',
      formats: ['fb2', 'epub'],
      authors: ['Лем'],
      yearMin: 1990,
      yearMax: 2000,
      hideDuplicates: true,
      hideRead: true,
    };

    const params = catalogSearchParams(query, 3, 'cursor-3');
    expect(params).toMatchObject({
      kind: 'books',
      page: undefined,
      cursor: 'cursor-3',
      pageSize: CATALOG_PAGE_SIZE,
      query: 'wizard',
      format: ['fb2', 'epub'],
      author: ['Лем'],
      yearMin: 1990,
      yearMax: 2000,
      hideDuplicates: true,
      hideRead: true,
    });
    expect(catalogSearchParams(query, 3)).toMatchObject({ page: 3, cursor: undefined });
  });

  it('allows a larger pageSize for restoring a deep feed', () => {
    const query = { ...DEFAULT_CATALOG_QUERY };
    expect(CATALOG_RESTORE_PAGE_SIZE).toBe(100);
    expect(catalogSearchParams(query, 1, '', CATALOG_RESTORE_PAGE_SIZE)).toMatchObject({
      page: 1,
      cursor: undefined,
      pageSize: CATALOG_RESTORE_PAGE_SIZE,
    });
    expect(catalogSearchParams(query, 1, 'cursor-100', 20)).toMatchObject({
      page: undefined,
      cursor: 'cursor-100',
      pageSize: 20,
    });
  });
});

describe('backendErrorMessage', () => {
  it('reads JSON strings, plain strings and object bodies', () => {
    expect(backendErrorMessage({ error: '{"error":"too many values"}' })).toBe('too many values');
    expect(backendErrorMessage({ error: 'plain error' })).toBe('plain error');
    expect(backendErrorMessage({ error: { error: 'object error' } })).toBe('object error');
  });

  it('returns null when the body has no backend message', () => {
    expect(backendErrorMessage(null)).toBeNull();
    expect(backendErrorMessage({ error: {} })).toBeNull();
    expect(backendErrorMessage({})).toBeNull();
  });
});
