import { TestBed } from '@angular/core/testing';

import { AuthStore } from '@app/services/auth/auth-store';
import { UserSettingsService } from '@app/services/settings/user-settings.service';
import {
  DEFAULT_VIEW_STATE_MODE,
  ViewStateService
} from './view-state.service';

const USER_A = { id: 'user-a', login: 'reader', role: 'reader' as const };
const USER_B = { id: 'user-b', login: 'other', role: 'reader' as const };

function stubLocalStorage(): void {
  const store = new Map<string, string>();
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => void store.set(key, String(value)),
    removeItem: (key: string) => void store.delete(key),
    clear: () => store.clear(),
    key: (index: number) => [...store.keys()][index] ?? null,
    length: 0
  });
}

describe('ViewStateService', () => {
  let service: ViewStateService;
  let auth: AuthStore;
  let settings: { uiSetting: ReturnType<typeof vi.fn>; saveUiSetting: ReturnType<typeof vi.fn> };

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  beforeEach(() => {
    stubLocalStorage();
    settings = {
      uiSetting: vi.fn(async () => undefined),
      saveUiSetting: vi.fn(async () => undefined)
    };
    TestBed.configureTestingModule({
      providers: [{ provide: UserSettingsService, useValue: settings }]
    });
    service = TestBed.inject(ViewStateService);
    auth = TestBed.inject(AuthStore);
    auth.applyUser(USER_A);
    auth.state.set('authenticated');
  });

  it('defaults to always save for every area', () => {
    expect(service.modeFor('catalog')).toBe(DEFAULT_VIEW_STATE_MODE);
    expect(service.modeFor('reading')).toBe(DEFAULT_VIEW_STATE_MODE);
    expect(service.modeFor('facets')).toBe(DEFAULT_VIEW_STATE_MODE);
    expect(service.modeFor('admin')).toBe(DEFAULT_VIEW_STATE_MODE);
    expect(service.enabled()).toBe(true);
  });

  it('saves and restores snapshots per user', () => {
    service.save('catalog', { query: { q: 'лем' }, scrollY: 420 });
    expect(service.load('catalog')).toMatchObject({ query: { q: 'лем' }, scrollY: 420 });

    auth.applyUser(USER_B);
    expect(service.load('catalog')).toBeNull();

    auth.applyUser(USER_A);
    expect(service.load('catalog')).toMatchObject({ query: { q: 'лем' }, scrollY: 420 });
  });

  it('does not read or write snapshots of an area in none mode', () => {
    service.save('catalog', { query: { q: 'лем' } });
    service.save('reading', { query: { tab: 'history' } });
    service.setMode('catalog', 'none');

    expect(settings.saveUiSetting).toHaveBeenCalledWith(
      'viewState',
      expect.objectContaining({ catalog: 'none', reading: 'always' })
    );
    expect(service.load('catalog')).toBeNull();
    expect(service.load('reading')).not.toBeNull();
    service.save('catalog', { query: { q: 'other' } });
    expect(service.load('catalog')).toBeNull();
  });

  it('keeps modes independent for every area', () => {
    service.setMode('catalog', 'menu');
    service.setMode('comics', 'none');
    service.setMode('reading', 'none');
    service.setMode('facets', 'always');

    expect(service.modeFor('catalog')).toBe('menu');
    expect(service.modeFor('comics')).toBe('none');
    expect(service.modeFor('reading')).toBe('none');
    expect(service.modeFor('facets')).toBe('always');
    expect(service.modeFor('admin')).toBe('always');
  });

  it('resets only sections whose area is in menu mode on menu navigation', () => {
    service.setMode('catalog', 'menu');
    service.setMode('comics', 'menu');
    service.setMode('admin', 'menu');
    service.save('catalog', { query: { q: 'лем' }, scrollY: 100 });
    service.save('comics:series', { query: { medium: 'manga' }, scrollY: 50 });
    service.save('comics:issues', { query: { view: 'issues' }, scrollY: 20 });
    service.save('reading', { query: { tab: 'history' } });
    service.save('facets:authors', { query: { letter: 'А' } });
    service.save('admin.jobs', { query: { status: 'failed' } });

    service.onMenuNavigate('/catalog');
    expect(service.load('catalog')).toBeNull();
    expect(service.load('comics:series')).not.toBeNull();
    expect(service.load('reading')).not.toBeNull();
    expect(service.load('facets:authors')).not.toBeNull();
    expect(service.load('admin.jobs')).not.toBeNull();

    service.onMenuNavigate('/comics');
    expect(service.load('comics:series')).toBeNull();
    expect(service.load('comics:issues')).not.toBeNull();

    service.onMenuNavigate('/comics/issues');
    expect(service.load('comics:issues')).toBeNull();
    expect(service.load('reading')).not.toBeNull();

    service.onMenuNavigate('/admin');
    expect(service.load('admin.jobs')).toBeNull();
    expect(service.load('reading')).not.toBeNull();

    service.onMenuNavigate('/catalog/authors');
    expect(service.load('facets:authors')).not.toBeNull();
  });

  it('keeps saved state on menu navigation in always mode', () => {
    service.save('catalog', { query: { q: 'лем' } });
    service.onMenuNavigate('/catalog');
    expect(service.load('catalog')).not.toBeNull();
    expect(service.consumeMenuRestore('catalog')).toBe(true);
    expect(service.consumeMenuRestore('catalog')).toBe(false);
  });

  it('exposes saved query params for return links and respects none mode', () => {
    service.save('catalog', { query: { q: 'лем', genre: ['sf'] }, scrollY: 10 });
    expect(service.savedQuery('catalog')).toEqual({ q: 'лем', genre: ['sf'] });
    expect(service.savedQuery('reading')).toBeNull();

    service.setMode('catalog', 'none');
    expect(service.savedQuery('catalog')).toBeNull();
  });

  it('does not record a menu restore intent in menu or none mode', () => {
    service.setMode('catalog', 'menu');
    service.onMenuNavigate('/catalog');
    expect(service.consumeMenuRestore('catalog')).toBe(false);

    service.setMode('catalog', 'none');
    service.onMenuNavigate('/catalog');
    expect(service.consumeMenuRestore('catalog')).toBe(false);
  });

  it('drops menu restore intent when cleared explicitly', () => {
    service.onMenuNavigate('/catalog');
    expect(service.consumeMenuRestore('catalog')).toBe(true);
    service.onMenuNavigate('/catalog');
    service.clearMenuRestore('catalog');
    expect(service.consumeMenuRestore('catalog')).toBe(false);
  });

  it('applies per-area modes from the user profile', async () => {
    settings.uiSetting.mockResolvedValueOnce({ catalog: 'menu', reading: 'none' });
    await service.syncFromUserSettings();
    expect(service.modeFor('catalog')).toBe('menu');
    expect(service.modeFor('reading')).toBe('none');
    expect(service.modeFor('facets')).toBe(DEFAULT_VIEW_STATE_MODE);
    expect(service.modeFor('admin')).toBe(DEFAULT_VIEW_STATE_MODE);
    expect(settings.uiSetting).toHaveBeenCalledWith('viewState');
  });

  it('supports the legacy single mode in the user profile for all areas', async () => {
    settings.uiSetting.mockResolvedValueOnce('menu');
    await service.syncFromUserSettings();
    expect(service.modeFor('catalog')).toBe('menu');
    expect(service.modeFor('reading')).toBe('menu');
    expect(service.modeFor('facets')).toBe('menu');
    expect(service.modeFor('admin')).toBe('menu');
  });

  it('persists mode changes into the user profile', () => {
    service.setMode('admin', 'menu');
    expect(service.modeFor('admin')).toBe('menu');
    expect(settings.saveUiSetting).toHaveBeenCalledWith(
      'viewState',
      expect.objectContaining({ admin: 'menu' })
    );
  });

  it('retries scroll restore until the rendered content is tall enough', async () => {
    let contentHeight = 800;
    let currentY = 0;
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => setTimeout(() => cb(0), 0));
    vi.stubGlobal('cancelAnimationFrame', (id: number) => clearTimeout(id));
    vi.spyOn(Element.prototype, 'scrollHeight', 'get').mockImplementation(() => contentHeight);
    vi.spyOn(window, 'innerHeight', 'get').mockReturnValue(800);
    vi.spyOn(window, 'scrollY', 'get').mockImplementation(() => currentY);
    vi.spyOn(window, 'scrollTo').mockImplementation(((_x: number, y: number) => {
      currentY = Math.min(y, Math.max(0, contentHeight - 800));
    }) as unknown as typeof window.scrollTo);

    const restoring = service.restoreScroll(1200, { key: 'catalog' });
    expect(service.isScrollRestoring('catalog')).toBe(true);
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(currentY).toBe(0);

    contentHeight = 3000;
    await expect(restoring).resolves.toBe(true);
    expect(currentY).toBe(1200);
    expect(service.isScrollRestoring('catalog')).toBe(false);
  });
});
