import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { BookFileStore } from '@app/services/books/book-file-store';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { ReadingPrefs } from '@app/modules/reading/reading-prefs';
import { ReaderSourceService } from './reader-source';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('ReaderSourceService', () => {
  let service: ReaderSourceService;
  let http: HttpTestingController;
  let online: boolean;
  let cached: Blob | null;

  beforeEach(() => {
    online = true;
    cached = null;
    TestBed.configureTestingModule({
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        ReaderSourceService,
        { provide: BookFileStore, useValue: { get: vi.fn(async () => cached), put: vi.fn(async () => undefined) } },
        { provide: DownloadManager, useValue: { registerDownloaded: vi.fn() } },
        { provide: NetworkStatus, useValue: { online: () => online } },
        { provide: ReadingPrefs, useValue: { autoDownloadOnRead: () => false } },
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

  it('does not request unsupported formats', async () => {
    await expect(service.load('file-1', 'pdf', 'pub-1', new AbortController().signal)).rejects.toMatchObject({
      state: 'unsupported'
    });
  });
});
