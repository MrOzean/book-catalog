import { ErrorHandler, Injectable } from '@angular/core';

/**
 * «ResizeObserver loop completed with undelivered notifications» и старое
 * «ResizeObserver loop limit exceeded» — штатные сигналы браузера о том, что
 * колбэк ResizeObserver вызвал повторный layout в том же кадре; браузер сам
 * откладывает уведомления на следующий кадр и продолжает работу. Пагинатор
 * читалки (foliate-js) законно меняет размеры внутри колбэка, поэтому в dev
 * эти события сыплются сотнями через provideBrowserGlobalErrorListeners и
 * топят реальные ошибки. Фильтруем только их, остальное — как обычно.
 */
const BENIGN_PATTERNS = ['ResizeObserver loop'];

export function isBenignError(error: unknown): boolean {
  const text =
    error instanceof Error
      ? `${error.message} ${error.cause instanceof Error ? error.cause.message : ''}`
      : String(error);
  return BENIGN_PATTERNS.some((pattern) => text.includes(pattern));
}

@Injectable()
export class AppErrorHandler extends ErrorHandler {
  override handleError(error: unknown): void {
    if (isBenignError(error)) {
      return;
    }
    super.handleError(error);
  }
}
