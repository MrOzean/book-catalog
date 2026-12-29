import { HttpClient } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';

import { TranslocoService } from '@jsverse/transloco';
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
  private readonly http = inject(HttpClient);
  private readonly transloco = inject(TranslocoService);

  async create(localFormat: string): Promise<ReaderViewer> {
    switch (localFormat.toLowerCase()) {
      case 'fb2':
      case 'epub': {
        const { FoliateViewer } = await import('./viewers/foliate/foliate-viewer');
        return new FoliateViewer();
      }
      case 'pdf': {
        const { PdfViewer } = await import('./viewers/pdf/pdf-viewer');
        return new PdfViewer({
          translate: (key, params) => this.transloco.translate(key, params)
        });
      }
      case 'cbz':
      case 'cbr':
      case 'cb7':
      case 'zip':
      case 'rar':
      case '7z': {
        const { ComicViewer } = await import('./viewers/comic/comic-viewer');
        return new ComicViewer({
          loadRemotePage: (fileId, page, signal) =>
            new Promise<Blob>((resolve, reject) => {
              const subscription = this.http
                .get('/api/v1/comics/page', {
                  params: { fileId, page: String(page) },
                  responseType: 'blob'
                })
                .subscribe({ next: resolve, error: reject });
              const abort = (): void => {
                subscription.unsubscribe();
                reject(new DOMException('page load aborted', 'AbortError'));
              };
              signal.addEventListener('abort', abort, { once: true });
              subscription.add(() => signal.removeEventListener('abort', abort));
            }),
          translate: (key, params) => this.transloco.translate(key, params)
        });
      }
      default:
        throw new UnsupportedReaderFormatError(localFormat);
    }
  }
}
