/**
 * Нормализация метаданных foliate-js в строку для отображения.
 * Форматы разнятся: у FB2 title — строка, у EPUB — language map
 * ({ ru: '…', en: '…' }); авторы — массив { name, sortAs }.
 */
export function metadataText(value: unknown): string {
  if (value === null || value === undefined) {
    return '';
  }
  if (typeof value === 'string') {
    return value;
  }
  if (Array.isArray(value)) {
    return value
      .map((item) => metadataText(item))
      .filter(Boolean)
      .join(', ');
  }
  if (typeof value === 'object') {
    if ('name' in value) {
      return metadataText((value as { name?: unknown }).name);
    }
    // Language map: берём первое непустое значение.
    for (const item of Object.values(value)) {
      const text = metadataText(item);
      if (text) {
        return text;
      }
    }
  }
  return '';
}
