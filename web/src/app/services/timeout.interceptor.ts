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

/**
 * Endpoint'ы вне клиентского таймаута — те же исключения, что у серверного
 * API-дедлайна (см. timeoutExemptPaths в httpserver): потоковая отдача
 * и тяжёлые аналитические выборки, которым медлительность свойственна
 * по устройству. Без исключения статистика большой библиотеки/тяжелые запросы обрываются
 *  клиентом раньше, чем сервер успевает их посчитать.
 */
const TIMEOUT_EXEMPT_URLS = [
  '/api/v1/publications/file',
  '/api/v1/publications/cover',
  '/api/v1/publications/resource',
  '/api/v1/libraries/stats',
  '/api/v1/libraries/publications',
  '/api/v1/sync/events'
];

/** Применяет API_REQUEST_TIMEOUT_MS к запросам /api/; прочие URL не трогает. */
export const timeoutInterceptor: HttpInterceptorFn = (req, next) => {
  if (!req.url.startsWith('/api/') || TIMEOUT_EXEMPT_URLS.some((url) => req.url.startsWith(url))) {
    return next(req);
  }
  return next(req).pipe(timeout(API_REQUEST_TIMEOUT_MS));
};
