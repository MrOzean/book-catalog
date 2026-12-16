import { ApiError } from '@app/api/generated/core/ApiError';

/** Строка локализованного названия в форме группы/жанра. */
export interface NameRow {
  lang: string;
  value: string;
}

/** Название на языке UI с фолбэком ru → en → первое непустое. */
export function localizedName(
  names: Record<string, string> | undefined,
  language: string,
  fallback = ''
): string {
  if (!names) {
    return fallback;
  }
  const preferred = language ? [language, 'ru', 'en'] : ['ru', 'en'];
  for (const lang of preferred) {
    const value = names[lang];
    if (value) {
      return value;
    }
  }
  for (const value of Object.values(names)) {
    if (value) {
      return value;
    }
  }
  return fallback;
}

/** Строки формы из сохранённых названий и списка языков справочника. */
export function nameRows(names: Record<string, string> | undefined, languages: string[]): NameRow[] {
  const rows: NameRow[] = [];
  const seen = new Set<string>();
  for (const lang of languages) {
    if (!seen.has(lang)) {
      seen.add(lang);
      rows.push({ lang, value: names?.[lang] ?? '' });
    }
  }
  for (const [lang, value] of Object.entries(names ?? {})) {
    if (!seen.has(lang)) {
      seen.add(lang);
      rows.push({ lang, value });
    }
  }
  return rows;
}

/** Собирает непустые названия из строк формы; пустой язык/значение пропускаются. */
export function namesFromRows(rows: NameRow[]): Record<string, string> {
  const names: Record<string, string> = {};
  for (const row of rows) {
    const lang = row.lang.trim();
    const value = row.value.trim();
    if (lang && value) {
      names[lang] = value;
    }
  }
  return names;
}

/** Языки, которые были у сущности, но отсутствуют в новом наборе названий. */
export function removedNameLangs(
  original: Record<string, string> | undefined,
  names: Record<string, string>
): string[] {
  return Object.keys(original ?? {}).filter((lang) => !(lang in names));
}

/** Текст ошибки backend (или локализованный фолбэк). */
export function describeGenreError(err: unknown, fallback: string): string {
  if (err instanceof ApiError) {
    const body = err.body as { error?: string } | undefined;
    if (body?.error) {
      return body.error;
    }
  }
  return fallback;
}
