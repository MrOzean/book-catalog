import { isBookSourceFormat, resolveBookSource } from './book-source-resolver';

describe('book source resolver', () => {
  it('resolves direct FB2 and EPUB sources without conversion', () => {
    expect(resolveBookSource('file-1', 'FB2')).toEqual({
      fileId: 'file-1',
      sourceFormat: 'fb2',
      localFormat: 'fb2',
      downloadUrl: '/api/v1/publications/file?fileId=file-1&format=fb2',
      opfsFormat: 'fb2',
    });
    expect(resolveBookSource('file-2', ' epub ')).toMatchObject({
      sourceFormat: 'epub',
      localFormat: 'epub',
      opfsFormat: 'epub',
      downloadUrl: '/api/v1/publications/file?fileId=file-2&format=epub',
    });
  });

  it.each(['txt', 'md'])('converts %s to FB2 for download, OPFS and the reader', (format) => {
    expect(resolveBookSource('file-1', format)).toEqual({
      fileId: 'file-1',
      sourceFormat: format,
      localFormat: 'fb2',
      convert: 'fb2',
      downloadUrl: `/api/v1/publications/file?fileId=file-1&format=${format}&convert=fb2`,
      opfsFormat: 'fb2',
    });
  });

  it('does not guess unsupported sources or an empty file id', () => {
    for (const format of ['pdf', 'cbz', 'djvu', 'mobi', '']) {
      expect(resolveBookSource('file-1', format)).toBeNull();
    }
    expect(resolveBookSource('', 'fb2')).toBeNull();
  });

  it('checks the readable source allowlist independently of a file', () => {
    expect(isBookSourceFormat('fb2')).toBe(true);
    expect(isBookSourceFormat(' EPUB ')).toBe(true);
    expect(isBookSourceFormat('txt')).toBe(true);
    expect(isBookSourceFormat('md')).toBe(true);
    expect(isBookSourceFormat('pdf')).toBe(false);
    expect(isBookSourceFormat('cbz')).toBe(false);
    expect(isBookSourceFormat('djvu')).toBe(false);
    expect(isBookSourceFormat()).toBe(false);
    expect(isBookSourceFormat(null)).toBe(false);
  });
});
