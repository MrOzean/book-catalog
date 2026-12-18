import { formatDate, registerLocaleData } from '@angular/common';
import localeEn from '@angular/common/locales/en';
import localeRu from '@angular/common/locales/ru';
import { Pipe, PipeTransform, inject } from '@angular/core';

import { LanguageService } from './language.service';

// Регистрируем данные локалей здесь: тогда bcDate работает и в lazy-модулях,
// и в тестах без импорта main.ts. Повторный вызов registerLocaleData безвреден.
registerLocaleData(localeRu);
registerLocaleData(localeEn);

const DEFAULT_DATE_FORMAT = 'mediumDate';

/**
 * Форматирует дату по текущему языку интерфейса (LanguageService).
 * Штатный DatePipe читает LOCALE_ID один раз и как чистый pipe не пересчитывается
 * при смене языка, поэтому в шаблонах используем bcDate вместо date.
 */
@Pipe({
  name: 'bcDate',
  pure: false
})
export class BcDatePipe implements PipeTransform {
  private readonly language = inject(LanguageService);

  transform(
    value: Date | string | number | null | undefined,
    format?: string,
    timezone?: string,
    locale?: string
  ): string | null {
    if (value == null || value === '' || Number.isNaN(value)) {
      return null;
    }
    return formatDate(value, format ?? DEFAULT_DATE_FORMAT, locale ?? this.language.current(), timezone);
  }
}
