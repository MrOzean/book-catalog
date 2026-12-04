import { Injectable, signal } from '@angular/core';

/** Встроенные темы приложения + пользовательская. */
export type ThemeName = 'white' | 'sepia' | 'dark' | 'black' | 'custom';

/** Цвета пользовательской темы; остальные токены выводятся color-mix'ом. */
export interface CustomThemeColors {
  background: string;
  surface: string;
  text: string;
  accent: string;
}

export const THEME_STORAGE_KEY = 'bookcatalog.theme';
export const CUSTOM_THEME_STORAGE_KEY = 'bookcatalog.theme.custom';

export const DEFAULT_CUSTOM_THEME: CustomThemeColors = {
  background: '#f5f3ee',
  surface: '#fbfaf7',
  text: '#20241f',
  accent: '#8d4f35'
};

const THEME_NAMES: readonly ThemeName[] = ['white', 'sepia', 'dark', 'black', 'custom'];

/**
 * Фон <html> встроенных тем (= --color-background из themes.scss/styles.scss).
 * Ставится инлайн: закрашивает страницу до загрузки CSS (анти-вспышка) и в
 * overscroll-зонах; синхронная копия — в инлайн-скрипте index.html.
 */
const THEME_BACKGROUNDS: Record<Exclude<ThemeName, 'custom'>, string> = {
  white: '#f5f3ee',
  sepia: '#f1e8d4',
  dark: '#15171c',
  black: '#000000'
};

/** Инлайн-переменные кастомной темы — снимаются при уходе с неё. */
const CUSTOM_PROPERTIES = [
  '--color-background',
  '--color-surface',
  '--color-field',
  '--color-text',
  '--color-muted',
  '--color-accent',
  '--color-border',
  '--color-code',
  '--color-required'
] as const;

/** localStorage может отсутствовать (тесты) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

export function detectTheme(): ThemeName {
  const saved = storage()?.getItem(THEME_STORAGE_KEY);
  return THEME_NAMES.includes(saved as ThemeName) ? (saved as ThemeName) : 'white';
}

/** Сохранённая кастомная тема; битое/неполное значение дополняется дефолтом. */
export function loadCustomTheme(): CustomThemeColors {
  try {
    const parsed: unknown = JSON.parse(storage()?.getItem(CUSTOM_THEME_STORAGE_KEY) ?? 'null');
    if (parsed && typeof parsed === 'object') {
      const colors = { ...DEFAULT_CUSTOM_THEME };
      for (const key of Object.keys(colors) as (keyof CustomThemeColors)[]) {
        const value = (parsed as Record<string, unknown>)[key];
        if (typeof value === 'string' && /^#[0-9a-f]{6}$/i.test(value)) {
          colors[key] = value;
        }
      }
      return colors;
    }
  } catch {
    // битый JSON — дефолт
  }
  return { ...DEFAULT_CUSTOM_THEME };
}

/** Тёмный ли фон (по яркости) — для color-scheme и тёмных переопределений zorro. */
export function isDarkBackground(hex: string): boolean {
  const match = /^#?([0-9a-f]{6})$/i.exec(hex.trim());
  if (!match) {
    return false;
  }
  const value = parseInt(match[1], 16);
  const r = (value >> 16) & 255;
  const g = (value >> 8) & 255;
  const b = value & 255;
  return (0.299 * r + 0.587 * g + 0.114 * b) / 255 < 0.5;
}

/**
 * Глобальная тема приложения. Выставляет data-theme и data-theme-scheme
 * (light/dark — по нему работают тёмные переопределения zorro в themes.scss)
 * на <html>; у custom-темы токены выставляются инлайн. Первичное применение
 * до загрузки Angular делает инлайн-скрипт в index.html (анти-FOUC) — его
 * логика дублирует этот сервис, держать синхронно.
 */
@Injectable({ providedIn: 'root' })
export class ThemeService {
  readonly themes = THEME_NAMES;
  readonly current = signal<ThemeName>(detectTheme());
  readonly custom = signal<CustomThemeColors>(loadCustomTheme());

  constructor() {
    this.apply();
  }

  set(name: ThemeName): void {
    storage()?.setItem(THEME_STORAGE_KEY, name);
    this.current.set(name);
    this.apply();
  }

  setCustom(colors: CustomThemeColors): void {
    storage()?.setItem(CUSTOM_THEME_STORAGE_KEY, JSON.stringify(colors));
    this.custom.set(colors);
    this.apply();
  }

  private apply(): void {
    if (typeof document === 'undefined') {
      return;
    }
    const root = document.documentElement;
    const name = this.current();
    const custom = this.custom();
    const dark =
      name === 'dark' || name === 'black' || (name === 'custom' && isDarkBackground(custom.background));

    root.dataset['theme'] = name;
    root.dataset['themeScheme'] = dark ? 'dark' : 'light';
    // Фон <html> инлайн всегда (в т.ч. у встроенных тем): см. THEME_BACKGROUNDS.
    root.style.background = name === 'custom' ? custom.background : THEME_BACKGROUNDS[name];

    if (name === 'custom') {
      const style = root.style;
      style.colorScheme = dark ? 'dark' : 'light';
      style.setProperty('--color-background', custom.background);
      style.setProperty('--color-surface', custom.surface);
      style.setProperty('--color-field', custom.surface);
      style.setProperty('--color-text', custom.text);
      style.setProperty('--color-muted', `color-mix(in srgb, ${custom.text} 62%, ${custom.background})`);
      style.setProperty('--color-accent', custom.accent);
      style.setProperty('--color-border', `color-mix(in srgb, ${custom.text} 16%, ${custom.background})`);
      style.setProperty('--color-code', `color-mix(in srgb, ${custom.text} 7%, ${custom.background})`);
      style.setProperty('--color-required', dark ? '#e0604a' : '#cf3a1f');
    } else {
      root.style.colorScheme = '';
      for (const property of CUSTOM_PROPERTIES) {
        root.style.removeProperty(property);
      }
    }
  }
}
