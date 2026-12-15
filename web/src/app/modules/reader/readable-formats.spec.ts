import { isReadableFormat, readerLink } from './readable-formats';

describe('readable formats facade', () => {
  it('uses the shared source allowlist', () => {
    expect(isReadableFormat('FB2')).toBe(true);
    expect(isReadableFormat('txt')).toBe(true);
    expect(isReadableFormat('md')).toBe(true);
    expect(isReadableFormat('pdf')).toBe(false);
    expect(isReadableFormat('cbz')).toBe(false);
    expect(isReadableFormat('djvu')).toBe(false);
  });

  it('builds a normalized reader link only for a supported source', () => {
    expect(readerLink('file-1', 'TXT', 'pub-1')).toEqual({
      commands: ['/read', 'file-1'],
      queryParams: { format: 'txt', publication: 'pub-1' }
    });
    expect(readerLink('file-1', 'pdf', 'pub-1')).toBeNull();
    expect(readerLink(undefined, 'fb2', 'pub-1')).toBeNull();
    expect(readerLink('file-1', 'fb2', undefined)).toBeNull();
  });
});
