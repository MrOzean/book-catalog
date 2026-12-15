/** Таймаут асинхронного шага открытия с диагностикой имени шага. */
export class ReaderStepTimeoutError extends Error {}

export function withReaderTimeout<T>(promise: Promise<T>, ms: number, step: string): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  return Promise.race([
    promise.finally(() => clearTimeout(timer)),
    new Promise<never>((_, reject) => {
      timer = setTimeout(() => reject(new ReaderStepTimeoutError(`шаг «${step}» не завершился за ${ms} мс`)), ms);
    })
  ]);
}
