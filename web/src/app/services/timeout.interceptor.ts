import { HttpInterceptorFn } from '@angular/common/http';
import { timeout } from 'rxjs';

/**
 * Клиентский backstop-таймаут API-запросов.
 *
 * Сервер ограничивает JSON API своим дедлайном (BOOKCATALOG_API_TIMEOUT,
 * по умолчанию 30 с) и отвечает 503; клиентский таймаут чуть больше и
 * страхует от ситуаций, когда ответ вообще не приходит (зависший прокси,
 * потерянное соединение): вместо бесконечного спиннера компонент получает
 * ошибку и показывает своё error-состояние.
 *
 * Обложки (тоже /api/) ограничиваются тем же таймаутом: если сервер не
 * успел извлечь обложку, карточка показывает плейсхолдер, а извлечение
 * на сервере дорабатывает и наполняет кэш для следующего показа.
 */
export const API_REQUEST_TIMEOUT_MS = 45_000;

/** Применяет API_REQUEST_TIMEOUT_MS к запросам /api/; прочие URL не трогает. */
export const timeoutInterceptor: HttpInterceptorFn = (req, next) => {
  if (!req.url.startsWith('/api/')) {
    return next(req);
  }
  return next(req).pipe(timeout(API_REQUEST_TIMEOUT_MS));
};
