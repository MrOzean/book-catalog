import { TestBed } from '@angular/core/testing';

import { ReadingPrefs } from './reading-prefs';

function stubStorage(): Storage {
  const store = new Map<string, string>();
  return {
    get length() {
      return store.size;
    },
    clear: () => store.clear(),
    getItem: (key) => store.get(key) ?? null,
    key: (index) => [...store.keys()][index] ?? null,
    removeItem: (key) => {
      store.delete(key);
    },
    setItem: (key, value) => {
      store.set(key, String(value));
    },
  };
}

describe('ReadingPrefs', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', stubStorage());
    TestBed.resetTestingModule();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('defaults smart list results to the compact list view and persists the grid choice', () => {
    const prefs = TestBed.inject(ReadingPrefs);
    expect(prefs.smartListsView()).toBe('list');

    prefs.setSmartListsView('grid');

    expect(prefs.smartListsView()).toBe('grid');
    expect(localStorage.getItem('bookcatalog.reading.smartListsView')).toBe('grid');

    TestBed.resetTestingModule();
    expect(TestBed.inject(ReadingPrefs).smartListsView()).toBe('grid');
  });
});
