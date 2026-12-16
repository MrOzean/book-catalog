import { ActivatedRoute, ParamMap, Router, convertToParamMap } from '@angular/router';
import { BehaviorSubject } from 'rxjs';

import { ViewStateService, ViewStateSnapshot } from './view-state.service';
import { ScrollViewStateLocator, ViewStateLocator } from './view-state-locator';

interface TestQuery {
  q: string;
  page: number;
}

function parseTestQuery(params: ParamMap): TestQuery {
  const page = Number(params.get('page'));
  return {
    q: params.get('q') ?? '',
    page: Number.isInteger(page) && page > 0 ? page : 1
  };
}

function testQueryToParams(query: TestQuery): Record<string, string> {
  const params: Record<string, string> = {};
  if (query.q) {
    params['q'] = query.q;
  }
  if (query.page > 1) {
    params['page'] = String(query.page);
  }
  return params;
}

describe('ViewStateLocator', () => {
  let snapshots: Map<string, ViewStateSnapshot>;
  let menuRestore: Set<string>;
  let params$: BehaviorSubject<ParamMap>;
  let viewState: {
    enabled: boolean;
    enabledFor: (area: string) => boolean;
    load: <T>(key: string) => T | null;
    save: ReturnType<typeof vi.fn>;
    savedQuery: (key: string) => Record<string, string | string[]> | null;
    scrollPosition: ReturnType<typeof vi.fn>;
    restoreScroll: ReturnType<typeof vi.fn>;
    isScrollRestoring: (key: string) => boolean;
    consumeMenuRestore: (key: string) => boolean;
    clearMenuRestore: (key: string) => void;
  };
  let route: ActivatedRoute;
  let router: { navigate: ReturnType<typeof vi.fn> };

  function setup(initial: Record<string, string> = {}, saved?: ViewStateSnapshot, enabled = true): void {
    snapshots = new Map();
    if (saved) {
      snapshots.set('catalog', saved);
    }
    menuRestore = new Set();
    params$ = new BehaviorSubject(convertToParamMap(initial));
    viewState = {
      enabled,
      enabledFor: () => enabled,
      load: <T>(key: string) =>
        (!enabled ? null : ((snapshots.get(key) as T | undefined) ?? null)),
      save: vi.fn((key: string, snapshot: ViewStateSnapshot) => {
        snapshots.set(key, snapshot);
      }),
      savedQuery: (key: string) => snapshots.get(key)?.query ?? null,
      scrollPosition: vi.fn(() => 0),
      restoreScroll: vi.fn(() => Promise.resolve(true)),
      isScrollRestoring: () => false,
      consumeMenuRestore: (key: string) => {
        if (!menuRestore.has(key)) {
          return false;
        }
        menuRestore.delete(key);
        return true;
      },
      clearMenuRestore: (key: string) => menuRestore.delete(key)
    };
    route = {
      snapshot: { queryParamMap: convertToParamMap(initial) },
      queryParamMap: params$.asObservable()
    } as unknown as ActivatedRoute;
    router = { navigate: vi.fn(() => Promise.resolve(true)) };
  }

  function createLocator(initial: Record<string, string> = {}): ViewStateLocator<TestQuery> {
    return new ViewStateLocator<TestQuery>(
      viewState as unknown as ViewStateService,
      route,
      router as unknown as Router,
      {
        key: 'catalog',
        parse: parseTestQuery,
        toParams: testQueryToParams
      }
    );
  }

  it('restores a saved snapshot into an empty URL via replaceUrl', async () => {
    setup({}, { query: { q: 'лем', page: '2' }, scrollY: 120, infinitePages: 3 });
    const locator = createLocator();

    expect(locator.restoredQuery).toEqual({ q: 'лем', page: 2 });
    expect(locator.restoreKey).toBe(JSON.stringify({ q: 'лем', page: 2 }));
    expect(locator.extra('infinitePages')).toBe(3);
    expect(router.navigate).toHaveBeenCalledWith([], {
      relativeTo: route,
      queryParams: { q: 'лем', page: '2' },
      replaceUrl: true
    });

    const emitted: TestQuery[] = [];
    const subscription = locator.query$().subscribe((query) => emitted.push(query));
    // Стартовое пустое событие и эхо нашей replaceUrl-навигации отбрасываются.
    params$.next(convertToParamMap({ q: 'лем', page: '2' }));
    await Promise.resolve();
    expect(emitted).toEqual([]);

    params$.next(convertToParamMap({ q: 'other' }));
    expect(emitted).toEqual([{ q: 'other', page: 1 }]);
    subscription.unsubscribe();

    locator.finishScrollRestore();
    expect(viewState.restoreScroll).toHaveBeenCalledWith(
      120,
      expect.objectContaining({ key: 'catalog', signal: expect.any(AbortSignal) })
    );
  });

  it('lets explicit URL params win over a saved snapshot', () => {
    setup({ q: 'url' }, { query: { q: 'saved' }, scrollY: 100, infinitePages: 2 });
    const locator = createLocator();

    expect(locator.restoredQuery).toBeNull();
    expect(locator.restoreKey).toBe('');
    expect(locator.extra('infinitePages')).toBeUndefined();
    expect(router.navigate).not.toHaveBeenCalled();

    const emitted: TestQuery[] = [];
    locator.query$().subscribe((query) => emitted.push(query));
    expect(emitted).toEqual([{ q: 'url', page: 1 }]);

    locator.finishScrollRestore();
    expect(viewState.restoreScroll).not.toHaveBeenCalled();
  });

  it('restores scroll when URL matches the saved snapshot', () => {
    setup({ q: 'лем', page: '2' }, { query: { q: 'лем', page: '2' }, scrollY: 300 });
    const locator = createLocator();

    expect(locator.restoredQuery).toBeNull();
    expect(locator.restoreKey).not.toBe('');
    expect(router.navigate).not.toHaveBeenCalled();

    locator.finishScrollRestore();
    expect(viewState.restoreScroll).toHaveBeenCalledWith(
      300,
      expect.objectContaining({ key: 'catalog', signal: expect.any(AbortSignal) })
    );
  });

  it('returns the snapshot after a menu click in always mode', () => {
    setup({ q: 'лем' }, { query: { q: 'лем' }, scrollY: 50 });
    const locator = createLocator();
    const emitted: TestQuery[] = [];
    locator.query$().subscribe((query) => emitted.push(query));
    expect(emitted).toEqual([{ q: 'лем', page: 1 }]);

    menuRestore.add('catalog');
    params$.next(convertToParamMap({}));

    expect(router.navigate).toHaveBeenCalledWith([], {
      relativeTo: route,
      queryParams: { q: 'лем' },
      replaceUrl: true
    });
    expect(emitted).toEqual([{ q: 'лем', page: 1 }]);

    // Сброс фильтров в самой странице (без меню) должен дойти до подписчика.
    params$.next(convertToParamMap({ q: 'лем' }));
    params$.next(convertToParamMap({}));
    expect(emitted).toEqual([{ q: 'лем', page: 1 }, { q: '', page: 1 }]);
  });

  it('resets to default params on empty URL without a menu intent (menu/none)', () => {
    setup({ q: 'лем' }, { query: { q: 'лем' }, scrollY: 50 });
    const locator = createLocator();
    const emitted: TestQuery[] = [];
    locator.query$().subscribe((query) => emitted.push(query));

    params$.next(convertToParamMap({}));
    expect(router.navigate).not.toHaveBeenCalled();
    expect(emitted).toEqual([{ q: 'лем', page: 1 }, { q: '', page: 1 }]);
  });

  it('does nothing in none mode', () => {
    setup({}, { query: { q: 'лем' }, scrollY: 100 }, false);
    const locator = createLocator();

    expect(locator.enabled).toBe(false);
    expect(locator.restoredQuery).toBeNull();
    expect(router.navigate).not.toHaveBeenCalled();

    const emitted: TestQuery[] = [];
    locator.query$().subscribe((query) => emitted.push(query));
    expect(emitted).toEqual([{ q: '', page: 1 }]);

    locator.save({ q: 'лем', page: 1 });
    expect(viewState.save).not.toHaveBeenCalled();
  });

  it('keeps the target scroll until restore finishes, then uses the live position', async () => {
    setup({ q: 'лем' }, { query: { q: 'лем' }, queryKey: JSON.stringify({ q: 'лем', page: 1 }), scrollY: 120 });
    let settleRestore: (value: boolean) => void = () => undefined;
    viewState.restoreScroll.mockImplementationOnce(
      () => new Promise<boolean>((resolve) => { settleRestore = resolve; })
    );
    const locator = createLocator();
    viewState.scrollPosition.mockReturnValue(480);

    const beforeReady = locator.snapshot({ q: 'лем', page: 1 }, (existing) => ({
      infinitePages: existing?.['infinitePages']
    }));
    expect(beforeReady).toMatchObject({
      query: { q: 'лем' },
      queryKey: JSON.stringify({ q: 'лем', page: 1 }),
      scrollY: 120
    });

    locator.markReady();
    locator.finishScrollRestore();
    expect(locator.restoring).toBe(true);
    // До применения scrollTo снимок не должен подменять позицию нулём.
    expect(locator.snapshot({ q: 'лем', page: 1 }, { infinitePages: 2 }).scrollY).toBe(120);
    // Повторный вызов во время восстановления не запускает второе восстановление.
    locator.finishScrollRestore();
    expect(viewState.restoreScroll).toHaveBeenCalledTimes(1);

    settleRestore(true);
    await Promise.resolve();
    await Promise.resolve();
    expect(locator.restoring).toBe(false);
    const ready = locator.snapshot({ q: 'лем', page: 1 }, { infinitePages: 2 });
    expect(ready).toMatchObject({
      query: { q: 'лем' },
      queryKey: JSON.stringify({ q: 'лем', page: 1 }),
      scrollY: 480,
      infinitePages: 2
    });
  });

  it('cancels an in-flight scroll restore when the snapshot is outdated', async () => {
    setup({ q: 'лем' }, { query: { q: 'лем' }, scrollY: 120 });
    let settleRestore: (value: boolean) => void = () => undefined;
    viewState.restoreScroll.mockImplementationOnce(
      () => new Promise<boolean>((resolve) => { settleRestore = resolve; })
    );
    const locator = createLocator();
    viewState.scrollPosition.mockReturnValue(300);
    locator.markReady();
    locator.finishScrollRestore();
    const signal = viewState.restoreScroll.mock.calls[0][1].signal as AbortSignal;

    locator.cancelScrollRestore();
    expect(signal.aborted).toBe(true);
    expect(locator.restoring).toBe(false);
    expect(locator.snapshot({ q: 'лем', page: 1 }).scrollY).toBe(300);

    settleRestore(true);
    await Promise.resolve();
    await Promise.resolve();
    expect(locator.snapshot({ q: 'лем', page: 1 }).scrollY).toBe(300);
  });

  it('ScrollViewStateLocator tracks scroll and restores it once', () => {
    setup({}, { scrollY: 777 });
    const trackScroll = vi.fn(() => () => undefined);
    (viewState as unknown as { trackScroll: typeof trackScroll }).trackScroll = trackScroll;
    const locator = new ScrollViewStateLocator(viewState as unknown as ViewStateService, 'catalog');

    const cleanup = locator.track();
    expect(trackScroll).toHaveBeenCalledWith('catalog', expect.any(Function));
    cleanup();

    locator.finishScrollRestore();
    locator.finishScrollRestore();
    expect(viewState.restoreScroll).toHaveBeenCalledTimes(1);
    expect(viewState.restoreScroll).toHaveBeenCalledWith(
      777,
      expect.objectContaining({ key: 'catalog' })
    );
  });
});
