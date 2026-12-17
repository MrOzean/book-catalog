import { CatalogPrefs } from './catalog-prefs';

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

describe('CatalogPrefs', () => {
  beforeEach(() => {
    stubLocalStorage();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('defaults to language and availability quick filters and pager mode', () => {
    const prefs = new CatalogPrefs();

    expect(prefs.quickFilters()).toEqual(['language', 'availability']);
    expect(prefs.infiniteScroll()).toBe(false);
  });

  it('persists quick filter toggles in canonical order', () => {
    const prefs = new CatalogPrefs();

    prefs.toggleQuickFilter('genre', true);
    prefs.toggleQuickFilter('author', true);
    expect(prefs.quickFilters()).toEqual(['availability', 'language', 'author', 'genre']);

    // Новый экземпляр читает сохранённый набор.
    expect(new CatalogPrefs().quickFilters()).toEqual(['availability', 'language', 'author', 'genre']);

    prefs.toggleQuickFilter('genre', false);
    expect(prefs.quickFilters()).toEqual(['availability', 'language', 'author']);
  });

  it('falls back to defaults on corrupted storage', () => {
    localStorage.setItem('bookcatalog.catalog.quickFilters', '{oops');
    localStorage.setItem('bookcatalog.catalog.infiniteScroll', 'maybe');

    const prefs = new CatalogPrefs();

    expect(prefs.quickFilters()).toEqual(['language', 'availability']);
    expect(prefs.infiniteScroll()).toBe(false);
  });

  it('persists infinite scroll mode', () => {
    const prefs = new CatalogPrefs();
    prefs.setInfiniteScroll(true);

    expect(prefs.infiniteScroll()).toBe(true);
    expect(new CatalogPrefs().infiniteScroll()).toBe(true);
  });

  it('defaults compact panel by device form factor', () => {
    // Тестовый UA — десктопный (без touch): компактный режим выключен.
    expect(new CatalogPrefs().compactPanel()).toBe(false);
  });

  it('persists compact panel choice over the device default', () => {
    const prefs = new CatalogPrefs();
    prefs.setCompactPanel(true);

    expect(prefs.compactPanel()).toBe(true);
    expect(new CatalogPrefs().compactPanel()).toBe(true);

    prefs.setCompactPanel(false);
    expect(new CatalogPrefs().compactPanel()).toBe(false);
  });

  it('defaults to grid view and persists the list view choice', () => {
    const prefs = new CatalogPrefs();
    expect(prefs.listView()).toBe(false);

    prefs.setListView(true);
    expect(prefs.listView()).toBe(true);
    expect(new CatalogPrefs().listView()).toBe(true);

    prefs.setListView(false);
    expect(new CatalogPrefs().listView()).toBe(false);
  });
});
