import { BookFileStore } from './book-file-store';

/** Минимальный fake OPFS-каталог поверх Map. */
function fakeDirectory() {
  const files = new Map<string, Blob>();
  return {
    files,
    getFileHandle: (name: string, options?: { create?: boolean }) => {
      if (!files.has(name)) {
        if (!options?.create) {
          return Promise.reject(new DOMException('not found', 'NotFoundError'));
        }
        files.set(name, new Blob());
      }
      return Promise.resolve({
        getFile: () => Promise.resolve(files.get(name)!),
        createWritable: () => {
          let written: BlobPart = new Blob();
          return Promise.resolve({
            write: (data: BlobPart) => {
              written = data;
              return Promise.resolve();
            },
            close: () => {
              files.set(name, new Blob([written]));
              return Promise.resolve();
            }
          });
        }
      });
    },
    removeEntry: (name: string) =>
      files.delete(name)
        ? Promise.resolve()
        : Promise.reject(new DOMException('not found', 'NotFoundError'))
  };
}

function stubOpfs(dir: ReturnType<typeof fakeDirectory>): void {
  Object.defineProperty(navigator, 'storage', {
    value: { getDirectory: () => Promise.resolve({ getDirectoryHandle: () => Promise.resolve(dir) }) },
    configurable: true
  });
}

describe('BookFileStore', () => {
  afterEach(() => {
    // Возвращаем jsdom-состояние: navigator.storage отсутствует.
    delete (navigator as { storage?: unknown }).storage;
  });

  it('is a no-op when OPFS is unavailable', async () => {
    const store = new BookFileStore();
    expect(await store.get('file-1', 'fb2')).toBeNull();
    await store.put('file-1', 'fb2', new Blob(['x']));
    await store.delete('file-1', 'fb2');
  });

  it('stores, returns and deletes files', async () => {
    const dir = fakeDirectory();
    stubOpfs(dir);
    const store = new BookFileStore();

    await store.put('file-1', 'fb2', new Blob(['<FictionBook/>']));
    const file = await store.get('file-1', 'fb2');
    expect(await file?.text()).toBe('<FictionBook/>');

    // Другой формат того же файла — промах кэша.
    expect(await store.get('file-1', 'epub')).toBeNull();

    await store.delete('file-1', 'fb2');
    expect(await store.get('file-1', 'fb2')).toBeNull();
  });
});
