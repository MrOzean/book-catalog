import { customFontNameOf } from './reader-prefs';
import type {
  ReaderBuiltinFont,
  ReaderCustomFont,
  ReaderFont,
  ReaderFontWeight,
  ReaderPrefs,
  ReaderTheme
} from './reader-prefs';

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

/** Шрифтовые стеки встроенных вариантов (системные, без веб-шрифтов). */
export const READER_FONTS: Record<ReaderBuiltinFont, string> = {
  serif: "Georgia, 'Times New Roman', Times, serif",
  sans: "system-ui, -apple-system, 'Segoe UI', Roboto, Arial, sans-serif",
  mono: "ui-monospace, 'Cascadia Mono', Consolas, 'Courier New', monospace",
  georgia: "Georgia, 'Times New Roman', serif",
  times: "'Times New Roman', Times, serif",
  arial: "Arial, Helvetica, sans-serif",
  verdana: "Verdana, Geneva, sans-serif",
  tahoma: "Tahoma, Verdana, sans-serif",
  trebuchet: "'Trebuchet MS', 'Segoe UI', sans-serif",
  courier: "'Courier New', Courier, monospace"
};

/** Загруженный шрифт, выбранный в настройках (null — встроенный или системный). */
export function selectedCustomFont(
  prefs: Pick<ReaderPrefs, 'font' | 'customFonts'>
): ReaderCustomFont | null {
  if (!prefs.font.startsWith('custom:')) {
    return null;
  }
  const id = prefs.font.slice('custom:'.length);
  return prefs.customFonts.find((font) => font.id === id) ?? null;
}

/** @font-face для загруженного шрифта: dataURL работает и в iframe книги, и в превью. */
export function customFontFaceCss(font: ReaderCustomFont): string {
  // Диапазон 100–900 и normal italic позволяют работать переменным шрифтам,
  // а статический файл браузер сам синтезирует в жирный/курсив.
  return `@font-face {
  font-family: '${customFontNameOf(font.name)}';
  src: url('${font.data}') format('${font.format}');
  font-weight: 100 900;
  font-style: normal italic;
  font-display: swap;
}`;
}

/** Итоговый CSS font-family с учётом загруженного или системного шрифта. */
export function fontStack(
  prefs: Pick<ReaderPrefs, 'font' | 'customFonts' | 'systemFontName'>
): string {
  if (prefs.font === 'system') {
    const name = customFontNameOf(prefs.systemFontName);
    return name ? `'${name}', Georgia, serif` : READER_FONTS.serif;
  }
  const custom = selectedCustomFont(prefs);
  if (custom) {
    return `'${customFontNameOf(custom.name)}', Georgia, serif`;
  }
  return READER_FONTS[prefs.font as ReaderBuiltinFont] ?? READER_FONTS.serif;
}

/** Жирность акцентного текста (b/strong): выше базовой, но в пределах 700–900. */
function accentWeightOf(weight: ReaderFontWeight): number {
  return Math.min(900, Math.max(700, weight + 200));
}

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
  // В документ секции (iframe) подключаем только выбранный загруженный шрифт:
  // остальные мегабайты dataURL не грузим, а сам dataURL не зависит от CORS.
  const customFont = selectedCustomFont(prefs);
  const fontFace = customFont ? `${customFontFaceCss(customFont)}\n` : '';
  const italicCss =
    prefs.italic === 'off'
      ? 'body, body * {\n  font-style: normal !important;\n}\n'
      : prefs.italic === 'on'
        ? 'body, body * {\n  font-style: italic !important;\n}\n'
        : '';
  return `${fontFace}html {
  font-size: ${prefs.fontSize}% !important;
  color-scheme: ${prefs.theme === 'dark' ? 'dark' : 'light'};
  background-color: ${hasImage ? 'transparent' : palette.background} !important;
}
html, body {
  color: ${palette.color} !important;
}
body {
  background: transparent !important;
  font-family: ${fontStack(prefs)} !important;
  font-weight: ${prefs.fontWeight} !important;
  line-height: ${prefs.lineHeight} !important;
}
b, strong {
  font-weight: ${accentWeightOf(prefs.fontWeight)} !important;
}
${italicCss}a, a:visited {
  color: ${palette.link} !important;
}
`;
}
