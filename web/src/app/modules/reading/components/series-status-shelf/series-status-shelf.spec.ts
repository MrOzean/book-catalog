import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideNzI18n } from 'ng-zorro-antd/i18n';
import { ru_RU } from 'ng-zorro-antd/i18n';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { CloseCircleFill, DownOutline } from '@ant-design/icons-angular/icons';

import { SeriesStatusStore, type SeriesStatusDoc } from '@app/services/reading/series-status.service';
import { ShelvesStore } from '@app/services/reading/shelves.service';
import { SeriesStatusShelf } from './series-status-shelf';

function doc(seriesId: string, status: 'want' | 'reading' | 'done', name: string): SeriesStatusDoc {
  return { id: `u:${seriesId}`, userId: 'u', seriesId, status, seriesName: name, updatedAt: '2026-12-28T10:00:00Z', deviceId: 'd' };
}

describe('SeriesStatusShelf', () => {
  async function setup(statusInput = 'want', query = '') {
    const docs = signal<ReadonlyMap<string, SeriesStatusDoc>>(
      new Map([
        ['s1', doc('s1', 'want', 'Injustice')],
        ['s2', doc('s2', 'want', 'Batman')],
        ['s3', doc('s3', 'reading', 'Naruto')]
      ])
    );
    const setStatus = vi.fn().mockImplementation(async (seriesId: string, next: string) => {
      const nextMap = new Map(docs());
      if (next === 'none') nextMap.delete(seriesId);
      else nextMap.set(seriesId, { ...nextMap.get(seriesId)!, status: next as 'want' });
      docs.set(nextMap);
    });
    const storeStub = {
      enabled: signal(true),
      bySeriesId: docs,
      setStatus
    };
    const shelvesStub = {
      hydrateSeries: vi.fn().mockResolvedValue(new Map())
    };

    await TestBed.configureTestingModule({
      imports: [
        SeriesStatusShelf,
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
        provideNzIcons([CloseCircleFill, DownOutline]),
        { provide: SeriesStatusStore, useValue: storeStub },
        { provide: ShelvesStore, useValue: shelvesStub }
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(SeriesStatusShelf);
    fixture.componentRef.setInput('status', statusInput);
    fixture.componentRef.setInput('query', query);
    fixture.detectChanges();
    return { fixture, setStatus, docs };
  }

  it('renders only series matching the tab status and filters by search query', async () => {
    const { fixture } = await setup('want');
    const host = fixture.nativeElement as HTMLElement;
    const rows = [...host.querySelectorAll('.series-shelf__row')];
    expect(rows.length).toBe(2);
    expect(rows.map((r) => r.textContent).join(' ')).toContain('Injustice');
    expect(rows.map((r) => r.textContent).join(' ')).not.toContain('Naruto');
    const allLink = host.querySelector('.series-shelf__all') as HTMLAnchorElement;
    expect(allLink.getAttribute('href')).toContain('seriesStatus=want');

    fixture.componentRef.setInput('query', 'Bat');
    fixture.detectChanges();
    expect(host.querySelectorAll('.series-shelf__row').length).toBe(1);
    expect(host.querySelector('.series-shelf__name')?.textContent).toContain('Batman');
  });

  it('changes series status through store and removes it from current shelf', async () => {
    const { fixture, setStatus } = await setup('want');
    const comp = fixture.componentInstance as unknown as {
      onStatusSelect: (d: SeriesStatusDoc, v: unknown) => void;
      rows: () => Array<{ doc: SeriesStatusDoc }>;
    };
    const target = comp.rows()[0].doc;
    comp.onStatusSelect(target, 'reading');
    fixture.detectChanges();
    expect(setStatus).toHaveBeenCalledWith('s1', 'reading', 'Injustice');
    expect(comp.rows().length).toBe(1);

    comp.onStatusSelect(comp.rows()[0].doc, null);
    fixture.detectChanges();
    expect(setStatus).toHaveBeenLastCalledWith('s2', 'none', 'Batman');
    expect((fixture.nativeElement as HTMLElement).querySelector('.series-shelf')).toBeNull();
  });

  it('renders nothing on non-status tabs or when no series match', async () => {
    const { fixture } = await setup('history');
    expect((fixture.nativeElement as HTMLElement).querySelector('.series-shelf')).toBeNull();
  });
});
