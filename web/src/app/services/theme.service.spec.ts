import {
  CUSTOM_THEME_STORAGE_KEY,
  DEFAULT_CUSTOM_THEME,
  ThemeService,
  isDarkBackground,
  loadCustomTheme
} from './theme.service';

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

describe('ThemeService', () => {
  beforeEach(() => {
    stubLocalStorage();
    document.documentElement.removeAttribute('style');
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('defaults to the white theme and applies data attributes', () => {
    new ThemeService();

    expect(document.documentElement.dataset['theme']).toBe('white');
    expect(document.documentElement.dataset['themeScheme']).toBe('light');
    // Фон <html> инлайн — анти-вспышка до загрузки CSS.
    expect(document.documentElement.style.background).toContain('rgb(245, 243, 238)');
  });

  it('persists the selected theme and marks dark schemes', () => {
    const service = new ThemeService();
    service.set('black');

    expect(document.documentElement.dataset['theme']).toBe('black');
    expect(document.documentElement.dataset['themeScheme']).toBe('dark');
    expect(document.documentElement.style.background).toContain('rgb(0, 0, 0)');
    expect(new ThemeService().current()).toBe('black');
  });

  it('applies custom colors as inline tokens and derives the scheme from background', () => {
    const service = new ThemeService();
    service.set('custom');
    service.setCustom({ background: '#101010', surface: '#181818', text: '#e0e0e0', accent: '#d29a6b' });

    const style = document.documentElement.style;
    expect(style.getPropertyValue('--color-background')).toBe('#101010');
    expect(style.getPropertyValue('--color-field')).toBe('#181818');
    expect(style.getPropertyValue('--color-muted')).toContain('color-mix');
    expect(document.documentElement.dataset['themeScheme']).toBe('dark');

    // Уход на встроенную тему снимает инлайн-токены.
    service.set('white');
    expect(style.getPropertyValue('--color-background')).toBe('');
    expect(document.documentElement.dataset['themeScheme']).toBe('light');
  });

  it('falls back to defaults on corrupted storage', () => {
    localStorage.setItem('bookcatalog.theme', 'neon');
    localStorage.setItem(CUSTOM_THEME_STORAGE_KEY, '{oops');

    expect(new ThemeService().current()).toBe('white');
    expect(loadCustomTheme()).toEqual(DEFAULT_CUSTOM_THEME);
  });

  it('accepts partial custom colors and fills the rest with defaults', () => {
    localStorage.setItem(CUSTOM_THEME_STORAGE_KEY, JSON.stringify({ accent: '#ff0000', text: 'bad' }));

    const colors = loadCustomTheme();
    expect(colors.accent).toBe('#ff0000');
    expect(colors.text).toBe(DEFAULT_CUSTOM_THEME.text);
  });

  it('detects dark backgrounds by luminance', () => {
    expect(isDarkBackground('#000000')).toBe(true);
    expect(isDarkBackground('#15171c')).toBe(true);
    expect(isDarkBackground('#f5f3ee')).toBe(false);
    expect(isDarkBackground('not-a-color')).toBe(false);
  });
});
