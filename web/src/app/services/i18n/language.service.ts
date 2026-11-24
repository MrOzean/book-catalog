import { Injectable, inject, signal } from '@angular/core';

import { TranslocoService } from '@jsverse/transloco';
import { NzI18nService, en_US, ru_RU } from 'ng-zorro-antd/i18n';

export const LANGUAGE_STORAGE_KEY = 'bookcatalog.lang';
export const AVAILABLE_LANGUAGES = [
  { code: 'ru', label: 'Русский' },
  { code: 'en', label: 'English' }
] as const;

export type LanguageCode = (typeof AVAILABLE_LANGUAGES)[number]['code'];

const DEFAULT_LANGUAGE: LanguageCode = 'ru';

/** localStorage может отсутствовать (тесты, SSR-подобные окружения) — не падаем. */
function storage(): Storage | null {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch {
    return null;
  }
}

/** Выбирает стартовый язык: сохранённый выбор → язык браузера → русский. */
export function detectLanguage(): LanguageCode {
  const saved = storage()?.getItem(LANGUAGE_STORAGE_KEY);
  if (saved === 'ru' || saved === 'en') {
    return saved;
  }
  const browserLanguage = typeof navigator === 'undefined' ? '' : navigator.language;
  return browserLanguage?.toLowerCase().startsWith('en') ? 'en' : DEFAULT_LANGUAGE;
}

@Injectable({ providedIn: 'root' })
export class LanguageService {
  private readonly transloco = inject(TranslocoService);
  private readonly nzI18n = inject(NzI18nService);

  readonly languages = AVAILABLE_LANGUAGES;
  readonly current = signal<LanguageCode>(detectLanguage());

  setLanguage(lang: LanguageCode): void {
    this.transloco.setActiveLang(lang);
    // Локаль компонентов NG-ZORRO переключается вместе с языком интерфейса.
    this.nzI18n.setLocale(lang === 'en' ? en_US : ru_RU);
    storage()?.setItem(LANGUAGE_STORAGE_KEY, lang);
    this.current.set(lang);
  }
}
