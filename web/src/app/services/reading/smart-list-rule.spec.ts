import { convertToParamMap } from '@angular/router';

import { parseComicsQuery } from '@app/modules/comics/comics-query';
import { DEFAULT_PUBLICATION_FILTERS } from '@app/services/publication-filters/publication-filters';
import {
  isComicSmartListRule,
  normalizeSmartListRule,
  ruleFromPublicationFilters,
  ruleSummaryParts,
  ruleToComicsParams,
  type SmartListRule,
} from './smart-list-rule';

describe('smart-list-rule', () => {
  it('normalizes kind and comic filters (trim, drop empty, dedupe, specialOnly)', () => {
    const normalized = normalizeSmartListRule({
      kind: 'comics',
      comic: {
        mediums: [' comic ', 'manga', 'comic', '  '],
        publishers: [' DC ', 'DC', ''],
        writers: [],
        specialOnly: true,
      },
    });
    expect(normalized.kind).toBe('comics');
    expect(normalized.comic).toEqual({
      mediums: ['comic', 'manga'],
      publishers: ['DC'],
      specialOnly: true,
    });

    expect(normalizeSmartListRule({ kind: 'invalid' as SmartListRule['kind'] }).kind).toBeUndefined();
    expect(normalizeSmartListRule({ comic: { mediums: ['  '], publishers: [] } }).comic).toBeUndefined();
    expect(normalizeSmartListRule({ comic: { specialOnly: true } }).comic).toEqual({ specialOnly: true });
    expect(isComicSmartListRule(normalized)).toBe(true);
    expect(isComicSmartListRule({ kind: 'books' })).toBe(false);
    expect(isComicSmartListRule(null)).toBe(false);
  });

  it('preserves kind and comic filter from base rule in ruleFromPublicationFilters', () => {
    const base: SmartListRule = {
      kind: 'comics',
      comic: { mediums: ['manga'], publishers: ['Kodansha'] },
      sort: 'createdAt',
      order: 'desc',
    };
    const rule = ruleFromPublicationFilters(
      {
        ...DEFAULT_PUBLICATION_FILTERS,
        q: '  новый поиск ',
        hideRead: true,
        readingStatuses: ['reading'],
      },
      base,
    );
    expect(rule.kind).toBe('comics');
    expect(rule.comic).toEqual({ mediums: ['manga'], publishers: ['Kodansha'] });
    expect(rule.sort).toBe('createdAt');
    expect(rule.order).toBe('desc');
    expect(rule.query).toBe('новый поиск');
    expect(rule.hideRead).toBe(true);
    expect(rule.readingStatus).toEqual(['reading']);
  });

  it('maps rule to /comics/issues params with round-trip through parseComicsQuery', () => {
    const rule: SmartListRule = {
      kind: 'comics',
      query: 'бэтмен',
      libraryId: ['lib-1', 'lib-2'],
      comic: {
        mediums: ['comic'],
        publishers: ['DC'],
        writers: ['Alan Moore'],
        formats: ['tpb'],
        characters: ['Batman'],
        issueKinds: ['annual'],
        readingDirections: ['ltr'],
        specialOnly: true,
      },
      yearMin: 2000,
      yearMax: 2010,
      hideRead: true,
      readingStatus: ['want', 'reading'],
      sort: 'createdAt',
      order: 'desc',
    };
    const params = ruleToComicsParams(rule);
    expect(params['libraryId']).toBe('lib-1');
    expect(params['medium']).toBe('comic');
    expect(params['comicFormat']).toEqual(['tpb']);
    expect(params['search']).toBe('бэтмен');

    const parsed = parseComicsQuery(convertToParamMap(params), 'issues');
    expect(parsed.search).toBe('бэтмен');
    expect(parsed.libraryId).toBe('lib-1');
    expect(parsed.medium).toBe('comic');
    expect(parsed.publishers).toEqual(['DC']);
    expect(parsed.writers).toEqual(['Alan Moore']);
    expect(parsed.comicFormats).toEqual(['tpb']);
    expect(parsed.characters).toEqual(['Batman']);
    expect(parsed.issueKinds).toEqual(['annual']);
    expect(parsed.readingDirections).toEqual(['ltr']);
    expect(parsed.specialOnly).toBe(true);
    expect(parsed.yearMin).toBe(2000);
    expect(parsed.yearMax).toBe(2010);
    expect(parsed.hideRead).toBe(true);
    expect(parsed.readingStatuses).toEqual(['want', 'reading']);
    expect(parsed.sort).toBe('createdAt');
    expect(parsed.order).toBe('desc');

    // Невалидная сортировка заменяется на title, relevance всегда идёт с desc.
    const fallback = ruleToComicsParams({ kind: 'comics', sort: 'startingYear', order: 'desc' });
    expect(fallback['sort']).toBe('title');
    expect(fallback['order']).toBe('desc');
    const relevance = ruleToComicsParams({ kind: 'comics', sort: 'relevance', order: 'asc' });
    expect(relevance['order']).toBe('desc');
  });

  it('includes comic summary chips with filter.* keys', () => {
    const parts = ruleSummaryParts({
      kind: 'comics',
      comic: { mediums: ['manga'], publishers: ['DC'], writers: ['Гайне'], specialOnly: true },
    });
    expect(parts).toEqual(
      expect.arrayContaining([
        { key: 'medium', value: 'manga' },
        { key: 'publisher', value: 'DC' },
        { key: 'writer', value: 'Гайне' },
        { key: 'specialOnly', value: '' },
      ]),
    );
  });
});
