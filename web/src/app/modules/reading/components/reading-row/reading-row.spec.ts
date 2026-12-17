import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  DownOutline,
  DownloadOutline,
  LoadingOutline,
  PlusOutline,
  ReadOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { AuthStore } from '@app/services/auth/auth-store';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import type { ReadingRow } from '@app/services/reading/reading-cache.service';
import { ReadingStatusControl } from '../reading-status-control/reading-status-control';
import { ReadingRowCard } from './reading-row';

const ROW: ReadingRow = {
  key: 's:pub-1',
  publication: {
    id: 'pub-1',
    title: 'Война и мир',
    authors: [{ id: 'a1', name: 'Толстой Лев' }],
    file: { id: 'file-1', format: 'fb2', availability: 'available' }
  },
  status: 'reading',
  statusUpdatedAt: '2026-12-01T10:00:00Z',
  fraction: 0.42,
  progressFileId: 'file-1',
  progressFormat: 'fb2'
};

describe('ReadingRowCard', () => {
  let http: HttpTestingController;
  let fixture: ComponentFixture<ReadingRowCard>;

  async function setup(history = false): Promise<void> {
    resetLocalCollectionsForTests();
    await TestBed.configureTestingModule({
      imports: [
        ReadingRowCard,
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
        provideNzIcons([DownOutline, DownloadOutline, LoadingOutline, PlusOutline, ReadOutline])
      ]
    }).compileComponents();
    http = TestBed.inject(HttpTestingController);
    const authStore = TestBed.inject(AuthStore);
    authStore.state.set('authenticated');
    authStore.applyUser({ id: 'user-1', login: 'reader', role: 'reader' });

    fixture = TestBed.createComponent(ReadingRowCard);
    fixture.componentRef.setInput('row', ROW);
    fixture.componentRef.setInput('history', history);
    fixture.componentRef.setInput('readLabelKey', 'reading.continueTitle');
    fixture.detectChanges();
    await Promise.resolve();
    const cover = http.match((request) => request.url.startsWith('/api/v1/publications/cover'));
    for (const request of cover) {
      request.flush(new Blob([]));
    }
    fixture.detectChanges();
  }

  afterEach(() => http.verify());

  it('renders compact actions, progress and reads the last position file', async () => {
    await setup();
    const element = fixture.nativeElement as HTMLElement;
    const readLink = element.querySelector<HTMLAnchorElement>('a.reading-row__read');

    expect(element.querySelector('.reading-row__title')?.textContent).toContain('Война и мир');
    expect(element.querySelector('.reading-row__percent')?.textContent).toContain('42%');
    expect(readLink?.getAttribute('href')).toContain('/read/file-1');
    expect(readLink?.textContent).toContain('reading.continueTitle');
    expect(
      element.querySelector(
        '.reading-row__offline--desktop .save-offline-button:not(.save-offline-button--compact)'
      )
    ).not.toBeNull();
    expect(
      element.querySelector('.reading-row__offline--mobile .save-offline-button--compact')
    ).not.toBeNull();
    expect(element.querySelector('bc-add-to-shelf')).not.toBeNull();
  });

  it('forwards a status change from the isolated status control', async () => {
    await setup();
    const emitted: string[] = [];
    fixture.componentInstance.statusChange.subscribe((status) => emitted.push(status));
    const control = fixture.debugElement.query(By.directive(ReadingStatusControl))
      .componentInstance as unknown as { onChange: (value: string) => void };

    control.onChange('done');

    expect(emitted).toEqual(['done']);
  });

  it('hides status and shelf actions in history', async () => {
    await setup(true);
    const element = fixture.nativeElement as HTMLElement;

    expect(element.querySelector('bc-reading-status-control')).toBeNull();
    expect(element.querySelector('bc-add-to-shelf')).toBeNull();
    expect(element.querySelector('bc-save-offline-button')).not.toBeNull();
  });
});
