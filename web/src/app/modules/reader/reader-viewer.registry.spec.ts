import { TestBed } from '@angular/core/testing';

import { ReaderViewerRegistry, UnsupportedReaderFormatError } from './reader-viewer.registry';

describe('ReaderViewerRegistry', () => {
  let registry: ReaderViewerRegistry;

  beforeEach(() => {
    TestBed.configureTestingModule({ providers: [ReaderViewerRegistry] });
    registry = TestBed.inject(ReaderViewerRegistry);
  });

  it('creates a fresh Foliate viewer for fb2 and epub', async () => {
    const first = await registry.create('fb2');
    const second = await registry.create('epub');

    expect(first).not.toBe(second);
    expect(first.capabilities).toMatchObject({ typography: true, textAnnotations: true, footnotes: true, search: true });
    expect(first.textAnnotations).toBeDefined();
    first.destroy();
    second.destroy();
  });

  it('rejects a format without a registered viewer', async () => {
    await expect(registry.create('pdf')).rejects.toBeInstanceOf(UnsupportedReaderFormatError);
    await expect(registry.create('cbz')).rejects.toMatchObject({ format: 'cbz' });
  });
});
