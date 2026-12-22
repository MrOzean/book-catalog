import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';

import { PublicationsService } from '@app/api/generated/services/PublicationsService';
import { OpenAPI } from '@app/api/generated';
import { CacheGc } from '@app/services/books/cache-gc.service';
import { DownloadManager, type DownloadFileMeta } from '@app/services/books/download-manager.service';
import { StoragePolicyService } from '@app/services/books/storage-policy';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { ReaderPreload } from './reader-preload';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('ReaderPreload', () => {
  let preload: ReaderPreload;
  let http: HttpTestingController;
  let queueAuto: ReturnType<typeof vi.fn>;
  let canAccommodate: ReturnType<typeof vi.fn>;
  let policy: StoragePolicyService;
  let online: boolean;

  function setupPolicy(patch: Record<string, unknown>): void {
    policy.update({
      booksAutoSave: false,
      booksPreloadNext: false,
      comicsAutoSave: false,
      comicsPreloadNext: false,
      autoCacheLimitBooksMb: 0,
      autoCacheLimitComicsMb: 2048,
      preloadMaxSizeMb: 150,
      evictionGraceDays: 3,
      wifiOnlyHeavy: false,
      ...patch,
    });
  }

  beforeEach(() => {
    online = true;
    OpenAPI.BASE = '';
    TestBed.configureTestingModule({
      providers: [
        ReaderPreload,
        provideHttpClient(),
        provideHttpClientTesting(),
        {
          provide: CacheGc,
          useValue: { canAccommodate: vi.fn(async () => true) },
        },
        {
          provide: DownloadManager,
          useValue: { queueAuto: vi.fn(async () => undefined) },
        },
        {
          provide: NetworkStatus,
          useValue: { online: () => online },
        },
        {
          provide: ReadingStateService,
          useValue: { enabled: () => true },
        },
      ],
    });
    preload = TestBed.inject(ReaderPreload);
    http = TestBed.inject(HttpTestingController);
    policy = TestBed.inject(StoragePolicyService);
    queueAuto = TestBed.inject(DownloadManager).queueAuto as ReturnType<typeof vi.fn>;
    canAccommodate = TestBed.inject(CacheGc).canAccommodate as ReturnType<typeof vi.fn>;
    setupPolicy({});
  });

  afterEach(() => http.verify());

  it('preloads the next book volume with file metadata', async () => {
    setupPolicy({ booksPreloadNext: true });
    const promise = preload.preloadNextBook('pub-1');
    await tick();
    const request = http.expectOne('/api/v1/publications/next-in-series?id=pub-1');
    request.flush({
      id: 'pub-2',
      title: 'Том 2',
      seriesName: 'Серия',
      seriesNumber: '2',
      file: { id: 'file-2', format: 'fb2', size: 1024, availability: 'available' },
    });
    await promise;

    expect(queueAuto).toHaveBeenCalledWith({
      publicationId: 'pub-2',
      fileId: 'file-2',
      format: 'fb2',
      title: 'Том 2',
      seriesName: 'Серия',
      seriesNumber: '2',
      size: 1024,
    } satisfies DownloadFileMeta);
  });

  it('treats 204 as "no next volume" without queueing', async () => {
    setupPolicy({ booksPreloadNext: true });
    const promise = preload.preloadNextBook('pub-1');
    await tick();
    http.expectOne('/api/v1/publications/next-in-series?id=pub-1').flush(null, { status: 204, statusText: 'No Content' });
    await promise;
    expect(queueAuto).not.toHaveBeenCalled();
  });

  it('preloads the next unread comic issue via manifest sizes', async () => {
    setupPolicy({ comicsPreloadNext: true });
    const promise = preload.preloadNextComic('file-1');
    await tick();
    http.expectOne('/api/v1/comics/manifest?fileId=file-1').flush({
      fileId: 'file-1',
      publicationId: 'pub-1',
      nextUnreadFileId: 'file-2',
      nextFileFormat: 'cbz',
      nextFileSize: 1024,
      nextUnreadFileSize: 2048,
    });
    await tick();
    // publicationId следующего выпуска дозапрашивается его манифестом.
    http.expectOne('/api/v1/comics/manifest?fileId=file-2').flush({
      fileId: 'file-2',
      publicationId: 'pub-2',
      title: 'Выпуск 2',
    });
    await promise;

    expect(queueAuto).toHaveBeenCalledWith(
      expect.objectContaining({
        publicationId: 'pub-2',
        fileId: 'file-2',
        format: 'cbz',
        size: 2048,
      }),
    );
  });

  it('skips files above the preload size cap', async () => {
    setupPolicy({ booksPreloadNext: true, preloadMaxSizeMb: 1 });
    const promise = preload.preloadNextBook('pub-1');
    await tick();
    http.expectOne('/api/v1/publications/next-in-series?id=pub-1').flush({
      id: 'pub-2',
      title: 'Монстр',
      file: { id: 'file-2', format: 'cbz', size: 500 * 1024 * 1024, availability: 'available' },
    });
    await promise;
    expect(queueAuto).not.toHaveBeenCalled();
  });

  it('skips when the policy is off, offline or the cache cannot accommodate', async () => {
    setupPolicy({ booksPreloadNext: false });
    await preload.preloadNextBook('pub-1');
    expect(queueAuto).not.toHaveBeenCalled();
    http.expectNone('/api/v1/publications/next-in-series?id=pub-1');

    setupPolicy({ booksPreloadNext: true });
    online = false;
    await preload.preloadNextBook('pub-1');
    http.expectNone('/api/v1/publications/next-in-series?id=pub-1');

    online = true;
    canAccommodate.mockResolvedValue(false);
    const promise = preload.preloadNextBook('pub-1');
    await tick();
    http.expectOne('/api/v1/publications/next-in-series?id=pub-1').flush({
      id: 'pub-2',
      title: 'Том 2',
      file: { id: 'file-2', format: 'fb2', size: 1024, availability: 'available' },
    });
    await promise;
    expect(queueAuto).not.toHaveBeenCalled();
  });
});
