import { bookStyles, fontStack, READER_FONTS, READER_THEME_PALETTES, themePalette } from './book-styles';
import { DEFAULT_READER_PREFS, ReaderCustomFont } from '../../reader-prefs';

const CUSTOM_FONT: ReaderCustomFont = {
  id: 'abc123',
  name: 'Literata',
  fileName: 'Literata.woff2',
  format: 'woff2',
  data: 'data:font/woff2;base64,d09GMgABAAAA'
};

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

  it('sets base font weight and keeps bold accents stronger', () => {
    const normal = bookStyles({ ...DEFAULT_READER_PREFS, fontWeight: 400 });
    expect(normal).toContain('font-weight: 400 !important');
    expect(normal).toContain('b, strong {\n  font-weight: 700 !important');

    const bold = bookStyles({ ...DEFAULT_READER_PREFS, fontWeight: 700 });
    expect(bold).toContain('font-weight: 700 !important');
    expect(bold).toContain('b, strong {\n  font-weight: 900 !important');

    const light = bookStyles({ ...DEFAULT_READER_PREFS, fontWeight: 300 });
    expect(light).toContain('b, strong {\n  font-weight: 700 !important');
  });

  it('controls italics: auto leaves book styles alone, off/on force font-style', () => {
    expect(bookStyles({ ...DEFAULT_READER_PREFS, italic: 'auto' })).not.toContain('font-style');
    expect(bookStyles({ ...DEFAULT_READER_PREFS, italic: 'off' })).toContain(
      'body, body * {\n  font-style: normal !important'
    );
    expect(bookStyles({ ...DEFAULT_READER_PREFS, italic: 'on' })).toContain(
      'body, body * {\n  font-style: italic !important'
    );
  });

  it('injects @font-face only for the selected uploaded font', () => {
    const second: ReaderCustomFont = { ...CUSTOM_FONT, id: 'def456', name: 'PT Serif' };
    const css = bookStyles({
      ...DEFAULT_READER_PREFS,
      font: 'custom:def456',
      customFonts: [CUSTOM_FONT, second]
    });
    expect(css).toContain("font-family: 'PT Serif';");
    expect(css).toContain("src: url('data:font/woff2;base64,d09GMgABAAAA') format('woff2');");
    expect(css).toContain('font-weight: 100 900;');
    expect(css).not.toContain("font-family: 'Literata';");
    expect(css).toContain("font-family: 'PT Serif', Georgia, serif !important");
  });

  it('resolves custom font stacks without leaking CSS syntax', () => {
    expect(fontStack({ font: 'georgia', customFonts: [], systemFontName: '' })).toBe(READER_FONTS.georgia);
    expect(fontStack({ font: 'system', customFonts: [], systemFontName: 'Comic Sans MS' })).toContain(
      "'Comic Sans MS'"
    );
    // Битая ссылка на удалённый шрифт — фолбэк на serif.
    expect(fontStack({ font: 'custom:gone', customFonts: [], systemFontName: '' })).toBe(READER_FONTS.serif);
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
