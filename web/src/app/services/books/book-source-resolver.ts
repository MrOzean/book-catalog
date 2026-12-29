import { downloadUrl as buildDownloadUrl } from '@app/services/format';

/** Комиксные контейнеры, которые сканирует бэкенд и отдаёт постранично. */
export const COMIC_SOURCE_FORMATS: readonly string[] = ['cbz', 'cbr', 'cb7', 'zip', 'rar', '7z'];

/** Форматы, которые текущая читалка открывает как FB2/EPUB/CBZ или PDF напрямую. */
export const BOOK_SOURCE_FORMATS: readonly string[] = [
  'fb2',
  'epub',
  'txt',
  'md',
  'pdf',
  ...COMIC_SOURCE_FORMATS,
];

/** Полностью разрешённый источник книги для сети, OPFS и читалки. */
export interface BookSourceDescriptor {
  fileId: string;
  /** Нормализованный формат исходного файла каталога. */
  sourceFormat: string;
  /** Формат результата, который открывает движок. */
  localFormat: string;
  /** Серверная конвертация исходника; TXT и Markdown преобразуются в FB2. */
  convert?: string;
  /** URL скачивания уже с нужными format/convert. */
  downloadUrl: string;
  /** Расширение файла в OPFS (движок выбирает загрузчик по нему). */
  opfsFormat: string;
}

function normalizeFormat(format: string): string {
  return format.trim().toLowerCase();
}

/** Поддерживается ли исходный формат читалкой, без учёта конкретного файла. */
export function isBookSourceFormat(format?: string | null): boolean {
  return !!format && BOOK_SOURCE_FORMATS.includes(normalizeFormat(format));
}

/**
 * Единая точка правил источника книги. PDF открывается нативно PdfViewer
 * без серверной конвертации. Неподдерживаемые форматы (DJVU/MOBI) не угадываются
 * и не попадают в OPFS читалки. Комиксы открываются в ComicViewer: онлайн —
 * постранично с сервера, офлайн — из CBZ в OPFS.
 */
export function resolveBookSource(
  fileId: string,
  sourceFormat: string,
): BookSourceDescriptor | null {
  const normalized = normalizeFormat(sourceFormat);
  if (!fileId || !isBookSourceFormat(normalized)) {
    return null;
  }
  const convert =
    normalized === 'txt' || normalized === 'md'
      ? 'fb2'
      : normalized !== 'cbz' && COMIC_SOURCE_FORMATS.includes(normalized)
        ? 'cbz'
        : undefined;
  const localFormat = convert ?? normalized;
  const downloadUrl = buildDownloadUrl(fileId, normalized, convert);
  if (!downloadUrl) {
    return null;
  }
  return {
    fileId,
    sourceFormat: normalized,
    localFormat,
    ...(convert ? { convert } : {}),
    downloadUrl,
    opfsFormat: localFormat,
  };
}
