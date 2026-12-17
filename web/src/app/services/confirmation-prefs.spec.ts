import { TestBed } from '@angular/core/testing';

import {
  ConfirmationMode,
  ConfirmationPrefs,
  resolveConfirmationPresentation,
} from './confirmation-prefs';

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

describe('ConfirmationPrefs', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', stubStorage());
    TestBed.resetTestingModule();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('defaults to auto and persists the chosen mode', () => {
    const prefs = TestBed.inject(ConfirmationPrefs);
    expect(prefs.mode()).toBe('auto');

    prefs.setMode('modal');
    expect(prefs.mode()).toBe('modal');
    expect(localStorage.getItem('bookcatalog.confirm.mode')).toBe('modal');

    prefs.setMode('popup');
    expect(prefs.mode()).toBe('popup');
  });

  it('ignores an unknown stored value', () => {
    localStorage.setItem('bookcatalog.confirm.mode', 'nonsense');
    const prefs = TestBed.inject(ConfirmationPrefs);
    expect(prefs.mode()).toBe('auto');
  });

  it('auto resolves to popup on mouse devices and modal on touch devices', () => {
    expect(resolveConfirmationPresentation('auto', false)).toBe('popup');
    expect(resolveConfirmationPresentation('auto', true)).toBe('modal');
    expect(resolveConfirmationPresentation('popup', true)).toBe('popup');
    expect(resolveConfirmationPresentation('modal', false)).toBe('modal');
    expect(resolveConfirmationPresentation('popup' as ConfirmationMode, false)).toBe('popup');
  });
});
