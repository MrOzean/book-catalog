import { convertToParamMap } from '@angular/router';
import {
  EMPTY_COMICS_QUERY,
  activeComicFilterChips,
  comicFolderBreadcrumbs,
  comicsQueryToParams,
  foldersRequestParams,
  issuesRequestParams,
  normalizeComicFolderParam,
  parseComicsQuery,
  removeComicFilterChip,
  resetComicsFiltersPatch,
  ruleFromComicsQuery,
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
          hideRead: 'true',
          readingStatus: ['want', 'reading', 'bogus']
        }),
        'issues'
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

  it('round-trips repeated list filters, sort and medium without view in URL', () => {
    const query = parseComicsQuery(
      convertToParamMap({
        medium: 'manga',
        character: ['Luffy', 'Zoro'],
        writer: 'Oda',
        readingDirection: 'rtl',
        specialOnly: 'true',
        yearMin: '1997',
        sort: 'createdAt',
        order: 'desc',
        page: '2'
      }),
      'issues'
    );
    expect(query.view).toBe('issues');
    const params = comicsQueryToParams(query);
    expect(params['view']).toBeUndefined();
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
    expect(chips[1]).toEqual({ id: 'hideRead', labelKey: 'filter.hideRead', value: '' });
    expect(chips[2]?.valueKey).toBe('reading.status.done');

    expect(removeComicFilterChip(query, 'character:Luffy')).toEqual({ characters: [], page: 1 });
    expect(removeComicFilterChip(query, 'hideRead')).toEqual({ hideRead: false, page: 1 });
    expect(removeComicFilterChip(query, 'readingStatus:done')).toEqual({ readingStatuses: [], page: 1 });
  });

  it('normalizes legacy and inverted year ranges like the book catalog', () => {
    expect(parseComicsQuery(convertToParamMap({ year: '2006' }))).toMatchObject({ yearMin: 2006, yearMax: 2006 });
    expect(parseComicsQuery(convertToParamMap({ yearMin: '2015', yearMax: '2005' }))).toMatchObject({
      yearMin: 2005,
      yearMax: 2015
    });
    const chips = activeComicFilterChips(parseComicsQuery(convertToParamMap({ yearMin: '2006', yearMax: '2006' })));
    expect(chips).toEqual([{ id: 'year', labelKey: 'filter.year', value: '2006' }]);
    expect(removeComicFilterChip(parseComicsQuery(convertToParamMap({ year: '2006' })), 'year')).toEqual({
      yearMin: 0,
      yearMax: 0,
      page: 1
    });
  });

  it('keeps search and sort on filter reset and maps issue filters into comic smart list rule', () => {
    const query = parseComicsQuery(
      convertToParamMap({
        search: 'batman',
        libraryId: 'lib-1',
        medium: 'manga',
        publisher: 'DC',
        hideRead: 'true',
        readingStatus: 'reading',
        yearMin: '2010',
        specialOnly: 'true',
        comicFormat: 'tbp',
        writer: 'Alan Moore',
        page: '3'
      }),
      'issues'
    );

    expect(resetComicsFiltersPatch()).toMatchObject({ libraryId: '', hideRead: false, page: 1 });
    expect(resetComicsFiltersPatch()).not.toHaveProperty('search');
    expect(ruleFromComicsQuery(query)).toEqual({
      kind: 'comics',
      comic: {
        mediums: ['manga'],
        publishers: ['DC'],
        writers: ['Alan Moore'],
        formats: ['tbp'],
        specialOnly: true
      },
      query: 'batman',
      libraryId: ['lib-1'],
      yearMin: 2010,
      hideRead: true,
      readingStatus: ['reading'],
      sort: 'relevance',
      order: 'desc'
    });
  });

  it('builds issue-level smart list rules from series view sort and filters', () => {
    const baseParams = {
      medium: 'comic',
      publisher: 'Marvel',
      writer: 'Stan Lee',
      comicFormat: 'single-issue',
      character: 'Spider-Man'
    };
    const byName = ruleFromComicsQuery(parseComicsQuery(convertToParamMap({ ...baseParams, sort: 'name', order: 'desc' })));
    expect(byName).toMatchObject({
      kind: 'comics',
      sort: 'title',
      order: 'desc',
      comic: {
        mediums: ['comic'],
        publishers: ['Marvel'],
        writers: ['Stan Lee'],
        formats: ['single-issue'],
        characters: ['Spider-Man']
      }
    });

    const byRelevance = ruleFromComicsQuery(
      parseComicsQuery(convertToParamMap({ ...baseParams, sort: 'relevance', order: 'asc' }))
    );
    expect(byRelevance.sort).toBe('relevance');
    expect(byRelevance.order).toBe('desc');

    expect(ruleFromComicsQuery(parseComicsQuery(convertToParamMap({ ...baseParams, sort: 'startingYear' }))).sort).toBe(
      'createdAt'
    );
    expect(ruleFromComicsQuery(parseComicsQuery(convertToParamMap({ ...baseParams, sort: 'updatedAt' }))).sort).toBe(
      'createdAt'
    );
    const emptySort = ruleFromComicsQuery(parseComicsQuery(convertToParamMap(baseParams)));
    expect(emptySort.sort).toBe('title');
    expect(emptySort.order).toBe('asc');
    expect(emptySort.comic?.specialOnly).toBeUndefined();
  });

  it('parses and serializes folder grouping with sanitized path and subfolders flag', () => {
    const query = parseComicsQuery(
      convertToParamMap({
        group: 'folder',
        folder: 'DC\\Batman\\',
        includeSubfolders: 'true',
        libraryId: 'lib-1'
      })
    );
    expect(query.group).toBe('folder');
    expect(query.folder).toBe('DC/Batman');
    expect(query.includeSubfolders).toBe(true);
    expect(comicsQueryToParams(query)).toEqual({
      libraryId: 'lib-1',
      group: 'folder',
      folder: 'DC/Batman',
      includeSubfolders: 'true'
    });

    const request = foldersRequestParams(query);
    expect(request.libraryId).toBe('lib-1');
    expect(request.parent).toBe('DC/Batman');
    expect(request.includeSubfolders).toBe(true);
    expect(request.sort).toBe('name');

    // В режиме выпусков параметры иерархии игнорируются.
    expect(parseComicsQuery(convertToParamMap({ group: 'folder', folder: 'DC' }), 'issues').group).toBe('none');
    expect(normalizeComicFolderParam('../DC/./Batman/')).toBe('DC/Batman');
    expect(comicFolderBreadcrumbs('DC/Batman')).toEqual([
      { name: 'DC', path: 'DC' },
      { name: 'Batman', path: 'DC/Batman' }
    ]);
  });

  it('maps publisher grouping to exact publisher or empty publisher request params', () => {
    const root = parseComicsQuery(convertToParamMap({ group: 'publisher' }));
    expect(comicsQueryToParams(root)).toEqual({ group: 'publisher' });

    const inside = parseComicsQuery(convertToParamMap({ group: 'publisher', publisher: 'DC' }));
    const insideParams = seriesRequestParams(inside);
    expect(insideParams.publisher).toBeUndefined();
    expect(insideParams.publisherExact).toBe('DC');
    expect(comicsQueryToParams(inside)).toEqual({ group: 'publisher', publisher: ['DC'] });

    const empty = parseComicsQuery(convertToParamMap({ group: 'publisher', emptyPublisher: 'true' }));
    expect(seriesRequestParams(empty).emptyPublisher).toBe(true);
    expect(activeComicFilterChips(empty).map((chip) => chip.id)).toEqual(['emptyPublisher']);
    expect(removeComicFilterChip(empty, 'emptyPublisher')).toEqual({ emptyPublisher: false, page: 1 });
    expect(resetComicsFiltersPatch().emptyPublisher).toBe(false);
  });

  it('handles explicit seriesStatus only in series view across URL, requests, chips and reset', () => {
    const series = parseComicsQuery(
      convertToParamMap({ seriesStatus: 'Want', readingStatus: 'reading' }),
      'series',
    );
    expect(series.seriesStatus).toBe('want');
    expect(series.readingStatuses).toEqual(['reading']);
    expect(comicsQueryToParams(series)).toEqual({
      readingStatus: ['reading'],
      seriesStatus: 'want',
    });
    expect(parseComicsQuery(convertToParamMap(comicsQueryToParams(series)), 'series').seriesStatus).toBe('want');
    expect(seriesRequestParams(series).seriesStatus).toEqual(['want']);

    const folders = foldersRequestParams({ ...series, group: 'folder', folder: 'DC' });
    expect(folders.seriesStatus).toBeUndefined();

    const chips = activeComicFilterChips(series);
    const chip = chips.find((item) => item.id === 'seriesStatus');
    expect(chip).toEqual({
      id: 'seriesStatus',
      labelKey: 'comics.filter.seriesStatus',
      value: 'want',
      valueKey: 'reading.status.want',
    });
    expect(removeComicFilterChip(series, 'seriesStatus')).toEqual({ seriesStatus: '', page: 1 });
    expect(resetComicsFiltersPatch().seriesStatus).toBe('');

    // В режиме выпусков параметр игнорируется при парсинге/сериализации и не уходит в API/правило.
    const issues = parseComicsQuery(convertToParamMap({ seriesStatus: 'done' }), 'issues');
    expect(issues.seriesStatus).toBe('');
    expect(comicsQueryToParams({ ...series, view: 'issues' })).toEqual({ readingStatus: ['reading'] });
    expect('seriesStatus' in issuesRequestParams({ ...series, view: 'issues' })).toBe(false);
    expect('seriesStatus' in issuesRequestParams(series)).toBe(false);
    expect('seriesStatus' in (ruleFromComicsQuery(series).comic ?? {})).toBe(false);
    expect(activeComicFilterChips({ ...series, view: 'issues' }).some((item) => item.id === 'seriesStatus')).toBe(
      false,
    );

    expect(parseComicsQuery(convertToParamMap({ seriesStatus: 'bogus' }), 'series').seriesStatus).toBe('');
  });
});
