import type { ReaderFont, ReaderPrefs, ReaderTheme } from './reader-prefs';

export interface ReaderThemePalette {
  background: string;
  color: string;
  link: string;
}

/**
 * Палитры встроенных тем читалки. Это CSS документа книги (внутри iframe
 * движка), а не стили компонентов, поэтому дизайн-токены приложения здесь
 * не применимы. Фон темы также используется страницей читалки для области
 * вокруг книги.
 */
export const READER_THEME_PALETTES: Record<Exclude<ReaderTheme, 'custom'>, ReaderThemePalette> = {
  light: { background: '#ffffff', color: '#24292f', link: '#2f6fdd' },
  sepia: { background: '#f7eeda', color: '#4b3a26', link: '#8a5a2b' },
  dark: { background: '#15171c', color: '#c9cdd4', link: '#7aa2f7' }
};

/** Шрифтовые стеки начертаний (системные, без веб-шрифтов). */
export const READER_FONTS: Record<ReaderFont, string> = {
  serif: "Georgia, 'Times New Roman', Times, serif",
  sans: "system-ui, -apple-system, 'Segoe UI', Roboto, Arial, sans-serif",
  mono: "ui-monospace, 'Cascadia Mono', Consolas, 'Courier New', monospace"
};

/** Палитра текущей темы; для custom — цвета пользователя, ссылки в цвет текста. */
export function themePalette(prefs: ReaderPrefs): ReaderThemePalette {
  if (prefs.theme === 'custom') {
    return { background: prefs.custom.background, color: prefs.custom.color, link: prefs.custom.color };
  }
  return READER_THEME_PALETTES[prefs.theme];
}

/**
 * CSS, инжектируемый движком в документ книги (renderer.setStyles).
 * !important — чтобы перебивать авторские стили книги: paginator сам
 * форсирует свои layout-свойства (margin/height/columns) через
 * setStylesImportant, их здесь не трогаем.
 *
 * Фон вешается на html, body прозрачный — так работает фон-картинка
 * произвольной темы; paginator берёт фон из body, а при прозрачном — из html.
 *
 * Ограничение: цвет текста перебивается только на html/body — EPUB с
 * авторскими цветами на вложенных элементы в тёмной теме может читаться
 * плохо. Полное принуждение темы — отдельная задача после проверки
 * на реальных книгах.
 */
export function bookStyles(prefs: ReaderPrefs): string {
  const palette = themePalette(prefs);
  // Фон-картинка рисуется НЕ в документе книги, а на контейнере читалки
  // (chromeVars страницы) и на листе попапа сноски (footnoteVars): в
  // постраничном режиме iframe — лента шириной со всю книгу, и нарисованная
  // здесь текстура скроллится вместе со страницами («ползёт» при листании),
  // а cover растягивался бы на всю ленту. На контейнере картинка неподвижна
  // и честно мостится/растягивается на экран; документ книги (и попапа)
  // при этом обязан быть прозрачным, чтобы её было видно.
  const hasImage = prefs.theme === 'custom' && !!prefs.custom.image;
  return `
html {
  font-size: ${prefs.fontSize}% !important;
  color-scheme: ${prefs.theme === 'dark' ? 'dark' : 'light'};
  background-color: ${hasImage ? 'transparent' : palette.background} !important;
}
html, body {
  color: ${palette.color} !important;
}
body {
  background: transparent !important;
  font-family: ${READER_FONTS[prefs.font]} !important;
  line-height: ${prefs.lineHeight} !important;
}
a, a:visited {
  color: ${palette.link} !important;
}
`;
}
