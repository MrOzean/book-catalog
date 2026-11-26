import { LanguageCode } from '@app/services/i18n/language.service';

/**
 * Запасные названия языков для кодов, которые Intl.DisplayNames старых ICU
 * может не знать: of() тогда возвращает сам код. Только редкие коды — полный
 * словарь языков в UI не тащим, современные ICU знают все распространённые.
 */
const FALLBACK_LANGUAGE_NAMES: Record<string, Record<LanguageCode, string>> = {
  ba: { ru: 'башкирский', en: 'Bashkir' },
  ce: { ru: 'чеченский', en: 'Chechen' },
  crh: { ru: 'крымско-татарский', en: 'Crimean Tatar' },
  cu: { ru: 'церковнославянский', en: 'Church Slavic' },
  cv: { ru: 'чувашский', en: 'Chuvash' },
  eo: { ru: 'эсперанто', en: 'Esperanto' },
  ia: { ru: 'интерлингва', en: 'Interlingua' },
  ie: { ru: 'интерлингве', en: 'Interlingue' },
  io: { ru: 'идо', en: 'Ido' },
  kl: { ru: 'гренландский', en: 'Kalaallisut' },
  sh: { ru: 'сербский (латиница)', en: 'Serbian (Latin)' },
  un: { ru: 'не указан', en: 'unspecified' }
};

/**
 * Человеческое название языка: Intl.DisplayNames текущей локали, при его
 * отсутствии/незнании кода — запасная карта, иначе сам код. names может быть
 * null в старых окружениях (Intl.DisplayNames отсутствует целиком).
 */
export function languageName(
  names: Intl.DisplayNames | null,
  code: string,
  lang: LanguageCode
): string {
  let name = code;
  try {
    name = names?.of(code) ?? code;
  } catch {
    // Невалидный языковой тег — оставляем код как есть.
  }
  if (name !== code) {
    return name;
  }
  return FALLBACK_LANGUAGE_NAMES[code]?.[lang] ?? code;
}
