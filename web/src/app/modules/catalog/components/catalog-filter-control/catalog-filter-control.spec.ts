import { TestBed } from '@angular/core/testing';

import { CatalogParamsPatch, CatalogQuery, DEFAULT_CATALOG_QUERY } from '../../catalog-query';
import { QuickFilterKey } from '../../catalog-prefs';
import { CatalogFilterControl } from './catalog-filter-control';

type FilterControlEvents = {
  onFormatChange(values: string[]): void;
  onExactYearChange(value: number | null): void;
  onYearMinChange(value: number | null): void;
  onYearMaxChange(value: number | null): void;
  onHideReadChange(checked: boolean): void;
};

describe('CatalogFilterControl', () => {
  beforeEach(() => {
    TestBed.configureTestingModule({ imports: [CatalogFilterControl] });
  });

  function setup(kind: QuickFilterKey, query: CatalogQuery) {
    const fixture = TestBed.createComponent(CatalogFilterControl);
    fixture.componentRef.setInput('kind', kind);
    fixture.componentRef.setInput('query', query);
    const patches: CatalogParamsPatch[] = [];
    fixture.componentInstance.paramsChange.subscribe((patch) => patches.push(patch));
    return { events: fixture.componentInstance as unknown as FilterControlEvents, patches };
  }

  it('emits list patches and ignores an unchanged list', () => {
    const { events, patches } = setup('format', { ...DEFAULT_CATALOG_QUERY, formats: ['fb2'] });

    events.onFormatChange(['fb2', 'epub']);
    events.onFormatChange(['fb2']);

    expect(patches).toEqual([{ format: ['fb2', 'epub'], page: null }]);
  });

  it('sets both bounds for an exact year', () => {
    const { events, patches } = setup('year', DEFAULT_CATALOG_QUERY);

    events.onExactYearChange(2006);

    expect(patches).toEqual([{ yearMin: 2006, yearMax: 2006, page: null }]);
  });

  it('keeps year bounds ordered when either boundary crosses the other', () => {
    const query = { ...DEFAULT_CATALOG_QUERY, yearMin: 1990, yearMax: 2000 };
    const min = setup('year', query);
    const max = setup('year', query);

    min.events.onYearMinChange(2010);
    max.events.onYearMaxChange(1980);

    expect(min.patches).toEqual([{ yearMin: 2010, yearMax: 2010, page: null }]);
    expect(max.patches).toEqual([{ yearMax: 1980, yearMin: 1980, page: null }]);
  });

  it('clears a disabled boolean filter through a null query param', () => {
    const { events, patches } = setup('hideRead', { ...DEFAULT_CATALOG_QUERY, hideRead: true });

    events.onHideReadChange(false);

    expect(patches).toEqual([{ hideRead: null, page: null }]);
  });
});
