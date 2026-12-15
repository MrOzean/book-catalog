import type { ReaderFontWeight, ReaderPrefs } from '../../reader-prefs';
import { customFontFaceCss, fontStack, READER_FONTS, selectedCustomFont, themePalette } from '../../reader-theme';

export { customFontFaceCss, fontStack, READER_FONTS, READER_THEME_PALETTES, selectedCustomFont, themePalette } from '../../reader-theme';

/** Жирность акцентного текста (b/strong): выше базовой, но в пределах 700–900. */
function accentWeightOf(weight: ReaderFontWeight): number {
  return Math.min(900, Math.max(700, weight + 200));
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
