/**
 * Форматы, которые умеет открывать читалка (foliate-js). PDF — отдельный
 * пункт M2 roadmap (PDF.js), TXT/MOBI появятся вместе с поддержкой в M7.
 * Используется и страницей публикации (кнопка «Читать»).
 */
export const READABLE_FORMATS: readonly string[] = ['fb2', 'epub'];

export function isReadableFormat(format?: string | null): boolean {
  return !!format && READABLE_FORMATS.includes(format.toLowerCase());
}
