import { bookStyles, READER_FONTS, READER_THEME_PALETTES, themePalette } from './book-styles';
import { DEFAULT_READER_PREFS } from './reader-prefs';

describe('themePalette', () => {
  it('returns built-in palettes and user colors for custom', () => {
    expect(themePalette({ ...DEFAULT_READER_PREFS, theme: 'sepia' })).toEqual(READER_THEME_PALETTES.sepia);
    const custom = themePalette({
      ...DEFAULT_READER_PREFS,
      theme: 'custom',
      custom: { background: '#101010', color: '#eeeeee', image: '', imageMode: 'tile' }
    });
    expect(custom).toEqual({ background: '#101010', color: '#eeeeee', link: '#eeeeee' });
  });
});

describe('bookStyles', () => {
  it('includes font size, line height, font family and theme colors', () => {
    const css = bookStyles({ ...DEFAULT_READER_PREFS, theme: 'sepia', font: 'sans', fontSize: 120, lineHeight: 1.8 });
    expect(css).toContain('font-size: 120% !important');
    expect(css).toContain('line-height: 1.8 !important');
    expect(css).toContain(READER_FONTS.sans);
    expect(css).toContain(READER_THEME_PALETTES.sepia.background);
    expect(css).toContain(READER_THEME_PALETTES.sepia.color);
    expect(css).toContain(READER_THEME_PALETTES.sepia.link);
  });

  it('sets dark color-scheme only for the dark theme', () => {
    expect(bookStyles({ ...DEFAULT_READER_PREFS, theme: 'dark' })).toContain('color-scheme: dark');
    expect(bookStyles({ ...DEFAULT_READER_PREFS, theme: 'light' })).toContain('color-scheme: light');
    expect(bookStyles({ ...DEFAULT_READER_PREFS, theme: 'sepia' })).toContain('color-scheme: light');
  });

  it('makes the book document transparent when a custom background image is set', () => {
    // Картинка рисуется на контейнере читалки (chromeVars), документ книги
    // обязан быть прозрачным, иначе она не видна.
    const withImage = bookStyles({
      ...DEFAULT_READER_PREFS,
      theme: 'custom',
      custom: { background: '#101010', color: '#eeeeee', image: 'https://x/bg.png', imageMode: 'tile' }
    });
    expect(withImage).toContain('background-color: transparent !important');
    expect(withImage).not.toContain('background-image');

    // Без картинки — обычный цвет фона темы.
    const withoutImage = bookStyles({
      ...DEFAULT_READER_PREFS,
      theme: 'custom',
      custom: { background: '#101010', color: '#eeeeee', image: '', imageMode: 'tile' }
    });
    expect(withoutImage).toContain('background-color: #101010 !important');

    // Встроенная тема игнорирует протухшую картинку custom-темы.
    const builtinWithStaleImage = bookStyles({
      ...DEFAULT_READER_PREFS,
      theme: 'dark',
      custom: { background: '#101010', color: '#eeeeee', image: 'https://x/bg.png', imageMode: 'tile' }
    });
    expect(builtinWithStaleImage).toContain('background-color: #15171c !important');
  });
});
