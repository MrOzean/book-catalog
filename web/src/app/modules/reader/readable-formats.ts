import {
  BOOK_SOURCE_FORMATS,
  isBookSourceFormat,
  resolveBookSource,
} from '@app/services/books/book-source-resolver';
import { readerReturnTo } from '@app/services/navigation/return-url';

export { readerReturnTo } from '@app/services/navigation/return-url';

/**
 * Форматы, которые умеет открывать читалка (Foliate — FB2/EPUB, TXT/MD через FB2,
 * PDF — PdfViewer, комиксы — ComicViewer). Общие сетевые/OPFS-правила
 * живут в book-source-resolver, здесь остаётся лёгкий фасад для routerLink.
 */
export const READABLE_FORMATS: readonly string[] = BOOK_SOURCE_FORMATS;

/** Форматы без загрузчика в движке, конвертируемые сервером в FB2. */
export const SERVER_CONVERTED_FORMATS: readonly string[] = ['txt', 'md'];

export function isReadableFormat(format?: string | null): boolean {
  return isBookSourceFormat(format);
}

/** Куда ведёт кнопка «Назад» читалки: источник открытия, иначе карточка/каталог. */
export function readerBackTarget(
  returnTo: string | null | undefined,
  publicationId: string | null | undefined,
): string | string[] {
  const target = readerReturnTo(returnTo);
  if (target) {
    return target;
  }
  return publicationId ? ['/catalog', publicationId] : ['/catalog'];
}

/**
 * Ссылка на читалку для файла; null — формат не читается в браузере.
 * Единая точка построения /read-ссылок (главная, полки, история).
 */
export function readerLink(
  fileId: string | undefined,
  format: string | undefined,
  publicationId: string | undefined,
  currentUrl?: string | null,
): { commands: string[]; queryParams: Record<string, string> } | null {
  const source = fileId && format ? resolveBookSource(fileId, format) : null;
  if (!source || !publicationId) {
    return null;
  }
  const queryParams: Record<string, string> = {
    format: source.sourceFormat,
    publication: publicationId,
  };
  const returnTo = readerReturnTo(currentUrl);
  if (returnTo) {
    queryParams['returnTo'] = returnTo;
  }
  return {
    commands: ['/read', source.fileId],
    queryParams,
  };
}
