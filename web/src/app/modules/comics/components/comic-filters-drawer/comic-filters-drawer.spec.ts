import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { CaretDownOutline, CheckOutline, CloseOutline, LoadingOutline } from '@ant-design/icons-angular/icons';

import { OpenAPI } from '@app/api/generated';
import { ComicFiltersDrawer } from './comic-filters-drawer';
import { EMPTY_COMICS_QUERY, type ComicsQuery } from '../../comics-query';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('ComicFiltersDrawer', () => {
  beforeEach(() => {
    OpenAPI.BASE = '';
  });

  it('does not load facets while closed and emits patches when open', async () => {
    const fixture = TestBed.configureTestingModule({
      imports: [
        ComicFiltersDrawer,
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
        provideNzIcons([CaretDownOutline, CheckOutline, CloseOutline, LoadingOutline])
      ]
    }).createComponent(ComicFiltersDrawer);
    fixture.componentRef.setInput('query', EMPTY_COMICS_QUERY);
    fixture.detectChanges();
    await tick();

    const http = TestBed.inject(HttpTestingController);
    http.expectNone((req) => req.url.startsWith('/api/v1/comics/filters'));

    const patches: Partial<ComicsQuery>[] = [];
    fixture.componentInstance.filtersChange.subscribe((patch) => patches.push(patch));
    fixture.componentRef.setInput('open', true);
    fixture.detectChanges();
    await tick();

    // Все 15 suggest-полей инициализируются при открытии и запрашивают топ фасетов.
    const requests = http.match((req) => req.url.startsWith('/api/v1/comics/filters'));
    expect(requests.length).toBe(15);
    for (const req of requests) {
      req.flush({ items: [] });
    }

    (fixture.componentInstance as unknown as { onValuesChange: (key: string, values: string[]) => void })
      .onValuesChange('publishers', ['Marvel']);
    (fixture.componentInstance as unknown as { onYearChange: (key: 'yearMin', value: number) => void })
      .onYearChange('yearMin', 2000);
    expect(patches).toEqual([
      { publishers: ['Marvel'], page: 1 },
      { yearMin: 2000, page: 1 }
    ]);
    http.verify();
  });
});
