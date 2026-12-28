import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import {
  CaretDownOutline,
  CheckOutline,
  CloseOutline,
  ColumnWidthOutline,
  LoadingOutline,
  MinusOutline
} from '@ant-design/icons-angular/icons';
import { TranslocoTestingModule } from '@jsverse/transloco';

import { OpenAPI } from '@app/api/generated';
import { ComicFilterControl } from './comic-filter-control';
import { EMPTY_COMICS_QUERY } from '../../comics-query';

describe('ComicFilterControl', () => {
  async function setup(
    kind: 'year' | 'writer' | 'seriesStatus',
    query = EMPTY_COMICS_QUERY,
    yearRangeMode = false
  ) {
    OpenAPI.BASE = '';
    const fixture = TestBed.configureTestingModule({
      imports: [
        ComicFilterControl,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzI18n(ru_RU),
        provideNzIcons([
          CaretDownOutline,
          CheckOutline,
          CloseOutline,
          ColumnWidthOutline,
          LoadingOutline,
          MinusOutline
        ])
      ]
    }).createComponent(ComicFilterControl);
    fixture.componentRef.setInput('kind', kind);
    fixture.componentRef.setInput('query', query);
    fixture.componentRef.setInput('yearRangeMode', yearRangeMode);
    fixture.detectChanges();
    await fixture.whenStable();
    return fixture;
  }

  it('sets both year bounds in exact mode', async () => {
    const fixture = await setup('year');
    const patches: unknown[] = [];
    fixture.componentInstance.filtersChange.subscribe((patch) => patches.push(patch));

    fixture.componentInstance['onExactYearChange'](2019);

    expect(patches).toEqual([{ yearMin: 2019, yearMax: 2019, page: 1 }]);
  });

  it('pulls the opposite year bound so yearMin never exceeds yearMax', async () => {
    const fixture = await setup('year', { ...EMPTY_COMICS_QUERY, yearMin: 2000, yearMax: 2010 }, true);
    const patches: unknown[] = [];
    fixture.componentInstance.filtersChange.subscribe((patch) => patches.push(patch));

    fixture.componentInstance['onYearMinChange'](2015);
    fixture.componentInstance['onYearMaxChange'](1995);

    expect(patches).toEqual([
      { yearMin: 2015, yearMax: 2015, page: 1 },
      { yearMax: 1995, yearMin: 1995, page: 1 }
    ]);
  });

  it('renders credit suggest filters and emits list patches', async () => {
    const fixture = await setup('writer');
    const http = TestBed.inject(HttpTestingController);
    const top = http.expectOne((req) => req.url.startsWith('/api/v1/comics/filters'));
    expect(top.request.url).toContain('field=comicWriters');
    top.flush({ items: ['Alan Moore'] });

    const patches: unknown[] = [];
    fixture.componentInstance.filtersChange.subscribe((patch) => patches.push(patch));
    fixture.componentInstance['onListValuesChange'](['Alan Moore']);

    expect(patches).toEqual([{ writers: ['Alan Moore'], page: 1 }]);
    http.verify();
  });

  it('renders seriesStatus select and emits validated value or reset', async () => {
    const fixture = await setup('seriesStatus', { ...EMPTY_COMICS_QUERY, seriesStatus: 'want' });
    const patches: unknown[] = [];
    fixture.componentInstance.filtersChange.subscribe((patch) => patches.push(patch));

    expect(fixture.nativeElement.querySelector('bc-select')).not.toBeNull();
    fixture.componentInstance['onSeriesStatusChange']('done');
    fixture.componentRef.setInput('query', { ...EMPTY_COMICS_QUERY, seriesStatus: 'done' });
    // Повтор текущего значения не эмитит.
    fixture.componentInstance['onSeriesStatusChange']('done');
    fixture.componentInstance['onSeriesStatusChange'](null);
    fixture.componentRef.setInput('query', { ...EMPTY_COMICS_QUERY, seriesStatus: '' });
    fixture.componentInstance['onSeriesStatusChange']('invalid');

    expect(patches).toEqual([{ seriesStatus: 'done', page: 1 }, { seriesStatus: '', page: 1 }]);
  });
});
