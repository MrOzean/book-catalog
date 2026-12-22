import type { DownloadDoc } from '@app/services/books/download-manager.service';
import {
  normalizeOfflineText,
  offlineAuthorNames,
  offlineFilterResetPatch,
  offlineGenreCodes,
  offlineLanguageCodes,
  searchOfflineCatalog
} from './catalog-offline';
import { DEFAULT_CATALOG_QUERY } from './catalog-query';

function doc(overrides: Partial<DownloadDoc> = {}): DownloadDoc {
  return {
    id: 'user-1:file-1',
    userId: 'user-1',
    publicationId: 'pub-1',
    fileId: 'file-1',
    format: 'fb2',
    localFormat: 'fb2',
    title: 'Война и мир',
    authors: ['Лев Толстой'],
    language: 'ru',
    genres: ['fiction'],
    annotation: 'Роман-эпопея',
    state: 'ready',
    origin: 'explicit',
    kind: 'books',
    bytesTotal: 1024,
    bytesReceived: 1024,
    createdAt: '2026-12-01T10:00:00Z',
    updatedAt: '2026-12-01T10:00:00Z',
    ...overrides
  };
}

describe('offlineFilterResetPatch', () => {
  it('resets unsupported filters and keeps supported ones', () => {
    const patch = offlineFilterResetPatch({
      ...DEFAULT_CATALOG_QUERY,
      libraryIds: ['lib-1'],
      availability: 'missing',
      hideDuplicates: true,
      hideRead: true,
      series: ['Серия'],
      keywords: ['ключ'],
      isbns: ['123'],
      yearMin: 2000,
      yearMax: 2010,
      ratingMin: 8,
      formats: ['fb2'],
      authors: ['Толстой']
    });

    expect(patch).toEqual({
      libraryId: null,
      availability: null,
      hideDuplicates: null,
      hideRead: null,
      series: null,
      keyword: null,
      isbn: null,
      yearMin: null,
      yearMax: null,
      ratingMin: null
    });
  });

  it('returns null when nothing needs resetting', () => {
    expect(offlineFilterResetPatch({ ...DEFAULT_CATALOG_QUERY, q: 'толстой', genres: ['sf'] })).toBeNull();
  });
});

describe('searchOfflineCatalog', () => {
  const docs = [
    doc(),
    doc({
      id: 'user-1:file-2',
      fileId: 'file-2',
      publicationId: 'pub-2',
      format: 'epub',
      title: 'Мастер и Маргарита',
      authors: ['Михаил Булгаков'],
      language: 'ru',
      genres: ['fantasy'],
      annotation: 'Мистическая повесть',
      createdAt: '2026-12-02T10:00:00Z'
    }),
    doc({
      id: 'user-1:file-3',
      fileId: 'file-3',
      publicationId: 'pub-3',
      title: 'Властелин колец',
      authors: ['Джон Толкин'],
      language: 'en',
      genres: ['fantasy'],
      annotation: 'Фэнтези-трилогия',
      createdAt: '2026-12-03T10:00:00Z'
    }),
    doc({
      id: 'user-1:file-4',
      fileId: 'file-4',
      title: 'Недокачанная книга',
      state: 'failed'
    })
  ];

  it('searches only ready downloads by title, author and annotation with ё/е normalization', () => {
    const byTitle = searchOfflineCatalog(docs, { ...DEFAULT_CATALOG_QUERY, q: 'маргарита' }, { page: 1, pageSize: 24 });
    expect(byTitle.items.map((item) => item.title)).toEqual(['Мастер и Маргарита']);

    const byAuthor = searchOfflineCatalog(docs, { ...DEFAULT_CATALOG_QUERY, q: 'толкин' }, { page: 1, pageSize: 24 });
    expect(byAuthor.items.map((item) => item.title)).toEqual(['Властелин колец']);

    const byAnnotation = searchOfflineCatalog(docs, { ...DEFAULT_CATALOG_QUERY, q: 'эпопея' }, { page: 1, pageSize: 24 });
    expect(byAnnotation.items).toHaveLength(1);
  });

  it('applies format, language, author and genre filters as AND between groups and OR inside', () => {
    const result = searchOfflineCatalog(
      docs,
      {
        ...DEFAULT_CATALOG_QUERY,
        formats: ['epub', 'fb2'],
        languages: ['en', 'ru'],
        authors: ['Толстой', 'Толкин'],
        genres: ['fantasy']
      },
      { page: 1, pageSize: 24 }
    );
    // «Война и мир» отпадает по жанру, «Мастер и Маргарита» — по автору.
    expect(result.items.map((item) => item.title)).toEqual(['Властелин колец']);
  });

  it('sorts by title or relevance and paginates', () => {
    const sortedDesc = searchOfflineCatalog(
      docs,
      { ...DEFAULT_CATALOG_QUERY, sort: 'title', order: 'desc' },
      { page: 1, pageSize: 2 }
    );
    expect(sortedDesc.items.map((item) => item.title)).toEqual(['Мастер и Маргарита', 'Война и мир']);
    expect(sortedDesc.hasMore).toBe(true);

    const secondPage = searchOfflineCatalog(
      docs,
      { ...DEFAULT_CATALOG_QUERY, sort: 'title', order: 'desc' },
      { page: 2, pageSize: 2 }
    );
    expect(secondPage.items.map((item) => item.title)).toEqual(['Властелин колец']);
    expect(secondPage.hasMore).toBe(false);

    const relevant = searchOfflineCatalog(
      [doc({ title: 'Прочее о войне' }), doc({ title: 'Война и мир' })],
      { ...DEFAULT_CATALOG_QUERY, q: 'война', sort: 'relevance', order: 'desc' },
      { page: 1, pageSize: 24 }
    );
    expect(relevant.items[0].title).toBe('Война и мир');
  });

  it('collects facet values from ready downloads only', () => {
    expect(offlineLanguageCodes(docs)).toEqual(['en', 'ru']);
    expect([...offlineGenreCodes(docs)].sort()).toEqual(['fantasy', 'fiction']);
    expect(offlineAuthorNames(docs)).toEqual(['Джон Толкин', 'Лев Толстой', 'Михаил Булгаков']);
    expect(normalizeOfflineText('Ёжик')).toBe('ежик');
  });
});
