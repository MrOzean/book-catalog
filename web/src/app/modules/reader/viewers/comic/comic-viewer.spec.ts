import type { catalog_ComicManifest } from '@app/api/generated/models/catalog_ComicManifest';
import { DEFAULT_READER_PREFS, type ReaderPrefs } from '../../reader-prefs';
import type { ReaderLocation, ReaderSource } from '../../reader-contract';
import { ComicViewer } from './comic-viewer';

function makeManifest(overrides: Partial<catalog_ComicManifest> = {}): catalog_ComicManifest {
  return {
    fileId: 'file-1',
    publicationId: 'pub-1',
    seriesId: 'series-1',
    seriesName: 'Punisher',
    title: 'Punisher #1',
    issueKind: 'regular',
    readingDirection: 'ltr',
    pages: [
      { index: 0, name: '1.jpg', width: 800, height: 1200, size: 100, format: 'jpg' },
      { index: 1, name: '2.jpg', width: 800, height: 1200, size: 100, format: 'jpg' },
      { index: 2, name: '3.jpg', width: 800, height: 1200, size: 100, format: 'jpg' },
      { index: 3, name: '4.jpg', width: 800, height: 1200, size: 100, format: 'jpg' }
    ],
    nextFileId: 'file-2',
    ...overrides
  };
}

describe('ComicViewer', () => {
  let host: HTMLElement;
  let locations: ReaderLocation[];

  beforeEach(() => {
    host = document.createElement('div');
    locations = [];
    vi.stubGlobal('URL', {
      ...URL,
      createObjectURL: vi.fn(() => `blob:page-${Math.random()}`),
      revokeObjectURL: vi.fn()
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  async function openViewer(
    manifest = makeManifest(),
    prefs: Partial<ReaderPrefs> = {},
    remote = true
  ): Promise<{ viewer: ComicViewer; loadRemotePage: ReturnType<typeof vi.fn> }> {
    const loadRemotePage = vi.fn(async (_fileId: string, page: number) => new Blob([`img-${page}`]));
    const viewer = new ComicViewer({
      loadRemotePage,
      translate: (key, params) => `${key}:${params?.['page'] ?? ''}`
    });
    const source: ReaderSource = {
      fileId: 'file-1',
      publicationId: 'pub-1',
      sourceFormat: 'cbz',
      localFormat: 'cbz',
      blob: new Blob(),
      file: new File([], 'remote.cbz'),
      remote,
      comicManifest: remote ? manifest : undefined
    };
    await viewer.open(host, source, { onRelocate: (location) => locations.push(location) }, new AbortController().signal);
    viewer.setPreferences({ ...DEFAULT_READER_PREFS, ...prefs });
    await viewer.init(null);
    return { viewer, loadRemotePage };
  }

  it('exposes comic capabilities and restores the saved page locator', async () => {
    const { viewer } = await openViewer();
    expect(viewer.capabilities).toMatchObject({ comicLayout: true, typography: false, seek: true });

    viewer.goToLocator({ type: 'page', page: 2, total: 4 });
    const last = locations.at(-1)!;
    expect(last.locator).toEqual({ type: 'page', page: 2, total: 4 });
    expect(last.fraction).toBe(0.75);
    expect(last.tocHref).toBe('page:2');
    viewer.destroy();
    expect(host.childElementCount).toBe(0);
  });

  it('reaches fraction 1.0 on the last page so the server marks the issue done', async () => {
    const { viewer } = await openViewer();
    viewer.next();
    viewer.next();
    viewer.next();
    expect(locations.at(-1)!.fraction).toBe(1);
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 3, total: 4 });
    viewer.destroy();
  });

  it('pairs pages in double-page LTR and swaps click/swipe direction in RTL', async () => {
    const { viewer } = await openViewer(makeManifest(), { columns: 2, comicDirection: 'ltr' });
    let spread = host.querySelectorAll('.comic-viewer__page');
    expect(Array.from(spread).map((img) => img.getAttribute('data-page'))).toEqual(['0', '1']);

    viewer.setPreferences({ ...DEFAULT_READER_PREFS, columns: 2, comicDirection: 'rtl' });
    spread = host.querySelectorAll('.comic-viewer__page');
    // В RTL развороте первая по порядку чтения страница справа (второй в DOM).
    expect(Array.from(spread).map((img) => img.getAttribute('data-page'))).toEqual(['1', '0']);

    viewer.goLeft();
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 2, total: 4 });
    viewer.goRight();
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 0, total: 4 });
    viewer.destroy();
  });

  it('ignores non-page locators in restore and text annotation helpers', async () => {
    const { viewer } = await openViewer();
    expect(viewer.textAnnotations?.sectionIndexOf({ type: 'cfi', cfi: '/6/2' })).toBeNull();
    expect(viewer.textAnnotations?.sectionIndexOf({ type: 'page', page: 1, total: 4 })).toBe(1);
    await expect(viewer.textAnnotations?.fractionOf({ type: 'page', page: 3, total: 4 })).resolves.toBe(1);
    viewer.destroy();
  });
});
