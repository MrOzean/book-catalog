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

  it('restores a fraction locator when exact page is unknown (KOSync bridge)', async () => {
    const { viewer } = await openViewer();
    viewer.goToLocator({ type: 'fraction', fraction: 0.75 });
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 3, total: 4 });

    await viewer.init({ type: 'fraction', fraction: 0.5, source: 'kosync' });
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 2, total: 4 });
    viewer.destroy();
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
    // Постраничный layout-фрейм не должен попадать в DOM ленты.
    expect(host.querySelector('.comic-viewer__spread-frame')).toBeNull();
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
    // zoomBy коалесцируется в rAF-кadр.
    await new Promise<void>((resolve) => {
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => resolve());
      } else {
        setTimeout(resolve, 20);
      }
    });
    expect(zooms.at(-1)).toBeCloseTo(1.25);
    expect(spread.style.transform).toContain('scale(1.25)');
    expect(host.querySelector('.comic-viewer--zoomed')).not.toBeNull();

    viewer.next();
    expect(zooms.at(-1)).toBe(1);
    expect(spread.style.transform).toBe('');
    viewer.destroy();
  });

  it('keeps touch swipes available in paginated mode and honors the swipe setting', async () => {
    const { viewer } = await openViewer(makeManifest(), withComic({ flow: 'paginated', columns: 1 }));
    const root = host.querySelector<HTMLElement>('.comic-viewer')!;
    const viewport = host.querySelector<HTMLElement>('.comic-viewer__viewport')!;
    // На 1× горизонталь не нужна нативному скроллу: жест должен доходить
    // до pointerup ComicGestureController, а не отменяться браузером.
    expect(viewport.style.touchAction).toBe('pan-y');

    const swipe = (fromX: number, toX: number) => {
      for (const [type, x] of [['pointerdown', fromX], ['pointermove', toX], ['pointerup', toX]] as const) {
        const event = new MouseEvent(type, { bubbles: true, cancelable: true, clientX: x, clientY: 300 });
        Object.defineProperties(event, {
          pointerType: { value: 'touch' },
          isPrimary: { value: true },
          pointerId: { value: 1 }
        });
        root.dispatchEvent(event);
      }
    };

    swipe(300, 100);
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 1, total: 4 });

    viewer.setPreferences({ ...DEFAULT_READER_PREFS, ...withComic({ flow: 'paginated', columns: 1 }), swipeTurn: false });
    swipe(300, 100);
    expect(locations.at(-1)!.locator).toEqual({ type: 'page', page: 1, total: 4 });
    viewer.destroy();
  });

  it('sizes the paginated scroll frame as base times zoom', async () => {
    const { viewer } = await openViewer(makeManifest(), withComic({ fit: 'width' }));
    const viewport = host.querySelector<HTMLElement>('.comic-viewer__viewport')!;
    const frame = host.querySelector<HTMLElement>('.comic-viewer__spread-frame')!;
    const spread = host.querySelector<HTMLElement>('.comic-viewer__spread')!;
    const img = spread.querySelector<HTMLImageElement>('.comic-viewer__page')!;
    Object.defineProperties(viewport, {
      clientWidth: { value: 360 },
      clientHeight: { value: 640 }
    });
    // Эмулируем высокую страницу 2:1 в реальном layout.
    Object.defineProperty(spread, 'offsetHeight', {
      get: () => (Number.parseFloat(spread.style.width) || 360) * 2
    });
    await vi.waitFor(() => expect(typeof img.onload).toBe('function'));
    img.onload!(new Event('load'));
    expect(frame.style.width).toBe('360px');
    expect(frame.style.height).toBe('720px');

    viewer.zoom.zoomOut();
    await new Promise<void>((resolve) => {
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => resolve());
      } else {
        setTimeout(resolve, 20);
      }
    });
    // Скролл-область уменьшается вместе со страницей: margin:auto может её центрировать.
    expect(frame.style.width).toBe('288px');
    expect(frame.style.height).toBe('576px');
    expect(spread.style.width).toBe('360px');
    expect(spread.style.transform).toContain('scale(0.8)');
    viewer.destroy();
  });

  it('remeasures fit height after the full header changes the stage height', async () => {
    const { viewer } = await openViewer(makeManifest(), withComic({ fit: 'height', header: 'compact' }));
    const viewport = host.querySelector<HTMLElement>('.comic-viewer__viewport')!;
    const frame = host.querySelector<HTMLElement>('.comic-viewer__spread-frame')!;
    const img = host.querySelector<HTMLImageElement>('.comic-viewer__page')!;
    let stageHeight = 700;
    Object.defineProperties(viewport, {
      clientWidth: { value: 500 },
      clientHeight: { get: () => stageHeight }
    });
    await vi.waitFor(() => expect(typeof img.onload).toBe('function'));
    img.onload!(new Event('load'));
    expect(frame.style.height).toBe('700px');

    viewer.setPreferences({ ...DEFAULT_READER_PREFS, ...withComic({ fit: 'height', header: 'full' }) });
    // Angular применил полную шапку: stage стал ниже на 40px до кадра перемера.
    stageHeight = 660;
    await new Promise<void>((resolve) => {
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => resolve());
      } else {
        setTimeout(resolve, 20);
      }
    });
    expect(frame.style.height).toBe('660px');
    viewer.destroy();
  });

  it('keeps zoom across page turns when keepZoomOnTurn is enabled', async () => {
    const { viewer, zooms } = await openViewer(makeManifest(), withComic({ keepZoomOnTurn: true }));
    viewer.zoom.zoomIn();
    await new Promise<void>((resolve) => {
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => resolve());
      } else {
        setTimeout(resolve, 20);
      }
    });
    expect(zooms.at(-1)).toBeCloseTo(1.25);

    viewer.next();
    // Разворот пересоздан, зум сохранился и применён заново.
    expect(zooms.at(-1)).toBeCloseTo(1.25);
    const spread = host.querySelector<HTMLElement>('.comic-viewer__spread')!;
    expect(spread.style.transform).toContain('scale(1.25)');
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

  it('anchors the webtoon scroll while page heights settle after load', async () => {
    const { viewer } = await openViewer(makeManifest(), withComic({ flow: 'scrolled' }));
    const scroller = host.querySelector<HTMLElement>('.comic-viewer__scroller')!;
    const wrappers = Array.from(host.querySelectorAll<HTMLElement>('.comic-viewer__scrolled-page'));
    const imgs = wrappers.map((w) => w.querySelector('img')!);

    // Жестов зума не было, но applyZoom при рендере открыл 250-мс окно
    // подавления якоря — выжидаем его, как в реальности выжидает пользователь.
    await new Promise((resolve) => setTimeout(resolve, 300));

    // jsdom без layout: эмулируем его сами. Скроллер 600px, обёртки изначально
    // «схлопнуты» до 48px (как у локального CBZ без манифеста до загрузки).
    let scrollTopValue = 0;
    Object.defineProperty(scroller, 'scrollTop', {
      get: () => scrollTopValue,
      set: (value: number) => {
        scrollTopValue = value;
      }
    });
    Object.defineProperty(scroller, 'scrollTo', {
      value: (options: ScrollToOptions) => {
        scrollTopValue = options.top ?? scrollTopValue;
      }
    });
    scroller.getBoundingClientRect = () => new DOMRect(0, 0, 800, 600);
    const heights = wrappers.map(() => 48);
    const applyLayout = (): void => {
      let top = 0;
      wrappers.forEach((wrapper, index) => {
        const height = heights[index];
        const wrapperTop = top;
        wrapper.getBoundingClientRect = () => new DOMRect(0, wrapperTop - scrollTopValue, 800, height);
        top += height + 4;
      });
    };
    applyLayout();

    // Читатель на странице 3 (top = 2 * (48 + 4) = 104).
    scrollTopValue = 104;
    scroller.dispatchEvent(new Event('scroll'));

    // Картинки догрузились — высоты «вспыхнули» до реальных.
    heights.fill(1000);
    applyLayout();
    await vi.waitFor(() => expect(imgs.every((img) => typeof img.onload === 'function')).toBe(true));
    imgs.forEach((img) => img.onload!(new Event('load')));

    // Скролл остался у страницы 3: её новый top = 2 * 1004 = 2008.
    expect(scrollTopValue).toBe(2008);
    viewer.destroy();
  });

  it('keeps the current page when toggling zoom-pan in webtoon', async () => {
    const { viewer } = await openViewer(makeManifest(), withComic({ flow: 'scrolled' }));
    const scroller = host.querySelector<HTMLElement>('.comic-viewer__scroller')!;
    const wrappers = Array.from(host.querySelectorAll<HTMLElement>('.comic-viewer__scrolled-page'));

    let scrollTopValue = 0;
    Object.defineProperty(scroller, 'scrollTop', {
      get: () => scrollTopValue,
      set: (value: number) => {
        scrollTopValue = value;
      }
    });
    Object.defineProperty(scroller, 'scrollTo', {
      value: (options: ScrollToOptions) => {
        scrollTopValue = options.top ?? scrollTopValue;
      }
    });
    scroller.getBoundingClientRect = () => new DOMRect(0, 0, 800, 600);
    wrappers.forEach((wrapper, index) => {
      wrapper.getBoundingClientRect = () => new DOMRect(0, index * 52 - scrollTopValue, 800, 48);
    });

    viewer.goToLocator({ type: 'page', page: 2, total: 4 });
    expect(scrollTopValue).toBe(104);

    // Выключение жестов зума раньше обнуляло скролл ленты (сброс на 1-ю страницу).
    viewer.setPreferences({
      ...DEFAULT_READER_PREFS,
      ...withComic({ flow: 'scrolled', zoomPanEnabled: false })
    });
    expect(scrollTopValue).toBe(104);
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
