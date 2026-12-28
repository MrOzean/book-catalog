/** JSON-значение дополнительных данных локатора конкретного движка. */
export type ReaderLocatorField =
  string | number | boolean | null | ReaderLocatorField[] | { [key: string]: ReaderLocatorField };

/**
 * Форматно-нейтральная позиция в книге. Поля кроме type opaque: клиентские
 * кэш и синхронизация сохраняют их без интерпретации, а разбирает только
 * движок, которому принадлежит указанный type.
 */
export interface ReaderLocator {
  type: string;
  [key: string]: ReaderLocatorField | undefined;
}

/** Проверяет минимальный контракт локатора, не навязывая движку набор полей. */
export function isReaderLocator(value: unknown): value is ReaderLocator {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return false;
  }
  const type = (value as { type?: unknown }).type;
  return typeof type === 'string' && type.trim().length > 0;
}

/** Заворачивает CFI движка в форматно-нейтральный локатор. */
export function cfiLocator(cfi: string): ReaderLocator {
  return { type: 'cfi', cfi };
}

/** Совместимое имя cfiLocator для существующих потребителей. */
export const toLocator = cfiLocator;

/**
 * Достаёт CFI из локатора. Для page и неизвестных типов возвращает null:
 * интерпретировать их поля как CFI нельзя, но сами локаторы остаются валидными.
 */
export function cfiFromLocator(locator: unknown): string | null {
  if (!isReaderLocator(locator) || locator.type !== 'cfi') {
    return null;
  }
  const cfi = locator['cfi'];
  return typeof cfi === 'string' && cfi.length > 0 ? cfi : null;
}

/**
 * Локатор позиции по доле книги (0..1). Используется мостом KOSync
 * (KOReader → web): xpointer CRe не переводится в CFI, а процент известен
 * точно. Viewers восстанавливают его через goToFraction.
 */
export function fractionLocator(fraction: number): ReaderLocator {
  const clamped = Number.isFinite(fraction) ? Math.min(1, Math.max(0, fraction)) : 0;
  return { type: 'fraction', fraction: clamped };
}

/**
 * Достаёт клампнутую долю [0, 1] из локатора типа 'fraction'. Для остальных
 * типов (cfi, page и т.п.) возвращает null — их обрабатывают свои viewers.
 */
export function fractionFromLocator(locator: unknown): number | null {
  if (!isReaderLocator(locator) || locator.type !== 'fraction') {
    return null;
  }
  const fraction = locator['fraction'];
  if (typeof fraction !== 'number' || !Number.isFinite(fraction)) {
    return null;
  }
  return Math.min(1, Math.max(0, fraction));
}
