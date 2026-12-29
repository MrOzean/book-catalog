import { DEFAULT_PUBLICATION_FILTERS, applyPublicationFilterPatch } from './publication-filters';

describe('applyPublicationFilterPatch', () => {
  it('maps singular query-param keys to model fields and clears on null', () => {
    const withValues = applyPublicationFilterPatch(DEFAULT_PUBLICATION_FILTERS, {
      libraryId: ['lib-1'],
      format: ['fb2', 'epub', 'pdf', 'mobi', 'djvu'],
      language: ['ru'],
      author: ['Лем'],
      genre: ['sf'],
      readingStatus: ['want', 'DONE', 'unknown'],
      availability: 'missing',
    });
    expect(withValues.libraryIds).toEqual(['lib-1']);
    expect(withValues.formats).toEqual(['fb2', 'epub', 'pdf']);
    expect(withValues.languages).toEqual(['ru']);
    expect(withValues.authors).toEqual(['Лем']);
    expect(withValues.genres).toEqual(['sf']);
    expect(withValues.readingStatuses).toEqual(['want', 'done']);
    expect(withValues.availability).toBe('missing');

    const cleared = applyPublicationFilterPatch(withValues, {
      libraryId: null,
      format: null,
      language: null,
      availability: null,
      hideRead: null,
    });
    expect(cleared.libraryIds).toEqual([]);
    expect(cleared.formats).toEqual([]);
    expect(cleared.languages).toEqual([]);
    expect(cleared.availability).toBe('');
    expect(cleared.hideRead).toBe(false);
    // Не затронутые патчем поля сохраняются.
    expect(cleared.authors).toEqual(['Лем']);
  });

  it('clamps year and rating bounds to valid values', () => {
    const year = applyPublicationFilterPatch(DEFAULT_PUBLICATION_FILTERS, {
      yearMin: 1990,
      yearMax: 2000,
    });
    expect(year.yearMin).toBe(1990);
    expect(year.yearMax).toBe(2000);

    const rating = applyPublicationFilterPatch(DEFAULT_PUBLICATION_FILTERS, { ratingMin: 11 });
    expect(rating.ratingMin).toBe(0);
  });
});
