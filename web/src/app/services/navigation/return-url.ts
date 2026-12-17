/**
 * Внутренний URL возврата из query-параметра returnTo: только путь этого же
 * приложения, без протокола, protocol-relative и обратных слэшей.
 */
export function internalReturnTo(url: string | null | undefined): string | null {
  if (!url) {
    return null;
  }
  const trimmed = url.trim();
  if (!trimmed.startsWith('/') || trimmed.startsWith('//') || trimmed.includes('\\')) {
    return null;
  }
  return trimmed;
}

/**
 * URL возврата из читалки: главная уводит в «Моё чтение», остальные страницы
 * сохраняются вместе с query (вкладка/страница полок, фильтры каталога).
 * Ссылки на саму читалку не принимаем, чтобы не зациклиться.
 */
export function readerReturnTo(url: string | null | undefined): string | null {
  const internal = internalReturnTo(url);
  if (!internal) {
    return null;
  }
  const path = internal.split(/[?#]/, 1)[0] || '/';
  if (path === '/read' || path.startsWith('/read/')) {
    return null;
  }
  return path === '/' ? '/reading' : internal;
}
