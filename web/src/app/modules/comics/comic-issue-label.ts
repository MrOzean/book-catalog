import type { catalog_ComicSeriesIssue } from '@app/api/generated/models/catalog_ComicSeriesIssue';

export type ComicTranslateFn = (key: string, params?: Record<string, unknown>) => string;

/** Краткая подпись выпуска в порядке чтения: глава, номер или спецвыпуск. */
export function comicIssueLabel(issue: catalog_ComicSeriesIssue, translate: ComicTranslateFn): string {
  const meta = issue.publication?.comic;
  if (meta?.chapter) {
    return translate('comics.issue.chapter', { chapter: meta.chapter });
  }
  if (meta?.volume && meta.number) {
    return translate('comics.issue.volumeNumber', { volume: meta.volume, number: meta.number });
  }
  if (meta?.number) {
    return translate('comics.issue.number', { number: meta.number });
  }
  return issue.publication?.title || translate('comics.issue.untitled');
}
