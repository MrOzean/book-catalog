import { TestBed } from '@angular/core/testing';

import {
  DEVICE_ID_STORAGE_KEY,
  DeviceService,
  detectDeviceName,
  detectFormFactor
} from './device.service';

const UA = {
  chromeWindows:
    'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36',
  edgeWindows:
    'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36 Edg/126.0.0.0',
  yandexWindows:
    'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 YaBrowser/24.4.0.0 Safari/537.36',
  firefoxLinux: 'Mozilla/5.0 (X11; Linux x86_64; rv:127.0) Gecko/20100101 Firefox/127.0',
  safariMac:
    'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15',
  safariIphone:
    'Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1',
  chromeAndroidPhone:
    'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36',
  chromeAndroidTablet:
    'Mozilla/5.0 (Linux; Android 14; SM-X710) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36',
  // iPadOS 13+ притворяется macOS: отличается только тачем.
  ipadAsMac:
    'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Safari/605.1.15'
};

describe('detectDeviceName', () => {
  it.each([
    [UA.chromeWindows, false, 'Chrome · Windows'],
    [UA.edgeWindows, false, 'Edge · Windows'],
    [UA.yandexWindows, false, 'Yandex Browser · Windows'],
    [UA.firefoxLinux, false, 'Firefox · Linux'],
    [UA.safariMac, false, 'Safari · macOS'],
    [UA.safariIphone, true, 'Safari · iPhone'],
    [UA.chromeAndroidPhone, true, 'Chrome · Android'],
    [UA.ipadAsMac, true, 'Safari · iPad']
  ])('detects "%s" (touch=%s) as %s', (ua, touch, expected) => {
    expect(detectDeviceName(ua, touch)).toBe(expected);
  });

  it('falls back to a locale-neutral generic name for unknown UA', () => {
    expect(detectDeviceName('SomeBot/1.0', false)).toBe('Browser');
  });
});

describe('detectFormFactor', () => {
  it.each([
    [UA.chromeWindows, false, 'desktop'],
    [UA.safariMac, false, 'desktop'],
    [UA.safariIphone, true, 'mobile'],
    [UA.chromeAndroidPhone, true, 'mobile'],
    [UA.chromeAndroidTablet, true, 'tablet'],
    [UA.ipadAsMac, true, 'tablet']
  ])('detects "%s" (touch=%s) as %s', (ua, touch, expected) => {
    expect(detectFormFactor(ua, touch)).toBe(expected);
  });
});

describe('DeviceService', () => {
  // В тестовом окружении localStorage может отсутствовать — стабим in-memory.
  let stored: Map<string, string>;

  beforeEach(() => {
    stored = new Map();
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => stored.get(key) ?? null,
      setItem: (key: string, value: string) => void stored.set(key, value),
      removeItem: (key: string) => void stored.delete(key),
      clear: () => stored.clear(),
      key: () => null,
      length: 0
    } satisfies Storage);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('generates a stable device id and reuses it', () => {
    const first = TestBed.inject(DeviceService).id;
    expect(first).toMatch(/^[0-9a-f-]{36}$/);
    expect(stored.get(DEVICE_ID_STORAGE_KEY)).toBe(first);

    TestBed.resetTestingModule();
    expect(TestBed.inject(DeviceService).id).toBe(first);
  });

  it('works without localStorage (new id per instance)', () => {
    vi.stubGlobal('localStorage', undefined);
    const first = TestBed.inject(DeviceService).id;
    expect(first).toMatch(/^[0-9a-f-]{36}$/);

    TestBed.resetTestingModule();
    expect(TestBed.inject(DeviceService).id).not.toBe(first);
  });

  it('exposes a human-readable name', () => {
    const device = TestBed.inject(DeviceService);
    expect(device.name).toBeTruthy();
    expect(['desktop', 'mobile', 'tablet']).toContain(device.formFactor);
  });
});
