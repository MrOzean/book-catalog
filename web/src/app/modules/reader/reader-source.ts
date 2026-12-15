import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { Injectable, inject } from '@angular/core';
import { BookFileStore } from '@app/services/books/book-file-store';
import { resolveBookSource, type BookSourceDescriptor } from '@app/services/books/book-source-resolver';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { ReadingPrefs } from '@app/modules/reading/reading-prefs';
import type { ReaderSource } from './reader-contract';
import { withReaderTimeout } from './reader-async';

const OPFS_TIMEOUT_MS = 5_000;

/** Ошибка открытия с уже нормализованным состоянием для общего overlay. */
export class ReaderSourceError extends Error {
  constructor(
    readonly state: 'missing' | 'unsupported' | 'error' | 'offline',
    message: string,
    options?: { cause?: unknown }
  ) {
    super(message, options);
  }
}

/** OPFS/network-источник книги. Не знает ни о CFI, ни о конкретном viewer'е. */
@Injectable()
export class ReaderSourceService {
  private readonly http = inject(HttpClient);
  private readonly bookFiles = inject(BookFileStore);
  private readonly downloads = inject(DownloadManager);
  private readonly network = inject(NetworkStatus);
  private readonly readingPrefs = inject(ReadingPrefs);
  private readonly reading = inject(ReadingStateService);

  async load(
    fileId: string,
    sourceFormat: string,
    publicationId: string,
    signal: AbortSignal
  ): Promise<ReaderSource> {
    if (!fileId) {
      throw new ReaderSourceError('missing', 'не указан fileId');
    }
    const descriptor = resolveBookSource(fileId, sourceFormat);
    if (!descriptor) {
      throw new ReaderSourceError('unsupported', `формат «${sourceFormat}» не поддерживается`);
    }
    if (!descriptor.downloadUrl) {
      throw new ReaderSourceError('missing', 'не удалось построить URL файла');
    }

    // Зависший/недоступный OPFS не должен мешать открытию по сети.
    const cached = await withReaderTimeout(
      this.bookFiles.get(fileId, descriptor.opfsFormat),
      OPFS_TIMEOUT_MS,
      'чтение OPFS-кэша'
    ).catch(() => null);
    this.throwIfAborted(signal);
    if (cached) {
      return this.makeSource(descriptor, publicationId, cached);
    }
    if (!this.network.online()) {
      throw new ReaderSourceError('offline', 'файл отсутствует в OPFS, сеть недоступна');
    }

    let blob: Blob;
    try {
      blob = await this.fetchBlob(descriptor.downloadUrl, signal);
    } catch (error) {
      if (error instanceof ReaderSourceError) {
        throw error;
      }
      const status = error instanceof HttpErrorResponse ? error.status : 0;
      const state = status === 0 ? 'offline' : status === 404 || status === 410 ? 'missing' : 'error';
      throw new ReaderSourceError(state, 'не удалось скачать книгу', { cause: error });
    }
    this.throwIfAborted(signal);
    // Кэш пишется фоном: открытию книги он не нужен.
    void this.bookFiles.put(fileId, descriptor.opfsFormat, blob);
    return this.makeSource(descriptor, publicationId, blob);
  }

  /** Регистрирует уже скачанный blob при включённом autoDownloadOnRead. */
  registerOpened(source: ReaderSource, title: string): void {
    if (!this.readingPrefs.autoDownloadOnRead() || !this.reading.enabled()) {
      return;
    }
    void this.downloads.registerDownloaded(
      {
        publicationId: source.publicationId,
        fileId: source.fileId,
        format: source.localFormat,
        title
      },
      source.blob
    );
  }

  private makeSource(
    descriptor: BookSourceDescriptor,
    publicationId: string,
    blob: Blob
  ): ReaderSource {
    return {
      fileId: descriptor.fileId,
      publicationId,
      sourceFormat: descriptor.sourceFormat,
      localFormat: descriptor.localFormat,
      blob,
      // Имя файла важно: FB2 определяется по расширению, EPUB — по сигнатуре ZIP.
      file: new File([blob], `book.${descriptor.localFormat}`)
    };
  }

  private async fetchBlob(url: string, signal: AbortSignal): Promise<Blob> {
    this.throwIfAborted(signal);
    return new Promise<Blob>((resolve, reject) => {
      const subscription = this.http.get(url, { responseType: 'blob' }).subscribe({ next: resolve, error: reject });
      const abort = (): void => {
        subscription.unsubscribe();
        reject(new ReaderSourceError('error', 'открытие книги отменено'));
      };
      signal.addEventListener('abort', abort, { once: true });
      subscription.add(() => signal.removeEventListener('abort', abort));
    });
  }

  private throwIfAborted(signal: AbortSignal): void {
    if (signal.aborted) {
      throw new ReaderSourceError('error', 'открытие книги отменено');
    }
  }
}
