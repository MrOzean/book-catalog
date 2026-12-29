import { isReadableFormat, readerBackTarget, readerLink, readerReturnTo } from './readable-formats';

describe('readable formats facade', () => {
  it('uses the shared source allowlist', () => {
    expect(isReadableFormat('FB2')).toBe(true);
    expect(isReadableFormat('txt')).toBe(true);
    expect(isReadableFormat('md')).toBe(true);
    expect(isReadableFormat('pdf')).toBe(true);
    expect(isReadableFormat('cbz')).toBe(true);
    expect(isReadableFormat('cbr')).toBe(true);
    expect(isReadableFormat('djvu')).toBe(false);
  });

  it('builds a normalized reader link only for a supported source', () => {
    expect(readerLink('file-1', 'TXT', 'pub-1')).toEqual({
      commands: ['/read', 'file-1'],
      queryParams: { format: 'txt', publication: 'pub-1' }
    });
    expect(readerLink('file-1', 'pdf', 'pub-1')).toEqual({
      commands: ['/read', 'file-1'],
      queryParams: { format: 'pdf', publication: 'pub-1' }
    });
    expect(readerLink('file-1', 'djvu', 'pub-1')).toBeNull();
    expect(readerLink(undefined, 'fb2', 'pub-1')).toBeNull();
    expect(readerLink('file-1', 'fb2', undefined)).toBeNull();
  });

  it('adds a returnTo source to the reader link', () => {
    expect(readerLink('file-1', 'fb2', 'pub-1', '/reading?tab=history')).toEqual({
      commands: ['/read', 'file-1'],
      queryParams: {
        format: 'fb2',
        publication: 'pub-1',
        returnTo: '/reading?tab=history'
      }
    });
    expect(readerLink('file-1', 'fb2', 'pub-1', '/catalog/pub-1')?.queryParams).toEqual({
      format: 'fb2',
      publication: 'pub-1',
      returnTo: '/catalog/pub-1'
    });
  });

  it('redirects home to my reading and rejects reader/external return targets', () => {
    expect(readerReturnTo('/')).toBe('/reading');
    expect(readerReturnTo('/?foo=1')).toBe('/reading');
    expect(readerReturnTo('/reading?tab=downloads')).toBe('/reading?tab=downloads');
    expect(readerReturnTo('/read/file-1')).toBeNull();
    expect(readerReturnTo('/read')).toBeNull();
    expect(readerReturnTo('//evil.example/x')).toBeNull();
    expect(readerReturnTo('https://evil.example/')).toBeNull();
    expect(readerReturnTo('/\\evil')).toBeNull();
    expect(readerReturnTo(null)).toBeNull();
  });

  it('prefers the returnTo query param over the publication card fallback', () => {
    expect(readerBackTarget('/reading?tab=history', 'pub-1')).toBe('/reading?tab=history');
    expect(readerBackTarget('/', 'pub-1')).toBe('/reading');
    expect(readerBackTarget('/read/file-1', 'pub-1')).toEqual(['/catalog', 'pub-1']);
    expect(readerBackTarget(null, 'pub-1')).toEqual(['/catalog', 'pub-1']);
    expect(readerBackTarget(null, null)).toEqual(['/catalog']);
  });
});
