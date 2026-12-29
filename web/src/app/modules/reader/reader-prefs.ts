import { Injectable, effect, inject, signal } from '@angular/core';

import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService, DeviceFormFactor } from '@app/services/device/device.service';
import { createLocalCollection } from '@app/services/local-db';

/** Тема оформления книги (цвета — в book-styles.ts); custom — свои цвета/фон. */
export type ReaderTheme = 'light' | 'sepia' | 'dark' | 'custom';

/** Режим листания: постраничный (колонки) или непрерывная прокрутка. */
export type ReaderFlow = 'paginated' | 'scrolled';

/** Встроенные системные семейства шрифта книги (стеки — в book-styles.ts). */
export type ReaderBuiltinFont =
  | 'serif'
  | 'sans'
  | 'mono'
  | 'georgia'
  | 'times'
  | 'arial'
  | 'verdana'
  | 'tahoma'
  | 'trebuchet'
  | 'courier';

/** Шрифт книги: встроенный, системный по имени ('system') или загруженный ('custom:<id>'). */
export type ReaderFont = ReaderBuiltinFont | 'system' | `custom:${string}`;

export type ReaderCustomFontFormat = 'woff2' | 'woff' | 'truetype' | 'opentype';

/** Загруженный пользователем шрифт (хранится локально на устройстве в IndexedDB). */
export interface ReaderCustomFont {
  id: string;
  /** Имя семейства в CSS — редактируется пользователем. */
  name: string;
  /** Исходное имя файла. */
  fileName: string;
  format: ReaderCustomFontFormat;
  /** dataURL файла шрифта (base64). */
  data: string;
}

/** Базовая жирность текста книги (жирные фрагменты остаются акцентными). */
export type ReaderFontWeight = 300 | 400 | 500 | 600 | 700;

/** Курсив: как в книге, принудительно без курсива или курсивом весь текст. */
export type ReaderItalicMode = 'auto' | 'off' | 'on';

/** Вид шапки читалки: полная, компактная, скрытая (hot-зона сверху). */
export type ReaderHeaderMode = 'full' | 'compact' | 'hidden';

/** Вид панели прогресса: слайдер, тонкая полоса, выключена. */
export type ReaderFooterMode = 'full' | 'bar' | 'off';

/** Окраска панелей читалки: токены приложения, в цвет темы книги, прозрачные. */
export type ReaderChrome = 'app' | 'book' | 'transparent';

/** Открытие сносок: попап поверх текста или переход к месту сноски. */
export type ReaderFootnoteMode = 'popup' | 'navigate';

/** Попап аннотаций: плавающий у выделения или нижний лист (как сноска). */
export type ReaderAnnotationPopupMode = 'floating' | 'bottom';

/** Режим фон-картинки: мостить текстурой или растянуть на весь экран. */
export type ReaderImageMode = 'tile' | 'cover';

/** Порядок страниц в развороте или направление листания: из метаданных или принудительно. */
export type ComicReadingDirectionPref = 'auto' | 'ltr' | 'rtl';

/** Вписывание страниц комикса в область чтения. */
export type ComicFitMode = 'screen' | 'width' | 'height' | 'original' | 'custom';

/** Вписывание страницы PDF до множителя зума. */
export type PdfFitMode = 'screen' | 'width' | 'height' | 'original' | 'custom';

/** Настройки PDF-читалки: режим листания, fit, обрезка полей и цвета страниц. */
export interface ReaderPdfPrefs {
  /** Режим чтения: одна/две страницы (paginated) или непрерывная лента (scrolled). */
  flow: ReaderFlow;
  /** Страниц в постраничном развороте: 1 или 2 (для книжных разворотов). */
  columns: 1 | 2;
  /** Базовое вписывание страницы. */
  fit: PdfFitMode;
  /** Масштаб при fit='custom', % от PDF scale 1.0 (1 PDF pt = 1 CSS px). */
  customScale: number;
  /** Автообрезка белых полей по нарисованному содержимому страницы. */
  cropMargins: boolean;
  /** Инверсия цвета страниц (ночное чтение светлых сканов). */
  invert: boolean;
  /** Не сбрасывать зум при перелистывании страниц. */
  keepZoomOnTurn: boolean;
}

/** Настройки комиксов и манги, независимые от режима чтения текстовых книг. */
export interface ReaderComicPrefs {
  /** Режим чтения: постраничный разворот или непрерывная лента webtoon. */
  flow: ReaderFlow;
  /** Страниц в развороте: 1 или 2. */
  columns: 1 | 2;
  /** Порядок страниц в двухстраничном развороте (auto — из ComicInfo/профиля библиотеки). */
  direction: ComicReadingDirectionPref;
  /** Направление листания: ltr — вперёд справа/вниз, rtl — слева/вверх, auto — как порядок разворота. */
  turnDirection: ComicReadingDirectionPref;
  /** Жесты зума и перетаскивания страницы (pinch, Ctrl+wheel, двойной тап, drag). */
  zoomPanEnabled: boolean;
  /** Не сбрасывать зум при перелистывании (полезно для мелкого текста на телефоне). */
  keepZoomOnTurn: boolean;
  /** Вписывание страницы (экран, ширина, высота, оригинал, своя ширина). */
  fit: ComicFitMode;
  /** Ширина страницы в % от области чтения для fit='custom'. */
  fitWidth: number;
  /** Вид шапки в комиксной читалке. */
  header: ReaderHeaderMode;
  /** Вид панели прогресса в комиксной читалке. */
  footer: ReaderFooterMode;
}

/** Произвольная тема: свои цвета и необязательная фон-картинка. */
export interface ReaderCustomTheme {
  background: string;
  color: string;
  /** URL или dataURL картинки; пусто — без картинки. */
  image: string;
  imageMode: ReaderImageMode;
}

export interface ReaderPrefs {
  theme: ReaderTheme;
  flow: ReaderFlow;
  font: ReaderFont;
  /** Загруженные пользователем шрифты (можно несколько). */
  customFonts: ReaderCustomFont[];
  /** Имя системного шрифта для font='system'. */
  systemFontName: string;
  /** Базовая жирность текста. */
  fontWeight: ReaderFontWeight;
  /** Режим курсива. */
  italic: ReaderItalicMode;
  /** Размер шрифта книги, % от базового. */
  fontSize: number;
  /** Межстрочный интервал книги. */
  lineHeight: number;
  /** Страниц в развороте (колонок пагинатора): 1 или 2. */
  columns: 1 | 2;
  /** Отступ текста от краёв, px (атрибут margin пагинатора). */
  margin: number;
  /** Максимальная ширина колонки текста, px (max-inline-size пагинатора). */
  maxInlineSize: number;
  header: ReaderHeaderMode;
  footer: ReaderFooterMode;
  /** Окраска панелей (шапка/футер); при book/transparent ниже — свои цвета. */
  chrome: ReaderChrome;
  /** Цвет текста/иконок панелей; пусто — авто из палитры книги. */
  chromeColor: string;
  /** Акцент панелей (слайдер, полоса прогресса); пусто — авто из палитры книги. */
  chromeAccent: string;
  /** Сноски: попап или обычный переход (назад — историей переходов). */
  footnoteMode: ReaderFootnoteMode;
  /** Попап выделения/правки аннотации: у якоря или нижним листом. */
  annotationPopup: ReaderAnnotationPopupMode;
  /** Последний произвольный цвет выделения (выбирается color-picker'ом). */
  customHighlightColor: string;
  custom: ReaderCustomTheme;
  /** Листание кликом по левому/правому краю страницы. */
  clickTurn: boolean;
  /** Листание колесом (страницы) / прокрутка колесом (лента). */
  wheelTurn: boolean;
  /** Листание свайпом (тач в прокрутке) / перетаскиванием мышью. */
  swipeTurn: boolean;
  /** Отдельные настройки режима чтения, разворота и вписывания комиксов. */
  comic: ReaderComicPrefs;
  /** Настройки PDF-страниц (fit, обрезка полей, разворот). */
  pdf: ReaderPdfPrefs;
}

export const READER_FONT_SIZE_MIN = 50;
export const READER_FONT_SIZE_MAX = 400;
export const READER_FONT_SIZE_STEP = 10;
export const READER_LINE_HEIGHT_MIN = 0.8;
export const READER_LINE_HEIGHT_MAX = 2;
export const READER_MARGIN_MIN = 0;
export const READER_MARGIN_MAX = 96;
export const READER_MARGIN_STEP = 8;
export const READER_INLINE_SIZE_MIN = 480;
export const READER_INLINE_SIZE_MAX = 2400;
export const READER_INLINE_SIZE_STEP = 8;
export const COMIC_FIT_WIDTH_MIN = 20;
export const COMIC_FIT_WIDTH_MAX = 250;
export const COMIC_FIT_WIDTH_STEP = 5;
export const PDF_CUSTOM_SCALE_MIN = 25;
export const PDF_CUSTOM_SCALE_MAX = 400;
export const PDF_CUSTOM_SCALE_STEP = 25;

/** dataURL картинки живёт в документе настроек — ограничиваем размер. */
export const READER_CUSTOM_IMAGE_MAX_CHARS = 4_000_000;

/** Загруженный шрифт живёт в IndexedDB-документе настроек — до 5 МБ в бинарном виде. */
export const READER_CUSTOM_FONT_MAX_BYTES = 5 * 1024 * 1024;
export const READER_CUSTOM_FONT_MAX_CHARS = Math.ceil(READER_CUSTOM_FONT_MAX_BYTES / 3) * 4 + 128;

export const READER_FONT_WEIGHTS: readonly ReaderFontWeight[] = [300, 400, 500, 600, 700];

/** Определяет формат @font-face по расширению файла шрифта (null — не шрифт). */
export function fontFormatOf(fileName: string): ReaderCustomFontFormat | null {
  const ext = fileName.split('.').pop()?.toLowerCase();
  switch (ext) {
    case 'woff2':
      return 'woff2';
    case 'woff':
      return 'woff';
    case 'ttf':
      return 'truetype';
    case 'otf':
      return 'opentype';
    default:
      return null;
  }
}

/** Имя семейства по умолчанию из имени файла («PTSerif-Regular.ttf» → «PTSerif Regular»). */
export function defaultCustomFontName(fileName: string): string {
  const base = fileName.replace(/\.[^.]+$/, '').replace(/[-_]+/g, ' ').trim();
  return customFontNameOf(base) || 'Custom Font';
}

/** Id загруженного шрифта: на http://<nas> crypto.randomUUID недоступен. */
export function newCustomFontId(): string {
  const bytes = new Uint8Array(8);
  if (globalThis.crypto?.getRandomValues) {
    globalThis.crypto.getRandomValues(bytes);
  } else {
    for (let i = 0; i < bytes.length; i += 1) {
      bytes[i] = Math.floor(Math.random() * 256);
    }
  }
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
}

export const DEFAULT_READER_CUSTOM: ReaderCustomTheme = {
  background: '#f7eeda',
  color: '#4b3a26',
  image: '',
  imageMode: 'tile'
};

export const DEFAULT_READER_COMIC: ReaderComicPrefs = {
  flow: 'paginated',
  columns: 2,
  direction: 'auto',
  turnDirection: 'ltr',
  zoomPanEnabled: true,
  keepZoomOnTurn: false,
  fit: 'screen',
  fitWidth: 100,
  header: 'full',
  footer: 'full'
};

export const DEFAULT_READER_PDF: ReaderPdfPrefs = {
  flow: 'paginated',
  columns: 1,
  fit: 'width',
  customScale: 100,
  cropMargins: false,
  invert: false,
  keepZoomOnTurn: false
};

export const DEFAULT_READER_PREFS: ReaderPrefs = {
  theme: 'light',
  flow: 'paginated',
  font: 'serif',
  customFonts: [],
  systemFontName: '',
  fontWeight: 400,
  italic: 'auto',
  fontSize: 100,
  lineHeight: 1.5,
  columns: 2,
  margin: 48,
  maxInlineSize: 720,
  header: 'full',
  footer: 'full',
  chrome: 'app',
  chromeColor: '',
  chromeAccent: '',
  footnoteMode: 'popup',
  annotationPopup: 'floating',
  customHighlightColor: '#c58af9',
  custom: { ...DEFAULT_READER_CUSTOM },
  clickTurn: true,
  wheelTurn: true,
  swipeTurn: true,
  comic: { ...DEFAULT_READER_COMIC },
  pdf: { ...DEFAULT_READER_PDF }
};

const THEMES: readonly ReaderTheme[] = ['light', 'sepia', 'dark', 'custom'];
const FLOWS: readonly ReaderFlow[] = ['paginated', 'scrolled'];
const BUILTIN_FONTS: readonly ReaderBuiltinFont[] = [
  'serif',
  'sans',
  'mono',
  'georgia',
  'times',
  'arial',
  'verdana',
  'tahoma',
  'trebuchet',
  'courier'
];
const FONT_WEIGHTS: readonly ReaderFontWeight[] = READER_FONT_WEIGHTS;
const ITALIC_MODES: readonly ReaderItalicMode[] = ['auto', 'off', 'on'];
const FONT_FORMATS: readonly ReaderCustomFontFormat[] = ['woff2', 'woff', 'truetype', 'opentype'];
const HEADERS: readonly ReaderHeaderMode[] = ['full', 'compact', 'hidden'];
const FOOTERS: readonly ReaderFooterMode[] = ['full', 'bar', 'off'];
const CHROMES: readonly ReaderChrome[] = ['app', 'book', 'transparent'];
const IMAGE_MODES: readonly ReaderImageMode[] = ['tile', 'cover'];
const COMIC_DIRECTIONS: readonly ComicReadingDirectionPref[] = ['auto', 'ltr', 'rtl'];
const COMIC_FITS: readonly ComicFitMode[] = ['screen', 'width', 'height', 'original', 'custom'];
const PDF_FITS: readonly PdfFitMode[] = ['screen', 'width', 'height', 'original', 'custom'];
const FOOTNOTE_MODES: readonly ReaderFootnoteMode[] = ['popup', 'navigate'];
const ANNOTATION_POPUP_MODES: readonly ReaderAnnotationPopupMode[] = ['floating', 'bottom'];

/** Дефолты с учётом класса устройства: на телефоне — лента и компактный хром. */
export function defaultReaderPrefs(formFactor: DeviceFormFactor): ReaderPrefs {
  if (formFactor === 'mobile') {
    return {
      ...DEFAULT_READER_PREFS,
      flow: 'scrolled',
      header: 'compact',
      footer: 'bar',
      comic: { ...DEFAULT_READER_COMIC, flow: 'scrolled', header: 'compact', footer: 'bar' },
      pdf: { ...DEFAULT_READER_PDF, flow: 'scrolled' }
    };
  }
  return {
    ...DEFAULT_READER_PREFS,
    custom: { ...DEFAULT_READER_CUSTOM },
    comic: { ...DEFAULT_READER_COMIC },
    pdf: { ...DEFAULT_READER_PDF }
  };
}

function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

function enumOf<T extends string>(value: unknown, allowed: readonly T[], fallback: T): T {
  return allowed.includes(value as T) ? (value as T) : fallback;
}

function booleanOf(value: unknown, fallback: boolean): boolean {
  return typeof value === 'boolean' ? value : fallback;
}

function numberOf(value: unknown, min: number, max: number, fallback: number): number {
  return typeof value === 'number' && Number.isFinite(value)
    ? clamp(Math.round(value), min, max)
    : fallback;
}

const HEX_COLOR = /^#[0-9a-fA-F]{6}$/;

function colorOf(value: unknown, fallback: string): string {
  return typeof value === 'string' && HEX_COLOR.test(value) ? value.toLowerCase() : fallback;
}

/** Цвет-переопределение: валидный hex или '' («авто»). */
function colorOverrideOf(value: unknown): string {
  return typeof value === 'string' && HEX_COLOR.test(value) ? value.toLowerCase() : '';
}

/** URL/dataURL для CSS: вычищаем всё, чем можно вырваться из url("…"). */
function imageOf(value: unknown): string {
  if (typeof value !== 'string' || value.length > READER_CUSTOM_IMAGE_MAX_CHARS) {
    return '';
  }
  return value.replace(/["'()\\\s]/g, '');
}

/** Имя локального шрифта: без символов, вырывающихся из кавычек CSS. */
export function customFontNameOf(value: unknown): string {
  if (typeof value !== 'string') {
    return '';
  }
  return value.replace(/["'(){};<>\\]/g, '').trim().slice(0, 100);
}

/** dataURL шрифта из IndexedDB: только base64-шрифты в пределах лимита. */
function fontDataOf(value: unknown): string {
  if (typeof value !== 'string' || value.length > READER_CUSTOM_FONT_MAX_CHARS) {
    return '';
  }
  return /^data:(font\/[a-z0-9.+-]+|application\/(x-font-[a-z0-9-]+|octet-stream));base64,[a-z0-9+/=]+$/i.test(value)
    ? value
    : '';
}

function parseCustomFonts(value: unknown): ReaderCustomFont[] {
  if (!Array.isArray(value)) {
    return [];
  }
  const fonts: ReaderCustomFont[] = [];
  for (const entry of value) {
    if (!entry || typeof entry !== 'object') {
      continue;
    }
    const raw = entry as Partial<Record<keyof ReaderCustomFont, unknown>>;
    const id = typeof raw.id === 'string' && /^[a-z0-9-]{1,64}$/i.test(raw.id) ? raw.id : '';
    const fileName = typeof raw.fileName === 'string' ? raw.fileName.slice(0, 200) : '';
    const format = enumOf(raw.format, FONT_FORMATS, 'woff2');
    const data = fontDataOf(raw.data);
    if (id && data) {
      fonts.push({ id, name: customFontNameOf(raw.name) || defaultCustomFontName(fileName), fileName, format, data });
    }
  }
  return fonts;
}

function fontOf(value: unknown, customFonts: readonly ReaderCustomFont[], fallback: ReaderFont): ReaderFont {
  if (typeof value === 'string' && value.startsWith('custom:')) {
    return customFonts.some((font) => font.id === value.slice('custom:'.length))
      ? (value as `custom:${string}`)
      : fallback;
  }
  return value === 'system' ? 'system' : enumOf(value, BUILTIN_FONTS, fallback);
}

function parseCustom(value: unknown): ReaderCustomTheme {
  const raw = (typeof value === 'object' && value !== null ? value : {}) as Partial<
    Record<keyof ReaderCustomTheme, unknown>
  >;
  return {
    background: colorOf(raw.background, DEFAULT_READER_CUSTOM.background),
    color: colorOf(raw.color, DEFAULT_READER_CUSTOM.color),
    image: imageOf(raw.image),
    imageMode: enumOf(raw.imageMode, IMAGE_MODES, DEFAULT_READER_CUSTOM.imageMode)
  };
}

/** Разбор настроек комиксов; при первом открытии переносит прежние общие flow/columns. */
function parseComicPrefs(
  value: unknown,
  legacy: { flow?: unknown; columns?: unknown; direction?: unknown; fit?: unknown; header?: unknown; footer?: unknown },
  defaults: ReaderComicPrefs
): ReaderComicPrefs {
  const raw = (typeof value === 'object' && value !== null ? value : {}) as Partial<
    Record<keyof ReaderComicPrefs, unknown>
  >;
  const columns = raw.columns ?? legacy.columns;
  return {
    flow: enumOf(raw.flow ?? legacy.flow, FLOWS, defaults.flow),
    columns: columns === 1 ? 1 : columns === 2 ? 2 : defaults.columns,
    direction: enumOf(raw.direction ?? legacy.direction, COMIC_DIRECTIONS, defaults.direction),
    turnDirection: enumOf(raw.turnDirection, COMIC_DIRECTIONS, defaults.turnDirection),
    zoomPanEnabled: booleanOf(raw.zoomPanEnabled, defaults.zoomPanEnabled),
    keepZoomOnTurn: booleanOf(raw.keepZoomOnTurn, defaults.keepZoomOnTurn),
    fit: enumOf(raw.fit ?? legacy.fit, COMIC_FITS, defaults.fit),
    fitWidth: numberOf(raw.fitWidth, COMIC_FIT_WIDTH_MIN, COMIC_FIT_WIDTH_MAX, defaults.fitWidth),
    header: enumOf(raw.header ?? legacy.header, HEADERS, defaults.header),
    footer: enumOf(raw.footer ?? legacy.footer, FOOTERS, defaults.footer)
  };
}

/** Разбор настроек PDF; при отсутствии — дефолты. */
function parsePdfPrefs(value: unknown, defaults: ReaderPdfPrefs): ReaderPdfPrefs {
  const raw = (typeof value === 'object' && value !== null ? value : {}) as Partial<
    Record<keyof ReaderPdfPrefs, unknown>
  >;
  return {
    flow: enumOf(raw.flow, FLOWS, defaults.flow),
    columns: raw.columns === 1 ? 1 : raw.columns === 2 ? 2 : defaults.columns,
    fit: enumOf(raw.fit, PDF_FITS, defaults.fit),
    customScale: numberOf(raw.customScale, PDF_CUSTOM_SCALE_MIN, PDF_CUSTOM_SCALE_MAX, defaults.customScale),
    cropMargins: booleanOf(raw.cropMargins, defaults.cropMargins),
    invert: booleanOf(raw.invert, defaults.invert),
    keepZoomOnTurn: booleanOf(raw.keepZoomOnTurn, defaults.keepZoomOnTurn)
  };
}

/** Разбор сохранённых настроек: битые данные не должны ломать читалку. */
export function parseReaderPrefs(raw: string | null, defaults: ReaderPrefs = DEFAULT_READER_PREFS): ReaderPrefs {
  if (!raw) {
    return {
      ...defaults,
      custom: { ...defaults.custom },
      comic: { ...defaults.comic },
      pdf: { ...defaults.pdf }
    };
  }
  try {
    const parsed = JSON.parse(raw) as Partial<Record<keyof ReaderPrefs, unknown>> & {
      comicDirection?: unknown;
      comicFit?: unknown;
    };
    const customFonts = parsed.customFonts === undefined ? defaults.customFonts : parseCustomFonts(parsed.customFonts);
    const hasComic = parsed.comic !== undefined && parsed.comic !== null;
    return {
      theme: enumOf(parsed.theme, THEMES, defaults.theme),
      flow: enumOf(parsed.flow, FLOWS, defaults.flow),
      font: fontOf(parsed.font, customFonts, defaults.font),
      customFonts,
      systemFontName: customFontNameOf(parsed.systemFontName ?? defaults.systemFontName),
      fontWeight: FONT_WEIGHTS.includes(parsed.fontWeight as ReaderFontWeight)
        ? (parsed.fontWeight as ReaderFontWeight)
        : defaults.fontWeight,
      italic: enumOf(parsed.italic, ITALIC_MODES, defaults.italic),
      fontSize: numberOf(parsed.fontSize, READER_FONT_SIZE_MIN, READER_FONT_SIZE_MAX, defaults.fontSize),
      lineHeight:
        typeof parsed.lineHeight === 'number' && Number.isFinite(parsed.lineHeight)
          ? clamp(parsed.lineHeight, READER_LINE_HEIGHT_MIN, READER_LINE_HEIGHT_MAX)
          : defaults.lineHeight,
      columns: parsed.columns === 1 ? 1 : parsed.columns === 2 ? 2 : defaults.columns,
      margin: numberOf(parsed.margin, READER_MARGIN_MIN, READER_MARGIN_MAX, defaults.margin),
      maxInlineSize: numberOf(
        parsed.maxInlineSize,
        READER_INLINE_SIZE_MIN,
        READER_INLINE_SIZE_MAX,
        defaults.maxInlineSize
      ),
      header: enumOf(parsed.header, HEADERS, defaults.header),
      footer: enumOf(parsed.footer, FOOTERS, defaults.footer),
      chrome: enumOf(parsed.chrome, CHROMES, defaults.chrome),
      chromeColor: colorOverrideOf(parsed.chromeColor),
      chromeAccent: colorOverrideOf(parsed.chromeAccent),
      footnoteMode: enumOf(parsed.footnoteMode, FOOTNOTE_MODES, defaults.footnoteMode),
      annotationPopup: enumOf(parsed.annotationPopup, ANNOTATION_POPUP_MODES, defaults.annotationPopup),
      customHighlightColor: colorOf(parsed.customHighlightColor, defaults.customHighlightColor),
      custom: parsed.custom === undefined ? { ...defaults.custom } : parseCustom(parsed.custom),
      clickTurn: booleanOf(parsed.clickTurn, defaults.clickTurn),
      wheelTurn: booleanOf(parsed.wheelTurn, defaults.wheelTurn),
      swipeTurn: booleanOf(parsed.swipeTurn, defaults.swipeTurn),
      comic: parseComicPrefs(
        parsed.comic,
        hasComic
          ? {}
          : {
              flow: parsed.flow,
              columns: parsed.columns,
              direction: parsed.comicDirection,
              fit: parsed.comicFit,
              header: parsed.header,
              footer: parsed.footer
            },
        defaults.comic
      ),
      pdf: parsePdfPrefs(parsed.pdf, defaults.pdf)
    };
  } catch {
    return {
      ...defaults,
      custom: { ...defaults.custom },
      comic: { ...defaults.comic },
      pdf: { ...defaults.pdf }
    };
  }
}

/** Документ коллекции: настройки читалки одного пользователя. */
interface ReaderPrefsDoc {
  /** userId — первичный ключ, документ на пользователя. */
  id: string;
  prefs: ReaderPrefs;
  /** Устройство, с которого правили в последний раз (для sync M3). */
  deviceId: string;
  deviceName: string;
  updatedAt: string;
}

/**
 * Настройки читалки. По архитектуре это per-device настройки, отдельные от
 * глобальных, поэтому живут в локальной SignalDB-коллекции (write-through в
 * IndexedDB) и на сервер не уезжают. Для гостя — тот же механизм под общим
 * id 'guest'.
 */
@Injectable({ providedIn: 'root' })
export class ReaderPrefsService {
  private readonly authStore = inject(AuthStore);
  private readonly device = inject(DeviceService);
  private readonly collection = createLocalCollection<ReaderPrefsDoc>('readerPrefs');

  /** Дефолты этого устройства (на телефоне — лента и компактный хром). */
  private readonly defaults = defaultReaderPrefs(this.device.formFactor);

  readonly prefs = signal<ReaderPrefs>(this.defaults);

  /** Для кого подняты настройки: защита от гонок при смене пользователя. */
  private loadedFor: string | null = null;

  constructor() {
    // Пользователь сменился (вход/logout) — поднимаем его настройки.
    effect(() => {
      const owner = this.ownerId();
      if (owner !== this.loadedFor) {
        void this.hydrate(owner);
      }
    });
  }

  /** Владелец документа: userId; для гостя — общий профиль 'guest'. */
  private ownerId(): string {
    return this.authStore.user()?.id || 'guest';
  }

  private async hydrate(owner: string): Promise<void> {
    this.loadedFor = owner;
    await this.collection.ready();
    const doc = await this.collection.findOne({ id: owner }, { async: true });
    if (this.loadedFor !== owner) {
      return;
    }
    this.prefs.set(parseReaderPrefs(doc ? JSON.stringify(doc.prefs) : null, this.defaults));
  }

  update(patch: Partial<ReaderPrefs>): void {
    const next = parseReaderPrefs(JSON.stringify({ ...this.prefs(), ...patch }), this.defaults);
    this.prefs.set(next);
    void this.persist(next);
  }

  /** Точечное обновление произвольной темы. */
  updateCustom(patch: Partial<ReaderCustomTheme>): void {
    this.update({ custom: { ...this.prefs().custom, ...patch } });
  }

  /** Точечное обновление настроек комиксов (не влияет на книжный режим). */
  updateComic(patch: Partial<ReaderComicPrefs>): void {
    this.update({ comic: { ...this.prefs().comic, ...patch } });
  }

  /** Точечное обновление настроек PDF (не влияет на книги и комиксы). */
  updatePdf(patch: Partial<ReaderPdfPrefs>): void {
    this.update({ pdf: { ...this.prefs().pdf, ...patch } });
  }

  /** Переименование загруженного шрифта (имя семейства в @font-face). */
  updateCustomFont(id: string, patch: Partial<Pick<ReaderCustomFont, 'name'>>): void {
    this.update({
      customFonts: this.prefs().customFonts.map((font) => (font.id === id ? { ...font, ...patch } : font))
    });
  }

  /** Удаление загруженного шрифта; если он был выбран — возврат к serif. */
  removeCustomFont(id: string): void {
    const current = this.prefs();
    this.update({
      customFonts: current.customFonts.filter((font) => font.id !== id),
      font: current.font === `custom:${id}` ? 'serif' : current.font
    });
  }

  private async persist(prefs: ReaderPrefs): Promise<void> {
    const id = this.loadedFor ?? this.ownerId();
    const patch = {
      prefs,
      deviceId: this.device.id,
      deviceName: this.device.name,
      updatedAt: new Date().toISOString()
    };
    // upsert в SignalDB v2 не создаёт документ из селектора — update, а при
    // отсутствии insert; гонка параллельных insert безопасна (см. user-settings).
    const updated = await this.collection.updateOne({ id }, { $set: patch });
    if (updated === 0) {
      try {
        await this.collection.insert({ id, ...patch });
      } catch {
        await this.collection.updateOne({ id }, { $set: patch });
      }
    }
  }
}
