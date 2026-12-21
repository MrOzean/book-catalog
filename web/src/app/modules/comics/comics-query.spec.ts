import { convertToParamMap } from '@angular/router';
import {
  EMPTY_COMICS_QUERY,
  activeComicFilterChips,
  comicsQueryToParams,
  issuesRequestParams,
  parseComicsQuery,
  removeComicFilterChip,
  seriesRequestParams
} from './comics-query';

describe('comics-query', () => {
  it('parses filters and clamps invalid page numbers', () => {
    expect(
      parseComicsQuery(
        convertToParamMap({
          search: '  berserk ',
          publisher: 'Dark Horse',
          libraryId: 'lib-1',
          page: '3',
          medium: 'manga',
          view: 'issues',
          hideRead: 'true',
          readingStatus: ['want', 'reading', 'bogus']
        })
      )
    ).toEqual({
      ...EMPTY_COMICS_QUERY,
      search: 'berserk',
      publishers: ['Dark Horse'],
      libraryId: 'lib-1',
      page: 3,
      medium: 'manga',
      view: 'issues',
      hideRead: true,
      readingStatuses: ['want', 'reading']
    });

    expect(parseComicsQuery(convertToParamMap({ page: '-2' }))).toEqual(EMPTY_COMICS_QUERY);
    expect(parseComicsQuery(convertToParamMap({ page: 'abc' }))).toEqual(EMPTY_COMICS_QUERY);
    expect(parseComicsQuery(convertToParamMap({}))).toEqual(EMPTY_COMICS_QUERY);
  });

  it('round-trips repeated list filters, sort and medium', () => {
    const query = parseComicsQuery(
      convertToParamMap({
        view: 'issues',
        medium: 'manga',
        character: ['Luffy', 'Zoro'],
        writer: 'Oda',
        readingDirection: 'rtl',
        specialOnly: 'true',
        yearMin: '1997',
        sort: 'createdAt',
        order: 'desc',
        page: '2'
      })
    );
    const params = comicsQueryToParams(query);
    expect(params['view']).toBe('issues');
    expect(params['medium']).toBe('manga');
    expect(params['character']).toEqual(['Luffy', 'Zoro']);
    expect(params['writer']).toEqual(['Oda']);
    expect(params['readingDirection']).toEqual(['rtl']);
    expect(params['specialOnly']).toBe('true');
    expect(params['sort']).toBe('createdAt');
    expect(params['order']).toBe('desc');

    const issues = issuesRequestParams(query);
    expect('kind' in issues).toBe(false);
    expect(issues.character).toEqual(['Luffy', 'Zoro']);
    expect(issues.medium).toEqual(['manga']);
    expect(issues.specialOnly).toBe(true);

    const series = seriesRequestParams({ ...query, view: 'series', sort: '' });
    expect(series.sort).toBe('name');
    expect(series.readingDirection).toEqual(['rtl']);
  });

  it('omits default values from URL params', () => {
    expect(comicsQueryToParams(EMPTY_COMICS_QUERY)).toEqual({});
    expect(
      comicsQueryToParams({ ...EMPTY_COMICS_QUERY, search: 'naruto', libraryId: 'lib-1', page: 2 })
    ).toEqual({ search: 'naruto', libraryId: 'lib-1', page: '2' });
    // Текстовый поиск по умолчанию идёт по релевантности — sort не пишем в URL.
    expect(comicsQueryToParams(parseComicsQuery(convertToParamMap({ search: 'one piece' })))).toEqual({
      search: 'one piece'
    });
  });

  it('builds and removes filter chips', () => {
    const query = parseComicsQuery(
      convertToParamMap({ medium: 'manga', character: ['Luffy'], readingStatus: 'done', hideRead: 'true' })
    );
    const chips = activeComicFilterChips(query);
    expect(chips.map((chip) => chip.id)).toEqual(['character:Luffy', 'hideRead', 'readingStatus:done']);

    expect(removeComicFilterChip(query, 'character:Luffy')).toEqual({ characters: [], page: 1 });
    expect(removeComicFilterChip(query, 'hideRead')).toEqual({ hideRead: false, page: 1 });
    expect(removeComicFilterChip(query, 'readingStatus:done')).toEqual({ readingStatuses: [], page: 1 });
  });
});
