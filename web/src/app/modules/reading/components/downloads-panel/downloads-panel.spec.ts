import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { DeleteOutline, DownOutline, DownloadOutline, ReadOutline, ReloadOutline, RightOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { AuthStore } from '@app/services/auth/auth-store';
import { DownloadDoc, DownloadManager } from '@app/services/books/download-manager.service';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { DownloadsPanel } from './downloads-panel';

const tick = async (): Promise<void> => {
  for (let i = 0; i < 6; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

const USER = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'reader',
  role: 'reader' as const,
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z'
};

function doc(overrides: Partial<DownloadDoc>): DownloadDoc {
  return {
    id: `${USER.id}:file-1`,
    userId: USER.id,
    publicationId: 'pub-1',
    fileId: 'file-1',
    format: 'fb2',
    localFormat: 'fb2',
    title: 'Война и мир',
    authors: ['Лев Толстой'],
    language: 'ru',
    genres: ['fiction'],
    annotation: 'Роман-эпопея',
    state: 'ready',
    origin: 'explicit',
    kind: 'books',
    bytesTotal: 1024,
    bytesReceived: 1024,
    createdAt: '2026-12-12T10:00:00.000Z',
    updatedAt: '2026-12-12T10:00:00.000Z',
    ...overrides
  };
}

describe('DownloadsPanel', () => {
  beforeEach(() => {
    resetLocalCollectionsForTests();
    TestBed.configureTestingModule({
      imports: [
        DownloadsPanel,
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
        provideNzIcons([DeleteOutline, DownOutline, DownloadOutline, ReadOutline, ReloadOutline, RightOutline])
      ]
    });
    const auth = TestBed.inject(AuthStore);
    auth.applyUser(USER);
    auth.state.set('authenticated');
    Object.defineProperty(navigator, 'storage', {
      configurable: true,
      value: {
        getDirectory: vi.fn(),
        estimate: vi.fn(async () => ({ usage: 2048, quota: 4096 })),
        persisted: vi.fn(async () => true)
      }
    });
  });

  it('lists downloaded books, filters locally and removes them', async () => {
    const manager = TestBed.inject(DownloadManager);
    await manager.ready();
    // Наполняем коллекцию через тот же приватный путь, что и refresh.
    const collection = (manager as unknown as { collection: { insert: (doc: DownloadDoc) => Promise<unknown> } }).collection;
    await collection.insert(doc({}));
    await collection.insert(doc({
      id: `${USER.id}:file-2`,
      fileId: 'file-2',
      title: 'Мастер и Маргарита',
      authors: ['Михаил Булгаков']
    }));
    await manager.refresh();

    const fixture = TestBed.createComponent(DownloadsPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const page = fixture.componentInstance as unknown as {
      query: { set: (value: string) => void };
      filtered: () => DownloadDoc[];
      remove: (item: DownloadDoc) => Promise<void>;
    };
    expect(page.filtered()).toHaveLength(2);

    page.query.set('булгаков');
    fixture.detectChanges();
    expect(page.filtered().map((item) => item.title)).toEqual(['Мастер и Маргарита']);

    page.query.set('xyz');
    expect(page.filtered()).toHaveLength(0);

    page.query.set('');
    await page.remove(manager.items()[0]);
    expect(manager.items()).toHaveLength(1);
  });
});
