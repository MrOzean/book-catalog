import { metadataText } from './book-metadata';

describe('metadataText', () => {
  it('returns empty string for nullish values', () => {
    expect(metadataText(null)).toBe('');
    expect(metadataText(undefined)).toBe('');
    expect(metadataText('')).toBe('');
  });

  it('passes strings through', () => {
    expect(metadataText('Война и мир')).toBe('Война и мир');
  });

  it('joins contributor arrays by name', () => {
    expect(metadataText([{ name: 'Лев Толстой', sortAs: 'Толстой, Лев' }, { name: 'А. П. Шкуратов' }])).toBe(
      'Лев Толстой, А. П. Шкуратов'
    );
  });

  it('takes the first non-empty value of a language map (EPUB title)', () => {
    expect(metadataText({ ru: 'Мастер и Маргарита', en: '' })).toBe('Мастер и Маргарита');
  });

  it('skips empty array items', () => {
    expect(metadataText([null, { name: 'Автор' }, ''])).toBe('Автор');
  });
});
