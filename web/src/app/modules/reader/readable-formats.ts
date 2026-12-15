import {
  BOOK_SOURCE_FORMATS,
  isBookSourceFormat,
  resolveBookSource,
} from '@app/services/books/book-source-resolver';

/**
 * Форматы, которые умеет открывать читалка (foliate-js). TXT и Markdown
 * открываются через серверную конвертацию в FB2. Общие сетевые/OPFS-правила
 * живут в book-source-resolver, здесь остаётся лёгкий фасад для routerLink.
 */
export const READABLE_FORMATS: readonly string[] = BOOK_SOURCE_FORMATS;

/** Форматы без загрузчика в движке, конвертируемые сервером в FB2. */
export const SERVER_CONVERTED_FORMATS: readonly string[] = ['txt', 'md'];

export function isReadableFormat(format?: string | null): boolean {
  return isBookSourceFormat(format);
}

/**
 * Ссылка на читалку для файла; null — формат не читается в браузере.
 * Единая точка построения /read-ссылок (главная, полки, история).
 */
export function readerLink(
  fileId: string | undefined,
  format: string | undefined,
  publicationId: string | undefined,
): { commands: string[]; queryParams: Record<string, string> } | null {
  const source = fileId && format ? resolveBookSource(fileId, format) : null;
  if (!source || !publicationId) {
    return null;
  }
  return {
    commands: ['/read', source.fileId],
    queryParams: { format: source.sourceFormat, publication: publicationId },
  };
}
