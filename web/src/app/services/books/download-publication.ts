import type { catalog_Publication } from '@app/api/generated/models/catalog_Publication';
import type { DownloadDoc } from './download-manager.service';

/**
 * Общий маппинг манифеста загрузки (DownloadDoc) в карточку публикации:
 * используется офлайн-каталогом, полками и офлайн-страницами комиксов.
 */
export function downloadToPublication(doc: DownloadDoc): catalog_Publication {
  return {
    id: doc.publicationId,
    title: doc.title,
    authors: (doc.authors ?? []).map((name) => ({ name })),
    language: doc.language,
    genres: doc.genres ?? [],
    annotation: doc.annotation,
    seriesName: doc.seriesName || undefined,
    seriesNumber: doc.seriesNumber || undefined,
    createdAt: doc.createdAt,
    file: {
      id: doc.fileId,
      format: doc.format,
      size: doc.bytesTotal,
      availability: 'available'
    }
  };
}
