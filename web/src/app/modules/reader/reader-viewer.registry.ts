import { Injectable } from '@angular/core';

import type { ReaderViewer } from './reader-contract';

/** Формат известен каталогу, но для него ещё нет зарегистрированного viewer'а. */
export class UnsupportedReaderFormatError extends Error {
  constructor(readonly format: string) {
    super(`viewer для формата «${format}» не зарегистрирован`);
  }
}

/**
 * Создаёт viewer на одно открытие книги. Тяжёлые форматные реализации
 * подключаются только динамическим import'ом и не попадают в общий shell.
 */
@Injectable()
export class ReaderViewerRegistry {
  async create(localFormat: string): Promise<ReaderViewer> {
    switch (localFormat.toLowerCase()) {
      case 'fb2':
      case 'epub': {
        const { FoliateViewer } = await import('./viewers/foliate/foliate-viewer');
        return new FoliateViewer();
      }
      default:
        throw new UnsupportedReaderFormatError(localFormat);
    }
  }
}
