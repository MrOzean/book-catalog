import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { CloseCircleFill, CloseOutline, DownOutline, PlusOutline, ReadOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';
import { TranslocoTestingModule } from '@jsverse/transloco';

import type { catalog_ComicSeriesDetail } from '@app/api/generated/models/catalog_ComicSeriesDetail';
import type { SeriesStatusDoc } from '@app/services/reading/series-status.service';
import { SeriesReadingRow } from './series-reading-row';

function doc(): SeriesStatusDoc {
  return { id: 'u:s1', userId: 'u', seriesId: 's1', status: 'want', seriesName: 'Injustice', updatedAt: '2026-12-28T10:00:00Z', deviceId: 'd' };
}

describe('SeriesReadingRow', () => {
  async function setup(online = true) {
    await TestBed.configureTestingModule({
      imports: [
        SeriesReadingRow,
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
        provideNzIcons([CloseCircleFill, CloseOutline, DownOutline, PlusOutline, ReadOutline])
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(SeriesReadingRow);
    fixture.componentRef.setInput('doc', doc());
    fixture.componentRef.setInput('online', online);
    fixture.componentRef.setInput('series', { id: 's1', name: 'Injustice', coverFileId: 'cover-1', publisher: 'DC', medium: 'comic' });
    fixture.componentRef.setInput('detail', {
      totalPages: 100,
      readPages: 40,
      nextUnreadFileId: 'file-2',
      issues: [
        { publication: { id: 'pub-1', file: { id: 'file-1', format: 'cbz', availability: 'available' } }, progress: { isRead: true, fraction: 1 } },
        { publication: { id: 'pub-2', file: { id: 'file-2', format: 'cbr', availability: 'available' } }, progress: { isRead: false, fraction: 0.4 } }
      ]
    } as catalog_ComicSeriesDetail);
    fixture.detectChanges();
    return fixture;
  }

  it('looks like a reading row with status control, shelf button and NO download button', async () => {
    const fixture = await setup();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.querySelector('.reading-row')).not.toBeNull();
    const titleLink = host.querySelector('.reading-row__title') as HTMLAnchorElement;
    expect(titleLink.getAttribute('href')).toContain('/comics/series/s1');
    expect(titleLink.textContent).toContain('Injustice');

    // Прогресс и кнопка продолжения на nextUnreadFileId
    expect(host.querySelector('.reading-row__percent')?.textContent?.trim()).toBe('40%');
    const readLink = host.querySelector('a.reading-row__read') as HTMLAnchorElement;
    expect(readLink.getAttribute('href')).toContain('/read/file-2');

    // Кнопка скачивания всей серии намеренно отсутствует.
    expect(host.querySelector('bc-save-offline-button')).toBeNull();

    // Кнопка на полку для серии и переключатель статуса присутствуют.
    expect(host.querySelector('bc-add-to-shelf')).not.toBeNull();
    expect(host.querySelector('bc-reading-status-control')).not.toBeNull();

    let emitted: string | null = null;
    fixture.componentInstance.statusChange.subscribe((s) => (emitted = s));
    (host.querySelector('.series-reading-row__clear') as HTMLButtonElement).click();
    expect(emitted).toBe('none');
  });

  it('falls back to series page link when offline', async () => {
    const fixture = await setup(false);
    const readLink = (fixture.nativeElement as HTMLElement).querySelector('a.reading-row__read') as HTMLAnchorElement;
    expect(readLink.getAttribute('href')).toContain('/comics/series/s1');
    expect(readLink.getAttribute('href')).not.toContain('/read/');
  });
});
