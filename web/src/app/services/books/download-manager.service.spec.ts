import { TestBed } from '@angular/core/testing';

import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { AuthStore } from '@app/services/auth/auth-store';
import { resetLocalCollectionsForTests } from '@app/services/local-db';
import { BookFileStore } from './book-file-store';
import { DownloadManager, totalBytesFromHeaders } from './download-manager.service';
import { Xxh64 } from './xxh64';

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
  updatedAt: '2026-11-01T10:00:00Z',
};

const PUBLICATION: catalog_Publication = {
  id: 'pub-1',
  title: 'Офлайн-книга',
  authors: [{ name: 'Автор' }],
  file: { id: 'file-1', format: 'fb2', size: 11, availability: 'available' },
};

function streamOf(text: string, chunkSize = 4): ReadableStream<Uint8Array> {
  const bytes = new TextEncoder().encode(text);
  let offset = 0;
  return new ReadableStream({
    pull(controller) {
      if (offset >= bytes.length) {
        controller.close();
        return;
      }
      controller.enqueue(bytes.slice(offset, offset + chunkSize));
      offset += chunkSize;
    },
  });
}

describe('DownloadManager', () => {
  let manager: DownloadManager;
  let bookFiles: BookFileStore;
  let written: Uint8Array[];
  let promoted: boolean;
  let partDeleted: boolean;
  let openKeepExisting: boolean | undefined;

  beforeEach(() => {
    resetLocalCollectionsForTests();
    TestBed.configureTestingModule({});
    manager = TestBed.inject(DownloadManager);
    bookFiles = TestBed.inject(BookFileStore);
    const auth = TestBed.inject(AuthStore);
    auth.applyUser(USER);
    auth.state.set('authenticated');

    written = [];
    promoted = false;
    partDeleted = false;
    openKeepExisting = undefined;

    vi.spyOn(bookFiles, 'partSize').mockResolvedValue(0);
    vi.spyOn(bookFiles, 'openPart').mockImplementation(async (_fileId, _format, keepExisting) => {
      openKeepExisting = keepExisting;
      return {
        write: async (chunk: Uint8Array) => {
          written.push(chunk);
        },
        close: async () => undefined,
        abort: async () => undefined,
        seek: async () => undefined,
        truncate: async () => undefined,
      } as unknown as FileSystemWritableFileStream;
    });
    vi.spyOn(bookFiles, 'promotePart').mockImplementation(async () => {
      promoted = true;
      return true;
    });
    vi.spyOn(bookFiles, 'deletePart').mockImplementation(async () => {
      partDeleted = true;
    });
    vi.spyOn(bookFiles, 'delete').mockResolvedValue(undefined);

    Object.defineProperty(navigator, 'storage', {
      configurable: true,
      value: {
        getDirectory: vi.fn(),
        estimate: vi.fn(async () => ({ usage: 0, quota: 1024 * 1024 })),
        persist: vi.fn(async () => true),
        persisted: vi.fn(async () => false),
      },
    });
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  it('parses total size from Content-Range and Content-Length', () => {
    expect(totalBytesFromHeaders(new Headers({ 'Content-Range': 'bytes 5-9/100' }), 5)).toBe(100);
    expect(totalBytesFromHeaders(new Headers({ 'Content-Length': '95' }), 5)).toBe(100);
  });

  it('streams a full download into .part, verifies xxh64 and promotes to ready', async () => {
    const hasher = new Xxh64();
    hasher.update(new TextEncoder().encode('hello world'));
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(streamOf('hello world'), {
            status: 200,
            headers: { 'Content-Length': '11', 'X-Content-Hash': `xxh64:${hasher.digestHex()}` },
          }),
      ),
    );

    await manager.download(PUBLICATION);
    await manager.ready();

    expect(promoted).toBe(true);
    expect(openKeepExisting).toBe(false);
    expect(manager.items()).toHaveLength(1);
    expect(manager.items()[0]).toMatchObject({
      state: 'ready',
      bytesReceived: 11,
      title: 'Офлайн-книга',
    });
  });

  it('uses the resolver URL and FB2 OPFS format for TXT downloads', async () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(streamOf('hello world'), {
          status: 200,
          headers: { 'Content-Length': '11' },
        }),
    );
    vi.stubGlobal('fetch', fetchMock);

    await manager.download({
      ...PUBLICATION,
      file: { ...PUBLICATION.file, format: 'TXT' },
    });
    await manager.ready();

    expect(fetchMock).toHaveBeenCalledWith(
      '/api/v1/publications/file?fileId=file-1&format=txt&convert=fb2',
      expect.anything(),
    );
    expect(bookFiles.openPart).toHaveBeenCalledWith('file-1', 'fb2', false);
    expect(manager.items()[0]).toMatchObject({ format: 'txt', localFormat: 'fb2', state: 'ready' });
  });

  it('registers an auto-downloaded Markdown result as local FB2', async () => {
    vi.spyOn(bookFiles, 'has').mockResolvedValue(false);
    const put = vi.spyOn(bookFiles, 'put').mockResolvedValue(undefined);

    await manager.registerDownloaded(
      { publicationId: 'pub-1', fileId: 'file-1', format: 'MD', title: 'Markdown' },
      new Blob(['converted fb2']),
    );

    expect(put).toHaveBeenCalledWith('file-1', 'fb2', expect.any(Blob));
    expect(manager.items()[0]).toMatchObject({ format: 'md', localFormat: 'fb2', state: 'ready' });
  });

  it('rejects a corrupted download on checksum mismatch and removes .part', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response(streamOf('hello world'), {
            status: 200,
            headers: { 'Content-Length': '11', 'X-Content-Hash': 'xxh64:0000000000000000' },
          }),
      ),
    );

    await manager.download(PUBLICATION);
    await manager.ready();

    expect(promoted).toBe(false);
    expect(partDeleted).toBe(true);
    expect(manager.items()[0]).toMatchObject({
      state: 'failed',
      error: expect.stringContaining('Контрольная сумма'),
    });
  });

  it('resumes an interrupted download with a Range header', async () => {
    vi.spyOn(bookFiles, 'partSize').mockResolvedValue(6);
    const fetchMock = vi.fn(async (_url: string | URL | Request, init?: RequestInit) => {
      expect((init?.headers as Record<string, string>)['Range']).toBe('bytes=6-');
      return new Response(streamOf('world'), {
        status: 206,
        headers: { 'Content-Range': 'bytes 6-10/11', 'Content-Length': '5' },
      });
    });
    vi.stubGlobal('fetch', fetchMock);

    await manager.download(PUBLICATION);
    await manager.ready();

    expect(openKeepExisting).toBe(true);
    expect(promoted).toBe(true);
    expect(manager.items()[0]).toMatchObject({ state: 'ready', bytesReceived: 11 });
  });

  it('fails before fetching when the storage quota is insufficient', async () => {
    vi.mocked(navigator.storage.estimate).mockResolvedValue({ usage: 995, quota: 1000 });
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }));
    vi.stubGlobal('fetch', fetchMock);

    await manager.download(PUBLICATION);
    await manager.ready();

    expect(fetchMock).not.toHaveBeenCalled();
    expect(manager.items()[0]).toMatchObject({
      state: 'failed',
      error: expect.stringContaining('Недостаточно места'),
    });
  });
});
