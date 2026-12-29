import { convertToParamMap } from '@angular/router';

import {
  RESET_CATALOG_FILTERS_PATCH,
  activeFilterChips,
  catalogQueryToParams,
  DEFAULT_CATALOG_QUERY,
  parseCatalogQuery,
  removeCatalogFilterChip,
} from './catalog-query';

describe('parseCatalogQuery', () => {
  it('returns defaults for an empty query string', () => {
    expect(parseCatalogQuery(convertToParamMap({}))).toEqual(DEFAULT_CATALOG_QUERY);
  });

  it('parses search, filters and pagination', () => {
    const query = parseCatalogQuery(
      convertToParamMap({
        q: ' стругацкие ',
        libraryId: 'lib-1',
        format: 'fb2',
        availability: 'missing',
        language: 'ru',
        author: 'Стругацкий Борис',
        series: 'Мир Полудня',
        genre: 'sci_fi',
        keyword: 'киберпанк',
        isbn: '978-5-17-000000-0',
        year: '1996',
        ratingMin: '7',
        sort: 'createdAt',
        order: 'desc',
        page: '3',
        hideDuplicates: 'true',
        hideRead: 'true',
      }),
    );

    expect(query).toEqual({
      q: 'стругацкие',
      libraryIds: ['lib-1'],
      formats: ['fb2'],
      availability: 'missing',
      languages: ['ru'],
      authors: ['Стругацкий Борис'],
      series: ['Мир Полудня'],
      genres: ['sci_fi'],
      keywords: ['киберпанк'],
      isbns: ['978-5-17-000000-0'],
      // Точный год из старых ссылок — частный случай диапазона.
      yearMin: 1996,
      yearMax: 1996,
      ratingMin: 7,
      sort: 'createdAt',
      order: 'desc',
      page: 3,
      hideDuplicates: true,
      hideRead: true,
      readingStatuses: [],
    });
  });

  it('parses repeated filter params as lists', () => {
    const query = parseCatalogQuery(
      convertToParamMap({
        libraryId: ['lib-1', 'lib-2'],
        format: ['fb2', 'epub'],
        language: ['ru', 'en'],
        author: ['Лем', 'Стругацкие'],
        genre: ['sf_action', 'fantasy'],
        keyword: ['киберпанк', 'утопия'],
        isbn: ['978-5-17-000000-0', '978-5-17-000000-1'],
      }),
    );

    expect(query.libraryIds).toEqual(['lib-1', 'lib-2']);
    expect(query.formats).toEqual(['fb2', 'epub']);
    expect(query.languages).toEqual(['ru', 'en']);
    expect(query.authors).toEqual(['Лем', 'Стругацкие']);
    expect(query.genres).toEqual(['sf_action', 'fantasy']);
    expect(query.keywords).toEqual(['киберпанк', 'утопия']);
    expect(query.isbns).toEqual(['978-5-17-000000-0', '978-5-17-000000-1']);
  });

  it('keeps supported formats and ignores invalid values', () => {
    const query = parseCatalogQuery(
      convertToParamMap({
        format: ['fb2', 'pdf', 'mobi', 'epub', 'djvu'],
        availability: 'unknown',
        sort: 'size',
        page: '-2',
      }),
    );

    expect(query.formats).toEqual(['fb2', 'pdf', 'epub']);
    expect(query.availability).toBe('');
    expect(query.sort).toBe('title');
    expect(query.page).toBe(1);
  });

  it('serializes non-default state back into query params and round-trips', () => {
    const query = parseCatalogQuery(
      convertToParamMap({
        q: 'лем',
        libraryId: ['lib-1', 'lib-2'],
        format: ['fb2', 'epub'],
        availability: 'available',
        language: ['ru', 'en'],
        author: ['Лем'],
        genre: ['sf_action', 'fantasy'],
        yearMin: '1990',
        yearMax: '2000',
        ratingMin: '7',
        sort: 'createdAt',
        order: 'desc',
        page: '3',
        hideDuplicates: 'true',
        hideRead: 'true',
      }),
    );

    const params = catalogQueryToParams(query);
    expect(parseCatalogQuery(convertToParamMap(params))).toEqual(query);
    expect(catalogQueryToParams(DEFAULT_CATALOG_QUERY)).toEqual({});
  });

  it('drops invalid year bounds and ratingMin', () => {
    const query = parseCatalogQuery(convertToParamMap({ yearMin: '-5', ratingMin: '15' }));

    expect(query.yearMin).toBe(0);
    expect(query.yearMax).toBe(0);
    expect(query.ratingMin).toBe(0);
  });

  it('parses the year range', () => {
    const query = parseCatalogQuery(convertToParamMap({ yearMin: '1990', yearMax: '2000' }));

    expect(query.yearMin).toBe(1990);
    expect(query.yearMax).toBe(2000);
  });

  it('swaps an inverted year range from a hand-made URL', () => {
    const query = parseCatalogQuery(convertToParamMap({ yearMin: '2010', yearMax: '2000' }));

    expect(query.yearMin).toBe(2000);
    expect(query.yearMax).toBe(2010);
  });

  it('defaults to relevance sort for a text search without explicit sort', () => {
    const query = parseCatalogQuery(convertToParamMap({ q: 'wizard' }));

    expect(query.sort).toBe('relevance');
    expect(query.order).toBe('desc');
  });

  it('respects an explicit sort over the relevance default', () => {
    const query = parseCatalogQuery(
      convertToParamMap({ q: 'wizard', sort: 'title', order: 'asc' }),
    );

    expect(query.sort).toBe('title');
    expect(query.order).toBe('asc');
  });

  it('forces descending order for relevance sort', () => {
    const query = parseCatalogQuery(convertToParamMap({ sort: 'relevance', order: 'asc' }));

    expect(query.sort).toBe('relevance');
    expect(query.order).toBe('desc');
  });

  it('parses hideRead only from an explicit true', () => {
    expect(parseCatalogQuery(convertToParamMap({})).hideRead).toBe(false);
    expect(parseCatalogQuery(convertToParamMap({ hideRead: 'false' })).hideRead).toBe(false);
    expect(parseCatalogQuery(convertToParamMap({ hideRead: 'true' })).hideRead).toBe(true);
  });
});

describe('activeFilterChips', () => {
  it('lists only filled filters', () => {
    const chips = activeFilterChips({
      ...DEFAULT_CATALOG_QUERY,
      authors: ['Лем Станислав'],
      genres: ['sci_fi'],
      isbns: ['978-5-17-000000-0'],
      yearMin: 1996,
      ratingMin: 7,
    });

    expect(chips).toEqual([
      { id: 'author:Лем Станислав', key: 'author', value: 'Лем Станислав' },
      { id: 'genre:sci_fi', key: 'genre', value: 'sci_fi' },
      { id: 'isbn:978-5-17-000000-0', key: 'isbn', value: '978-5-17-000000-0' },
      { id: 'yearMin', key: 'yearMin', value: '1996' },
      { id: 'ratingMin', key: 'ratingMin', value: '7' },
    ]);
  });

  it('emits a chip per list value and per year bound', () => {
    const query = parseCatalogQuery(
      convertToParamMap({
        genre: ['sf_action', 'fantasy'],
        language: 'ru',
        yearMin: '1990',
        yearMax: '2000',
      }),
    );

    expect(activeFilterChips(query)).toEqual([
      { id: 'genre:sf_action', key: 'genre', value: 'sf_action' },
      { id: 'genre:fantasy', key: 'genre', value: 'fantasy' },
      { id: 'language:ru', key: 'language', value: 'ru' },
      { id: 'yearMin', key: 'yearMin', value: '1990' },
      { id: 'yearMax', key: 'yearMax', value: '2000' },
    ]);
  });

  it('emits a single chip when both year bounds match (exact year)', () => {
    const query = parseCatalogQuery(convertToParamMap({ year: '2006' }));

    expect(activeFilterChips(query)).toEqual([{ id: 'year', key: 'year', value: '2006' }]);
  });

  it('emits chips for hideDuplicates and hideRead', () => {
    const query = parseCatalogQuery(
      convertToParamMap({ hideDuplicates: 'true', hideRead: 'true' }),
    );

    expect(activeFilterChips(query)).toEqual([
      { id: 'hideDuplicates', key: 'hideDuplicates', value: '' },
      { id: 'hideRead', key: 'hideRead', value: '' },
    ]);
  });
});

describe('catalog filter patches', () => {
  it('removes only the selected value from a list chip', () => {
    const query = { ...DEFAULT_CATALOG_QUERY, authors: ['Лем', 'Стругацкие'] };

    expect(removeCatalogFilterChip(query, 'author:Лем')).toEqual({
      author: ['Стругацкие'],
      page: null,
    });
  });

  it('clears both year bounds for an exact-year chip', () => {
    const query = { ...DEFAULT_CATALOG_QUERY, yearMin: 2006, yearMax: 2006 };

    expect(removeCatalogFilterChip(query, 'year')).toEqual({
      yearMin: null,
      yearMax: null,
      page: null,
    });
  });

  it('resets filters without touching search and sorting', () => {
    expect(RESET_CATALOG_FILTERS_PATCH).not.toHaveProperty('q');
    expect(RESET_CATALOG_FILTERS_PATCH).not.toHaveProperty('sort');
    expect(RESET_CATALOG_FILTERS_PATCH).not.toHaveProperty('order');
    expect(RESET_CATALOG_FILTERS_PATCH['page']).toBeNull();
  });
});
