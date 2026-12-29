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

  it.each(['cbr', 'cb7', 'zip', 'rar', '7z'])('converts comic %s to CBZ for OPFS and the comic viewer', (format) => {
    expect(resolveBookSource('file-1', format)).toEqual({
      fileId: 'file-1',
      sourceFormat: format,
      localFormat: 'cbz',
      convert: 'cbz',
      downloadUrl: `/api/v1/publications/file?fileId=file-1&format=${format}&convert=cbz`,
      opfsFormat: 'cbz',
    });
  });

  it('keeps CBZ unconverted', () => {
    expect(resolveBookSource('file-1', 'CBZ')).toEqual({
      fileId: 'file-1',
      sourceFormat: 'cbz',
      localFormat: 'cbz',
      downloadUrl: '/api/v1/publications/file?fileId=file-1&format=cbz',
      opfsFormat: 'cbz',
    });
  });

  it('keeps PDF unconverted for PdfViewer', () => {
    expect(resolveBookSource('f1', 'pdf')).toEqual({
      fileId: 'f1',
      sourceFormat: 'pdf',
      localFormat: 'pdf',
      downloadUrl: '/api/v1/publications/file?fileId=f1&format=pdf',
      opfsFormat: 'pdf',
    });
  });

  it('does not guess unsupported sources or an empty file id', () => {
    for (const format of ['djvu', 'mobi', '']) {
      expect(resolveBookSource('file-1', format)).toBeNull();
    }
    expect(resolveBookSource('', 'fb2')).toBeNull();
  });

  it('checks the readable source allowlist independently of a file', () => {
    expect(isBookSourceFormat('fb2')).toBe(true);
    expect(isBookSourceFormat(' EPUB ')).toBe(true);
    expect(isBookSourceFormat('txt')).toBe(true);
    expect(isBookSourceFormat('md')).toBe(true);
    expect(isBookSourceFormat('cbz')).toBe(true);
    expect(isBookSourceFormat('CBR')).toBe(true);
    expect(isBookSourceFormat('cb7')).toBe(true);
    expect(isBookSourceFormat('pdf')).toBe(true);
    expect(isBookSourceFormat('djvu')).toBe(false);
    expect(isBookSourceFormat('mobi')).toBe(false);
    expect(isBookSourceFormat()).toBe(false);
    expect(isBookSourceFormat(null)).toBe(false);
  });
});
