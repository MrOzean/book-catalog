import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { BookFileStore } from '@app/services/books/book-file-store';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { StoragePolicyService } from '@app/services/books/storage-policy';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { OpenAPI } from '@app/api/generated';
import { ReaderSourceService } from './reader-source';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('ReaderSourceService', () => {
  let service: ReaderSourceService;
  let http: HttpTestingController;
  let online: boolean;
  let cached: Blob | null;

  beforeEach(() => {
    OpenAPI.BASE = '';
    online = true;
    cached = null;
    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        ReaderSourceService,
        { provide: BookFileStore, useValue: { get: vi.fn(async () => cached), put: vi.fn(async () => undefined) } },
        { provide: DownloadManager, useValue: { registerDownloaded: vi.fn(), queueAuto: vi.fn() } },
        { provide: NetworkStatus, useValue: { online: () => online } },
        {
          provide: StoragePolicyService,
          useValue: {
            snapshot: () => ({
              booksAutoSave: false,
              booksPreloadNext: false,
              comicsAutoSave: false,
              comicsPreloadNext: false,
              autoCacheLimitBooksMb: 0,
              autoCacheLimitComicsMb: 2048,
              preloadMaxSizeMb: 150,
              evictionGraceDays: 3,
              wifiOnlyHeavy: true,
            }),
          },
        },
        { provide: ReadingStateService, useValue: { enabled: () => false } }
      ]
    });
    service = TestBed.inject(ReaderSourceService);
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('loads TXT through server conversion into a local FB2 source', async () => {
    const promise = service.load('file-txt', 'txt', 'pub-1', new AbortController().signal);
    await tick();
    const request = http.expectOne('/api/v1/publications/file?fileId=file-txt&format=txt&convert=fb2');
    request.flush(new Blob(['<FictionBook/>']));
    const source = await promise;

    expect(source).toMatchObject({ sourceFormat: 'txt', localFormat: 'fb2' });
    expect(source.file.name).toBe('book.fb2');
  });

  it('aborts an in-flight download when the open is superseded', async () => {
    const abort = new AbortController();
    const promise = service.load('file-1', 'fb2', 'pub-1', abort.signal);
    await tick();
    const request = http.expectOne('/api/v1/publications/file?fileId=file-1&format=fb2');
    abort.abort();

    await expect(promise).rejects.toMatchObject({ state: 'error' });
    expect(request.cancelled).toBe(true);
  });

  it('returns offline when OPFS misses and network is unavailable', async () => {
    online = false;
    const promise = service.load('file-1', 'fb2', 'pub-1', new AbortController().signal);
    await expect(promise).rejects.toMatchObject({ state: 'offline' });
  });

  it('opens a remote comic through the manifest without downloading the archive', async () => {
    const promise = service.load('file-cbz', 'cbr', 'pub-c', new AbortController().signal);
    await tick();
    const request = http.expectOne('/api/v1/comics/manifest?fileId=file-cbz');
    request.flush({
      fileId: 'file-cbz',
      publicationId: 'pub-c',
      title: 'Punisher 001',
      issueKind: 'regular',
      readingDirection: 'rtl',
      pages: [{ index: 0, name: '1.jpg', width: 800, height: 1200, size: 1000, format: 'jpg' }]
    });
    const source = await promise;

    expect(source).toMatchObject({
      fileId: 'file-cbz',
      publicationId: 'pub-c',
      sourceFormat: 'cbr',
      localFormat: 'cbz',
      remote: true,
      comicManifest: { readingDirection: 'rtl' }
    });
    expect(TestBed.inject(DownloadManager).registerDownloaded).not.toHaveBeenCalled();
  });

  it('opens an explicitly downloaded CBZ from OPFS without network', async () => {
    online = false;
    cached = new Blob(['zip-bytes']);
    const source = await service.load('file-cbz', 'cbz', 'pub-c', new AbortController().signal);
    expect(source).toMatchObject({ sourceFormat: 'cbz', localFormat: 'cbz', blob: cached });
  });

  it('loads PDF natively without convert and caches it in OPFS as pdf', async () => {
    const promise = service.load('file-pdf', 'pdf', 'pub-1', new AbortController().signal);
    await tick();
    const request = http.expectOne('/api/v1/publications/file?fileId=file-pdf&format=pdf');
    request.flush(new Blob(['%PDF-1.7\n'], { type: 'application/pdf' }));
    const source = await promise;

    expect(source).toMatchObject({ sourceFormat: 'pdf', localFormat: 'pdf', publicationId: 'pub-1' });
    expect(source.file.name).toBe('book.pdf');
    expect(TestBed.inject(BookFileStore).put).toHaveBeenCalledWith(
      'file-pdf',
      'pdf',
      expect.any(Blob)
    );
  });

  it('opens a PDF from OPFS without network when cached', async () => {
    online = false;
    cached = new Blob(['%PDF-1.7\n']);
    const source = await service.load('file-pdf', 'pdf', 'pub-1', new AbortController().signal);
    expect(source).toMatchObject({ sourceFormat: 'pdf', localFormat: 'pdf', blob: cached });
  });

  it('does not request unsupported formats', async () => {
    await expect(service.load('file-1', 'djvu', 'pub-1', new AbortController().signal)).rejects.toMatchObject({
      state: 'unsupported'
    });
  });
});
