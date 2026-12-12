import { Injectable, effect, inject, signal } from '@angular/core';

import { AuthStore } from '@app/services/auth/auth-store';
import { DeviceService, DeviceFormFactor } from '@app/services/device/device.service';
import { createLocalCollection } from '@app/services/local-db';

/** Тема оформления книги (цвета — в book-styles.ts); custom — свои цвета/фон. */
export type ReaderTheme = 'light' | 'sepia' | 'dark' | 'custom';

/** Режим листания: постраничный (колонки) или непрерывная прокрутка. */
export type ReaderFlow = 'paginated' | 'scrolled';

/** Начертание шрифта книги (стеки — в book-styles.ts). */
export type ReaderFont = 'serif' | 'sans' | 'mono';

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

/** dataURL картинки живёт в документе настроек — ограничиваем размер. */
export const READER_CUSTOM_IMAGE_MAX_CHARS = 4_000_000;

export const DEFAULT_READER_CUSTOM: ReaderCustomTheme = {
  background: '#f7eeda',
  color: '#4b3a26',
  image: '',
  imageMode: 'tile'
};

export const DEFAULT_READER_PREFS: ReaderPrefs = {
  theme: 'light',
  flow: 'paginated',
  font: 'serif',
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
  swipeTurn: true
};

const THEMES: readonly ReaderTheme[] = ['light', 'sepia', 'dark', 'custom'];
const FLOWS: readonly ReaderFlow[] = ['paginated', 'scrolled'];
const FONTS: readonly ReaderFont[] = ['serif', 'sans', 'mono'];
const HEADERS: readonly ReaderHeaderMode[] = ['full', 'compact', 'hidden'];
const FOOTERS: readonly ReaderFooterMode[] = ['full', 'bar', 'off'];
const CHROMES: readonly ReaderChrome[] = ['app', 'book', 'transparent'];
const IMAGE_MODES: readonly ReaderImageMode[] = ['tile', 'cover'];
const FOOTNOTE_MODES: readonly ReaderFootnoteMode[] = ['popup', 'navigate'];
const ANNOTATION_POPUP_MODES: readonly ReaderAnnotationPopupMode[] = ['floating', 'bottom'];

/** Дефолты с учётом класса устройства: на телефоне — лента и компактный хром. */
export function defaultReaderPrefs(formFactor: DeviceFormFactor): ReaderPrefs {
  if (formFactor === 'mobile') {
    return { ...DEFAULT_READER_PREFS, flow: 'scrolled', header: 'compact', footer: 'bar' };
  }
  return { ...DEFAULT_READER_PREFS };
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

/** Разбор сохранённых настроек: битые данные не должны ломать читалку. */
export function parseReaderPrefs(raw: string | null, defaults: ReaderPrefs = DEFAULT_READER_PREFS): ReaderPrefs {
  if (!raw) {
    return { ...defaults, custom: { ...defaults.custom } };
  }
  try {
    const parsed = JSON.parse(raw) as Partial<Record<keyof ReaderPrefs, unknown>>;
    return {
      theme: enumOf(parsed.theme, THEMES, defaults.theme),
      flow: enumOf(parsed.flow, FLOWS, defaults.flow),
      font: enumOf(parsed.font, FONTS, defaults.font),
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
      swipeTurn: booleanOf(parsed.swipeTurn, defaults.swipeTurn)
    };
  } catch {
    return { ...defaults, custom: { ...defaults.custom } };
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
