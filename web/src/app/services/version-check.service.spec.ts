import { TestBed } from '@angular/core/testing';

import {
  VERSION_CHECK_INTERVAL_MS,
  VersionCheckService,
  extractHashedAssets
} from './version-check.service';

const OWN_ASSETS = ['main-AAAAAAA1.js', 'styles-BBBBBBB2.css'];

function manifestResponse(assets: string[]): Response {
  return new Response(JSON.stringify({ assets }), { status: 200 });
}

/** Добавляет в head jsdom script/link-теги с хешированными именами — «свою» сборку. */
function mountOwnAssets(names: string[]): void {
  for (const name of names) {
    const element = name.endsWith('.css')
      ? Object.assign(document.createElement('link'), { rel: 'stylesheet', href: `/${name}` })
      : Object.assign(document.createElement('script'), { src: `/${name}` });
    element.dataset['testAsset'] = '';
    document.head.appendChild(element);
  }
}

function unmountOwnAssets(): void {
  for (const element of document.head.querySelectorAll('[data-test-asset]')) {
    element.remove();
  }
}

describe('VersionCheckService', () => {
  let service: VersionCheckService;
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
    service = TestBed.inject(VersionCheckService);
  });

  afterEach(() => {
    service.dismiss(); // гасит setTimeout-цепочку, если тест её запустил
    unmountOwnAssets();
    vi.unstubAllGlobals();
    vi.useRealTimers();
  });

  describe('extractHashedAssets', () => {
    it('should collect hashed js/css names and ignore everything else', () => {
      mountOwnAssets(['main-AAAAAAA1.js', 'styles-BBBBBBB2.css']);
      const plain = document.createElement('script');
      plain.src = '/i18n/loader.js';
      plain.dataset['testAsset'] = '';
      document.head.appendChild(plain);

      expect(extractHashedAssets(document)).toEqual(['main-AAAAAAA1.js', 'styles-BBBBBBB2.css']);
    });
  });

  describe('check', () => {
    it('should not report an update when assets match', async () => {
      mountOwnAssets(OWN_ASSETS);
      fetchMock.mockResolvedValue(manifestResponse([...OWN_ASSETS].reverse()));

      await service.check();

      expect(service.updateAvailable()).toBe(false);
      expect(fetchMock).toHaveBeenCalledWith('/version.json', { cache: 'no-store' });
    });

    it('should report an update when the server build differs', async () => {
      mountOwnAssets(OWN_ASSETS);
      fetchMock.mockResolvedValue(manifestResponse(['main-CCCCCCC3.js', 'styles-BBBBBBB2.css']));

      await service.check();

      expect(service.updateAvailable()).toBe(true);
    });

    it('should stay silent on HTTP errors, invalid JSON and network failures', async () => {
      mountOwnAssets(OWN_ASSETS);
      fetchMock.mockResolvedValueOnce(new Response('not found', { status: 404 }));
      await service.check();
      fetchMock.mockResolvedValueOnce(new Response('<html>spa fallback</html>', { status: 200 }));
      await service.check();
      fetchMock.mockRejectedValueOnce(new Error('offline'));
      await service.check();

      expect(service.updateAvailable()).toBe(false);
    });

    it('should not resurface after dismiss', async () => {
      mountOwnAssets(OWN_ASSETS);
      fetchMock.mockResolvedValue(manifestResponse(['main-CCCCCCC3.js']));

      await service.check();
      expect(service.updateAvailable()).toBe(true);

      service.dismiss();
      expect(service.updateAvailable()).toBe(false);

      await service.check();
      expect(service.updateAvailable()).toBe(false);
    });
  });

  describe('start', () => {
    it('should poll on the interval and stop after dismiss', async () => {
      vi.useFakeTimers();
      mountOwnAssets(OWN_ASSETS);
      fetchMock.mockResolvedValue(manifestResponse(OWN_ASSETS));

      service.start();
      expect(fetchMock).not.toHaveBeenCalled();

      await vi.advanceTimersByTimeAsync(VERSION_CHECK_INTERVAL_MS);
      expect(fetchMock).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(VERSION_CHECK_INTERVAL_MS);
      expect(fetchMock).toHaveBeenCalledTimes(2);

      service.dismiss();
      await vi.advanceTimersByTimeAsync(VERSION_CHECK_INTERVAL_MS);
      expect(fetchMock).toHaveBeenCalledTimes(2);
    });
  });
});
