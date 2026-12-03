/** Форматирует размер файла в человекочитаемый вид (КБ/МБ/ГБ). */
export function formatBytes(size?: number): string {
  if (size === undefined || size === null || Number.isNaN(size) || size < 0) {
    return '';
  }
  if (size < 1024) {
    return `${size} Б`;
  }
  const units = ['КБ', 'МБ', 'ГБ', 'ТБ'];
  let value = size;
  let unit = 'Б';
  for (const next of units) {
    if (value < 1024) {
      break;
    }
    value /= 1024;
    unit = next;
  }
  return `${value.toFixed(value >= 10 ? 0 : 1)} ${unit}`;
}

/** URL обложки media-файла; отдаётся тем же origin, поэтому работает cookie-сессия. */
export function coverUrl(fileId?: string): string | null {
  return fileId ? `/api/v1/publications/cover?fileId=${encodeURIComponent(fileId)}` : null;
}

/**
 * URL скачивания файла публикации. convert — серверная конвертация на лету
 * (пока только txt→fb2 для читалки).
 */
export function downloadUrl(fileId?: string, format?: string, convert?: string): string | null {
  if (!fileId) {
    return null;
  }
  const params = new URLSearchParams({ fileId });
  if (format) {
    params.set('format', format);
  }
  if (convert) {
    params.set('convert', convert);
  }
  return `/api/v1/publications/file?${params.toString()}`;
}
