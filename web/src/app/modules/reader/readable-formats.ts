/**
 * Форматы, которые умеет открывать читалка (foliate-js). TXT и Markdown
 * открываются через серверную конвертацию в FB2 (convert=fb2): движок,
 * OPFS-кэш и CFI-позиции работают с форматом результата. PDF — отдельный
 * пункт M2 roadmap (PDF.js), MOBI появится вместе с поддержкой в M7.
 * Используется и страницей публикации (кнопка «Читать»).
 */
export const READABLE_FORMATS: readonly string[] = ['fb2', 'epub', 'txt', 'md'];

/**
 * Форматы без загрузчика в движке, которые сервер конвертирует в FB2
 * на лету (параметр convert=fb2 на /api/v1/publications/file).
 */
export const SERVER_CONVERTED_FORMATS: readonly string[] = ['txt', 'md'];

export function isReadableFormat(format?: string | null): boolean {
  return !!format && READABLE_FORMATS.includes(format.toLowerCase());
}

/**
 * Ссылка на читалку для файла; null — формат не читается в браузере.
 * Единая точка построения /read-ссылок (главная, полки, история).
 */
export function readerLink(
  fileId: string | undefined,
  format: string | undefined,
  publicationId: string | undefined
): { commands: string[]; queryParams: Record<string, string> } | null {
  const normalized = (format ?? '').toLowerCase();
  if (!fileId || !publicationId || !isReadableFormat(normalized)) {
    return null;
  }
  return { commands: ['/read', fileId], queryParams: { format: normalized, publication: publicationId } };
}
