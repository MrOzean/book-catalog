import { isDarkBackground } from '@app/services/theme.service';
import { customFontNameOf } from './reader-prefs';
import type {
  ReaderBuiltinFont,
  ReaderCustomFont,
  ReaderPrefs,
  ReaderTheme
} from './reader-prefs';

export interface ReaderThemePalette {
  background: string;
  color: string;
  link: string;
}

/**
 * Палитры встроенных тем читалки. Это данные для CSS документа книги и
 * chrome-переменных оболочки, поэтому не зависят от конкретного viewer'а.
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

/** Палитра текущей темы; для custom — цвета пользователя, ссылки в цвет текста. */
export function themePalette(prefs: ReaderPrefs): ReaderThemePalette {
  if (prefs.theme === 'custom') {
    return { background: prefs.custom.background, color: prefs.custom.color, link: prefs.custom.color };
  }
  return READER_THEME_PALETTES[prefs.theme];
}

/**
 * CSS-переменные палитры читалки для CDK-оверлеев (дроверы и их выпадающие списки),
 * которые монтируются в <body> вне DOM читалки. ReaderPage ставит их на <html>,
 * а класс .reader-palette-surface в styles.scss переносит в токены --color-* и --ant-*.
 */
export function readerOverlayVars(prefs: ReaderPrefs): Record<string, string> {
  const palette = themePalette(prefs);
  const bg = palette.background;
  const text = palette.color;
  const scheme = prefs.theme === 'dark' || (prefs.theme === 'custom' && isDarkBackground(bg)) ? 'dark' : 'light';
  return {
    '--reader-palette-scheme': scheme,
    '--reader-palette-bg': bg,
    '--reader-palette-field': `color-mix(in srgb, ${text} 4%, ${bg})`,
    '--reader-palette-code': `color-mix(in srgb, ${text} 9%, ${bg})`,
    '--reader-palette-text': text,
    '--reader-palette-muted': `color-mix(in srgb, ${text} 62%, ${bg})`,
    '--reader-palette-border': `color-mix(in srgb, ${text} 22%, ${bg})`,
    '--reader-palette-accent': palette.link
  };
}
