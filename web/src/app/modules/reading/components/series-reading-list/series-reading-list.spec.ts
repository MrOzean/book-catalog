import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { CloseCircleFill, CloseOutline, DownOutline, PlusOutline, ReadOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { of } from 'rxjs';

import type { catalog_ComicSeries } from '@app/api/generated/models/catalog_ComicSeries';
import type { catalog_ComicSeriesDetail } from '@app/api/generated/models/catalog_ComicSeriesDetail';
import { ComicsService } from '@app/api/generated/services/ComicsService';
import { SeriesStatusStore, type SeriesStatusDoc } from '@app/services/reading/series-status.service';
import { ShelvesStore } from '@app/services/reading/shelves.service';
import { SeriesReadingList } from './series-reading-list';

function doc(seriesId: string, status: 'want' | 'reading' | 'done', name: string): SeriesStatusDoc {
  return { id: `u:${seriesId}`, userId: 'u', seriesId, status, seriesName: name, updatedAt: '2026-12-28T10:00:00Z', deviceId: 'd' };
}

describe('SeriesReadingList', () => {
  it('renders series matching status and query, hydrates cards/details and handles status changes', async () => {
    const docs = signal<ReadonlyMap<string, SeriesStatusDoc>>(
      new Map([
        ['s1', doc('s1', 'want', 'Injustice')],
        ['s2', doc('s2', 'want', 'Batman')],
        ['s3', doc('s3', 'reading', 'Naruto')]
      ])
    );
    const setStatus = vi.fn().mockResolvedValue(undefined);
    const hydrateSeries = vi.fn().mockImplementation(async (ids: string[]) =>
      new Map(ids.map((id) => [id, { id, name: id === 's1' ? 'Injustice' : 'Batman', coverFileId: `cover-${id}` } as catalog_ComicSeries]))
    );
    const getDetail = vi.fn().mockImplementation(({ seriesId }: { seriesId: string }) =>
      of({ series: { id: seriesId }, totalPages: 10, readPages: 2, issues: [] } as catalog_ComicSeriesDetail)
    );

    await TestBed.configureTestingModule({
      imports: [
        SeriesReadingList,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzI18n(ru_RU),
        provideNzIcons([CloseCircleFill, CloseOutline, DownOutline, PlusOutline, ReadOutline]),
        { provide: SeriesStatusStore, useValue: { enabled: signal(true), bySeriesId: docs, setStatus } },
        { provide: ShelvesStore, useValue: { hydrateSeries } },
        { provide: ComicsService, useValue: { getApiV1ComicsSeriesDetail: getDetail } }
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(SeriesReadingList);
    fixture.componentRef.setInput('status', 'want');
    fixture.detectChanges();
    await new Promise((r) => setTimeout(r, 50));
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelectorAll('bc-series-reading-row').length).toBe(2);
    expect(host.textContent).toContain('Injustice');
    expect(host.textContent).not.toContain('Naruto');

    fixture.componentRef.setInput('query', 'Bat');
    fixture.detectChanges();
    expect(host.querySelectorAll('bc-series-reading-row').length).toBe(1);
    expect(host.textContent).toContain('Batman');

    fixture.componentInstance['onStatusChange'](doc('s2', 'want', 'Batman'), 'reading');
    expect(setStatus).toHaveBeenCalledWith('s2', 'reading', expect.anything());
  });
});
