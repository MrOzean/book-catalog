import { ComicsPrefs } from './comics-prefs';

/** Тестовое окружение без localStorage — ставим минимальный стаб. */
function stubLocalStorage(): void {
  const store = new Map<string, string>();
  const storage = {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => void store.set(key, String(value)),
    removeItem: (key: string) => void store.delete(key),
    clear: () => store.clear(),
    key: (index: number) => [...store.keys()][index] ?? null,
    length: 0
  } as Storage;
  vi.stubGlobal('localStorage', storage);
}

describe('ComicsPrefs', () => {
  beforeEach(() => {
    stubLocalStorage();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('defaults to medium and hideRead quick filters, pager and grid layout', () => {
    const prefs = new ComicsPrefs();

    expect(prefs.quickFilters()).toEqual(['medium', 'hideRead']);
    expect(prefs.infiniteScroll()).toBe(false);
    expect(prefs.compactPanel()).toBe(false);
    expect(prefs.cardLayout()).toBe('grid');
  });

  it('persists quick filter toggles in canonical order', () => {
    const prefs = new ComicsPrefs();

    prefs.toggleQuickFilter('year', true);
    prefs.toggleQuickFilter('library', true);
    expect(prefs.quickFilters()).toEqual(['library', 'medium', 'year', 'hideRead']);
    expect(new ComicsPrefs().quickFilters()).toEqual(['library', 'medium', 'year', 'hideRead']);

    prefs.toggleQuickFilter('medium', false);
    expect(prefs.quickFilters()).toEqual(['library', 'year', 'hideRead']);
  });

  it('falls back to defaults on corrupted storage', () => {
    localStorage.setItem('bookcatalog.comics.quickFilters', '{oops');
    localStorage.setItem('bookcatalog.comics.infiniteScroll', 'maybe');
    localStorage.setItem('bookcatalog.comics.cardLayout', 'tiles');

    const prefs = new ComicsPrefs();

    expect(prefs.quickFilters()).toEqual(['medium', 'hideRead']);
    expect(prefs.infiniteScroll()).toBe(false);
    expect(prefs.cardLayout()).toBe('grid');
  });

  it('persists infinite scroll, compact panel and card layout choices', () => {
    const prefs = new ComicsPrefs();
    prefs.setInfiniteScroll(true);
    prefs.setCompactPanel(true);
    prefs.setCardLayout('compact');

    const reloaded = new ComicsPrefs();
    expect(reloaded.infiniteScroll()).toBe(true);
    expect(reloaded.compactPanel()).toBe(true);
    expect(reloaded.cardLayout()).toBe('compact');

    reloaded.setCardLayout('list');
    expect(new ComicsPrefs().cardLayout()).toBe('list');
  });
});
