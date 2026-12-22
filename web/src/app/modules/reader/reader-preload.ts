import { Injectable, inject } from '@angular/core';

import { ComicsService } from '@app/api/generated/services/ComicsService';
import { PublicationsService } from '@app/api/generated/services/PublicationsService';
import type { catalog_ComicManifest } from '@app/api/generated/models/catalog_ComicManifest';
import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import { CacheGc } from '@app/services/books/cache-gc.service';
import { DownloadManager, type DownloadFileMeta } from '@app/services/books/download-manager.service';
import {
  StoragePolicyService,
  networkAllowsHeavyTransfer,
  preloadMaxBytes,
} from '@app/services/books/storage-policy';
import { NetworkStatus } from '@app/services/network-status.service';
import { ReadingStateService } from '@app/services/reading/reading.service';

interface ComicNeighbour {
  fileId: string;
  format?: string;
  size?: number;
}

/**
 * Фоновая предзагрузка следующего тома/выпуска после открытия читалки.
 * Решения принимает по политике хранения: раздельные флаги книг/комиксов,
 * потолок размера (монстры 500+ МБ не качаются фоном), безлимитная сеть,
 * «влезет ли после добровольного вытеснения». Провалы молча глотаются:
 * предзагрузка опциональна и не должна мешать чтению.
 */
@Injectable()
export class ReaderPreload {
  private readonly comics = inject(ComicsService);
  private readonly publications = inject(PublicationsService);
  private readonly downloads = inject(DownloadManager);
  private readonly cacheGc = inject(CacheGc);
  private readonly policy = inject(StoragePolicyService);
  private readonly network = inject(NetworkStatus);
  private readonly reading = inject(ReadingStateService);

  /** Предзагрузить следующий том серии книг. */
  async preloadNextBook(publicationId: string): Promise<void> {
    if (!this.allowed('books')) {
      return;
    }
    try {
      const next = await new Promise<catalog_Publication | null>((resolve, reject) => {
        this.publications.getApiV1PublicationsNextInSeries({ id: publicationId }).subscribe({
          next: (value) => resolve(value ?? null),
          error: reject,
        });
      });
      const file = next?.file;
      if (!next?.id || !file?.id || !file.format || file.availability === 'missing') {
        return;
      }
      await this.enqueue({
        publicationId: next.id,
        fileId: file.id,
        format: file.format,
        title: next.title,
        seriesName: next.seriesName,
        seriesNumber: next.seriesNumber,
        size: file.size,
      });
    } catch {
      // 204/404/сеть — предзагрузки не будет, чтение не затронуто.
    }
  }

  /** Предзагрузить следующий непрочитанный выпуск серии комиксов. */
  async preloadNextComic(fileId: string): Promise<void> {
    if (!this.allowed('comics')) {
      return;
    }
    try {
      const manifest = await this.comicManifest(fileId);
      const target: ComicNeighbour | null = manifest.nextUnreadFileId
        ? {
            fileId: manifest.nextUnreadFileId,
            format: manifest.nextFileFormat,
            size: manifest.nextUnreadFileSize,
          }
        : manifest.nextFileId
          ? {
              fileId: manifest.nextFileId,
              format: manifest.nextFileFormat,
              size: manifest.nextFileSize,
            }
          : null;
      if (!target?.fileId || !target.format) {
        return;
      }
      // publicationId следующего выпуска манифест текущего не знает —
      // дозапрашиваем его манифест (мелкий JSON), без него нет ссылки «Читать».
      const nextManifest = await this.comicManifest(target.fileId);
      if (!nextManifest.publicationId) {
        return;
      }
      await this.enqueue({
        publicationId: nextManifest.publicationId,
        fileId: target.fileId,
        format: target.format,
        title: nextManifest.title,
        size: target.size,
      });
    } catch {
      // Предзагрузка опциональна.
    }
  }

  private allowed(kind: 'books' | 'comics'): boolean {
    const policy = this.policy.snapshot();
    const enabled = kind === 'books' ? policy.booksPreloadNext : policy.comicsPreloadNext;
    if (!enabled || !this.reading.enabled() || !this.network.online()) {
      return false;
    }
    return !(policy.wifiOnlyHeavy && !networkAllowsHeavyTransfer());
  }

  private async enqueue(meta: DownloadFileMeta): Promise<void> {
    const size = meta.size ?? 0;
    const max = preloadMaxBytes(this.policy.snapshot());
    if (max > 0 && size > 0 && size > max) {
      // Монстр крупнее потолка: не качаем фоном (онлайн-поток или явный жест).
      return;
    }
    if (!(await this.cacheGc.canAccommodate(size))) {
      return;
    }
    await this.downloads.queueAuto(meta);
  }

  /** Манифест комикса (JSON; сгенерированный сервис для page-байтов не нужен). */
  private comicManifest(fileId: string): Promise<catalog_ComicManifest> {
    return new Promise((resolve, reject) => {
      this.comics.getApiV1ComicsManifest({ fileId }).subscribe({
        next: resolve,
        error: reject,
      });
    });
  }
}
