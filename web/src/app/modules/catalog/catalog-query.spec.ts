import { convertToParamMap } from '@angular/router';

import { activeFilterChips, DEFAULT_CATALOG_QUERY, parseCatalogQuery } from './catalog-query';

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
        hideDuplicates: 'true'
      })
    );

    expect(query).toEqual({
      q: 'стругацкие',
      libraryId: 'lib-1',
      format: 'fb2',
      availability: 'missing',
      language: 'ru',
      author: 'Стругацкий Борис',
      series: 'Мир Полудня',
      genre: 'sci_fi',
      keyword: 'киберпанк',
      isbn: '978-5-17-000000-0',
      year: 1996,
      ratingMin: 7,
      sort: 'createdAt',
      order: 'desc',
      page: 3,
      hideDuplicates: true
    });
  });

  it('ignores invalid values', () => {
    const query = parseCatalogQuery(
      convertToParamMap({ format: 'pdf', availability: 'unknown', sort: 'size', page: '-2' })
    );

    expect(query.format).toBe('');
    expect(query.availability).toBe('');
    expect(query.sort).toBe('title');
    expect(query.page).toBe(1);
  });

  it('drops invalid year and ratingMin', () => {
    const query = parseCatalogQuery(convertToParamMap({ year: '-5', ratingMin: '15' }));

    expect(query.year).toBe(0);
    expect(query.ratingMin).toBe(0);
  });

  it('defaults to relevance sort for a text search without explicit sort', () => {
    const query = parseCatalogQuery(convertToParamMap({ q: 'wizard' }));

    expect(query.sort).toBe('relevance');
    expect(query.order).toBe('desc');
  });

  it('respects an explicit sort over the relevance default', () => {
    const query = parseCatalogQuery(convertToParamMap({ q: 'wizard', sort: 'title', order: 'asc' }));

    expect(query.sort).toBe('title');
    expect(query.order).toBe('asc');
  });

  it('forces descending order for relevance sort', () => {
    const query = parseCatalogQuery(convertToParamMap({ sort: 'relevance', order: 'asc' }));

    expect(query.sort).toBe('relevance');
    expect(query.order).toBe('desc');
  });
});

describe('activeFilterChips', () => {
  it('lists only filled filters', () => {
    const chips = activeFilterChips({
      ...DEFAULT_CATALOG_QUERY,
      author: 'Лем Станислав',
      genre: 'sci_fi',
      isbn: '978-5-17-000000-0',
      year: 1996,
      ratingMin: 7
    });

    expect(chips).toEqual([
      { key: 'author', value: 'Лем Станислав' },
      { key: 'genre', value: 'sci_fi' },
      { key: 'isbn', value: '978-5-17-000000-0' },
      { key: 'year', value: '1996' },
      { key: 'ratingMin', value: '7' }
    ]);
  });
});
