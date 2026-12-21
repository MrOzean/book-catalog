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
    previousFileId: 'file-0',
    previousFileFormat: 'cbr',
    nextFileId: 'file-2',
    nextFileFormat: 'cb7',
    ...overrides
  };
}

function withComic(prefs: Partial<ReaderPrefs['comic']>): Partial<ReaderPrefs> {
  return { comic: { ...DEFAULT_READER_PREFS.comic, ...prefs } };
}

describe('ComicViewer', () => {
  let host: HTMLElement;
  let locations: ReaderLocation[];

  beforeEach(() => {
    host = document.createElement('div');
    host.getBoundingClientRect = () => new DOMRect(0, 0, 1000, 800);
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
    remote = true,
    loader?: (fileId: string, page: number) => Promise<Blob>
  ): Promise<{ viewer: ComicViewer; loadRemotePage: ReturnType<typeof vi.fn>; zooms: number[] }> {
    const loadRemotePage = vi.fn(loader ?? (async (_fileId: string, page: number) => new Blob([`img-${page}`])));
    const zooms: number[] = [];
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
    const manifestOut = await viewer.open(
      host,
      source,
      { onRelocate: (location) => locations.push(location), onZoomChange: (zoom) => zooms.push(zoom) },
      new AbortController().signal
    );
    viewer.setPreferences({ ...DEFAULT_READER_PREFS, ...prefs });
    await viewer.init(null);
    expect(manifestOut.previousIssueFileId).toBe(manifest.previousFileId);
    expect(manifestOut.previousIssueFormat).toBe(manifest.previousFileFormat);
    expect(manifestOut.nextIssueFileId).toBe(manifest.nextFileId);
    expect(manifestOut.nextIssueFormat).toBe(manifest.nextFileFormat);
    return { viewer, loadRemotePage, zooms };
  }

  it('exposes comic capabilities and restores the saved page locator', async () => {
    const { viewer } = await openViewer();
    expect(viewer.capabilities).toMatchObject({ comicLayout: true, typography: false, seek: true, zoom: true });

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

  it('pairs pages by spread direction independently from turn direction', async () => {
    const { viewer } = await openViewer(makeManifest(), withComic({ columns: 2, direction: 'ltr' }));
    let spread = host.querySelectorAll('.comic-viewer__page');
    expect(Array.from(spread).map((img) => img.getAttribute('data-page'))).toEqual(['0', '1']);

    // RTL-разворот кладёт первую страницу справа, но листание по умолчанию остаётся LTR.
    viewer.setPreferences({ ...DEFAULT_READER_PREFS, ...withComic({ columns: 2, direction: 'rtl' }) });
    spread = host.querySelectorAll('.comic-viewer__page');
    expect(Array.from(spread).map((img) => img.getAttribute('data-page'))).toEqual(['1', '0']);

    viewer.goRight();
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 2, total: 4 });
    viewer.goLeft();
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 0, total: 4 });

    // При turnDirection='rtl' клик слева/колесо вверх листают вперёд.
    viewer.setPreferences({ ...DEFAULT_READER_PREFS, ...withComic({ columns: 2, direction: 'rtl', turnDirection: 'rtl' }) });
    viewer.goLeft();
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 2, total: 4 });
    viewer.goRight();
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 0, total: 4 });
    viewer.destroy();
  });

  it('follows the manifest direction only when turnDirection is auto', async () => {
    const { viewer } = await openViewer(makeManifest({ readingDirection: 'rtl' }), withComic({ columns: 1, turnDirection: 'ltr' }));
    // LTR-листание на RTL-манге: вперёд — справа.
    viewer.goRight();
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 1, total: 4 });

    viewer.setPreferences({ ...DEFAULT_READER_PREFS, ...withComic({ columns: 1, turnDirection: 'auto' }) });
    // В режиме auto листание повторяет направление манифеста (RTL): вперёд — слева.
    viewer.goLeft();
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 2, total: 4 });
    viewer.goRight();
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 1, total: 4 });
    viewer.destroy();
  });

  it('keeps comic flow and custom fit width independent from book prefs', async () => {
    const { viewer } = await openViewer(
      makeManifest(),
      { flow: 'paginated', ...withComic({ flow: 'scrolled', fit: 'custom', fitWidth: 150 }) }
    );
    const root = host.querySelector<HTMLElement>('.comic-viewer')!;
    expect(root.dataset['flow']).toBe('scrolled');
    expect(root.dataset['fit']).toBe('custom');
    expect(root.style.getPropertyValue('--comic-fit-width')).toBe('150%');
    expect(host.querySelectorAll('.comic-viewer__scrolled-page')).toHaveLength(4);
    // Пропорции из манифеста задают aspect-ratio плейсхолдерам.
    expect(host.querySelector<HTMLElement>('.comic-viewer__scrolled-page')?.style.aspectRatio).toBe('800 / 1200');
    viewer.destroy();
  });

  it('applies zoom transforms and resets zoom on page turn', async () => {
    const { viewer, zooms } = await openViewer();
    const spread = host.querySelector<HTMLElement>('.comic-viewer__spread')!;
    const img = spread.querySelector<HTMLImageElement>('.comic-viewer__page')!;
    Object.defineProperties(img, { offsetLeft: { value: 300 }, offsetTop: { value: 100 }, offsetWidth: { value: 400 }, offsetHeight: { value: 600 } });

    viewer.zoom.zoomIn();
    expect(zooms.at(-1)).toBeCloseTo(1.25);
    expect(spread.style.transform).toContain('scale(1.25)');
    expect(host.querySelector('.comic-viewer--zoomed')).not.toBeNull();

    viewer.next();
    expect(zooms.at(-1)).toBe(1);
    expect(spread.style.transform).toBe('');
    viewer.destroy();
  });

  it('shows an error with retry when a page fails to load', async () => {
    let fail = true;
    const { viewer } = await openViewer(
      makeManifest(),
      {},
      true,
      async (_fileId, page) => {
        if (fail) {
          throw new Error('network down');
        }
        return new Blob([`img-${page}`]);
      }
    );
    await vi.waitFor(() => expect(host.querySelector('.comic-viewer__page-error')).not.toBeNull());

    fail = false;
    const retry = host.querySelector<HTMLButtonElement>('.comic-viewer__retry')!;
    retry.click();
    await vi.waitFor(() => expect(host.querySelector('.comic-viewer__page-error')).toBeNull());
    await vi.waitFor(() => expect(host.querySelector('.comic-viewer__page.is-loaded')).not.toBeNull());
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
