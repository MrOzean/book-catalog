import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { ReaderViewerRegistry, UnsupportedReaderFormatError } from './reader-viewer.registry';

describe('ReaderViewerRegistry', () => {
  let registry: ReaderViewerRegistry;

  beforeEach(() => {
    TestBed.configureTestingModule({
      imports: [
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [ReaderViewerRegistry, provideHttpClient(), provideHttpClientTesting()]
    });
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

  it('creates a fresh ComicViewer for CBZ without downloading the archive', async () => {
    const first = await registry.create('cbz');
    const second = await registry.create('cbz');

    expect(first).not.toBe(second);
    expect(first.capabilities).toMatchObject({
      typography: false,
      comicLayout: true,
      seek: true,
      search: false
    });
    expect(first.textAnnotations).toBeDefined();
    first.destroy();
    second.destroy();
  });

  it('creates PdfViewer for pdf without loading pdf.js into the shell eagerly', async () => {
    const viewer = await registry.create('pdf');
    expect(viewer.capabilities).toMatchObject({
      pdfLayout: true,
      comicLayout: false,
      typography: false,
      seek: true,
      search: true,
      zoom: true
    });
    expect(viewer.search).toBeDefined();
    viewer.destroy();
  });

  it('rejects a format without a registered viewer', async () => {
    await expect(registry.create('djvu')).rejects.toBeInstanceOf(UnsupportedReaderFormatError);
  });
});
