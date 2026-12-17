import { languageName } from './language-names';

describe('languageName', () => {
  const names = new Intl.DisplayNames(['ru'], { type: 'language' });

  it('uses Intl.DisplayNames when it knows the code', () => {
    expect(languageName(names, 'ru', 'ru')).toBe('русский');
    expect(languageName(names, 'de', 'en')).toBe('немецкий');
    const enNames = new Intl.DisplayNames(['en'], { type: 'language' });
    expect(languageName(enNames, 'de', 'en')).toBe('German');
  });

  it('falls back to the built-in map when DisplayNames is unavailable', () => {
    expect(languageName(null, 'ba', 'ru')).toBe('башкирский');
    expect(languageName(null, 'crh', 'en')).toBe('Crimean Tatar');
    expect(languageName(null, 'ce', 'ru')).toBe('чеченский');
  });

  it('falls back when DisplayNames returns the code itself (old ICU)', () => {
    const incomplete = { of: (code: string) => code } as unknown as Intl.DisplayNames;
    expect(languageName(incomplete, 'cu', 'ru')).toBe('церковнославянский');
    expect(languageName(incomplete, 'un', 'en')).toBe('unspecified');
  });

  it('returns the code for a completely unknown language', () => {
    expect(languageName(null, 'xx-unknown', 'ru')).toBe('xx-unknown');
  });

  it('does not throw on invalid language tags', () => {
    const throwing = {
      of: () => {
        throw new RangeError('invalid tag');
      }
    } as unknown as Intl.DisplayNames;
    expect(languageName(throwing, 'ba', 'en')).toBe('Bashkir');
    expect(languageName(throwing, 'zzz', 'en')).toBe('zzz');
  });
});
