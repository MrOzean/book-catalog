import { TestBed } from '@angular/core/testing';

import {
  DEFAULT_STORAGE_POLICY,
  StoragePolicyService,
  autoCacheLimitBytes,
  evictionGraceMs,
  networkAllowsHeavyTransfer,
  preloadMaxBytes,
} from './storage-policy';

describe('StoragePolicyService', () => {
  let storage: Map<string, string>;

  beforeEach(() => {
    storage = new Map();
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => void storage.set(key, value),
      removeItem: (key: string) => void storage.delete(key),
      clear: () => storage.clear(),
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('starts with defaults when nothing is stored', () => {
    TestBed.resetTestingModule();
    const service = TestBed.inject(StoragePolicyService);
    expect(service.snapshot()).toEqual(DEFAULT_STORAGE_POLICY);
  });

  it('migrates the legacy autoDownloadOnRead flag into booksAutoSave', () => {
    storage.set('bookcatalog.reading.autoDownloadOnRead', 'true');
    TestBed.resetTestingModule();
    const service = TestBed.inject(StoragePolicyService);
    expect(service.snapshot().booksAutoSave).toBe(true);
    // Миграция одноразовая: ключ удалён.
    expect(storage.get('bookcatalog.reading.autoDownloadOnRead')).toBeUndefined();
    TestBed.resetTestingModule();
    const reloaded = TestBed.inject(StoragePolicyService);
    expect(reloaded.snapshot().booksAutoSave).toBe(true);
  });

  it('persists updates and clamps numeric fields to non-negative', () => {
    TestBed.resetTestingModule();
    const service = TestBed.inject(StoragePolicyService);
    service.update({ comicsPreloadNext: true, autoCacheLimitComicsMb: -5, evictionGraceDays: 2.7 });
    expect(service.snapshot().comicsPreloadNext).toBe(true);
    expect(service.snapshot().autoCacheLimitComicsMb).toBe(0);
    expect(service.snapshot().evictionGraceDays).toBe(2);
    TestBed.resetTestingModule();
    expect(TestBed.inject(StoragePolicyService).snapshot().comicsPreloadNext).toBe(true);
  });

  it('derives limit helpers', () => {
    expect(autoCacheLimitBytes({ ...DEFAULT_STORAGE_POLICY, autoCacheLimitComicsMb: 2 }, 'comics')).toBe(2 * 1024 * 1024);
    expect(autoCacheLimitBytes(DEFAULT_STORAGE_POLICY, 'books')).toBe(0);
    expect(preloadMaxBytes({ ...DEFAULT_STORAGE_POLICY, preloadMaxSizeMb: 150 })).toBe(150 * 1024 * 1024);
    expect(preloadMaxBytes({ ...DEFAULT_STORAGE_POLICY, preloadMaxSizeMb: 0 })).toBe(0);
    expect(evictionGraceMs({ ...DEFAULT_STORAGE_POLICY, evictionGraceDays: 3 })).toBe(3 * 24 * 60 * 60 * 1000);
  });
});

describe('networkAllowsHeavyTransfer', () => {
  const original = (navigator as Navigator & { connection?: unknown }).connection;

  afterEach(() => {
    (navigator as Navigator & { connection?: unknown }).connection = original;
  });

  it('allows when the API is missing or the connection is unknown', () => {
    (navigator as Navigator & { connection?: unknown }).connection = undefined;
    expect(networkAllowsHeavyTransfer()).toBe(true);
  });

  it('blocks on data saver and slow networks', () => {
    (navigator as Navigator & { connection?: unknown }).connection = { saveData: true };
    expect(networkAllowsHeavyTransfer()).toBe(false);
    (navigator as Navigator & { connection?: unknown }).connection = { effectiveType: '2g' };
    expect(networkAllowsHeavyTransfer()).toBe(false);
    (navigator as Navigator & { connection?: unknown }).connection = { effectiveType: '3g' };
    expect(networkAllowsHeavyTransfer()).toBe(true);
  });

  it('blocks metered connection types when reported', () => {
    (navigator as Navigator & { connection?: unknown }).connection = { type: 'cellular' };
    expect(networkAllowsHeavyTransfer()).toBe(false);
    (navigator as Navigator & { connection?: unknown }).connection = { type: 'wifi' };
    expect(networkAllowsHeavyTransfer()).toBe(true);
  });
});
