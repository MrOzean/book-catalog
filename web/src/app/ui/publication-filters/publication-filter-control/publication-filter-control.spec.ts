import { TestBed } from '@angular/core/testing';

import {
  DEFAULT_PUBLICATION_FILTERS,
  PublicationFilterKey,
  PublicationFilterPatch,
  PublicationFilters,
} from '@app/services/publication-filters/publication-filters';
import { PublicationFilterControl } from './publication-filter-control';

type FilterControlEvents = {
  onFormatChange(values: string[]): void;
  onExactYearChange(value: number | null): void;
  onYearMinChange(value: number | null): void;
  onYearMaxChange(value: number | null): void;
  onHideReadChange(checked: boolean): void;
};

describe('PublicationFilterControl', () => {
  beforeEach(() => {
    TestBed.configureTestingModule({ imports: [PublicationFilterControl] });
  });

  function setup(kind: PublicationFilterKey, filters: PublicationFilters) {
    const fixture = TestBed.createComponent(PublicationFilterControl);
    fixture.componentRef.setInput('kind', kind);
    fixture.componentRef.setInput('filters', filters);
    const patches: PublicationFilterPatch[] = [];
    fixture.componentInstance.filtersChange.subscribe((patch) => patches.push(patch));
    return { events: fixture.componentInstance as unknown as FilterControlEvents, patches };
  }

  it('emits list patches and ignores an unchanged list', () => {
    const { events, patches } = setup('format', {
      ...DEFAULT_PUBLICATION_FILTERS,
      formats: ['fb2'],
    });

    events.onFormatChange(['fb2', 'epub']);
    events.onFormatChange(['fb2']);

    expect(patches).toEqual([{ format: ['fb2', 'epub'] }]);
  });

  it('sets both bounds for an exact year', () => {
    const { events, patches } = setup('year', DEFAULT_PUBLICATION_FILTERS);

    events.onExactYearChange(2006);

    expect(patches).toEqual([{ yearMin: 2006, yearMax: 2006 }]);
  });

  it('keeps year bounds ordered when either boundary crosses the other', () => {
    const filters = { ...DEFAULT_PUBLICATION_FILTERS, yearMin: 1990, yearMax: 2000 };
    const min = setup('year', filters);
    const max = setup('year', filters);

    min.events.onYearMinChange(2010);
    max.events.onYearMaxChange(1980);

    expect(min.patches).toEqual([{ yearMin: 2010, yearMax: 2010 }]);
    expect(max.patches).toEqual([{ yearMax: 1980, yearMin: 1980 }]);
  });

  it('clears a disabled boolean filter through a null query param', () => {
    const { events, patches } = setup('hideRead', {
      ...DEFAULT_PUBLICATION_FILTERS,
      hideRead: true,
    });

    events.onHideReadChange(false);

    expect(patches).toEqual([{ hideRead: null }]);
  });
});
