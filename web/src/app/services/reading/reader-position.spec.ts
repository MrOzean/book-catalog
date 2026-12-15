import { TestBed } from '@angular/core/testing';

import { AuthStore } from '@app/services/auth/auth-store';
import { createLocalCollection, resetLocalCollectionsForTests } from '@app/services/local-db';
import { cfiLocator } from './reader-locator';
import { ReaderPositionService } from './reader-position';
import type { PositionDoc } from './reader-position';

const USER_A = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'a',
  role: 'reader' as const,
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z',
};
const USER_B = { ...USER_A, id: '22222222-2222-2222-2222-222222222222', login: 'b' };

describe('ReaderPositionService', () => {
  let service: ReaderPositionService;
  let authStore: AuthStore;

  beforeEach(() => {
    resetLocalCollectionsForTests();
    TestBed.configureTestingModule({});
    service = TestBed.inject(ReaderPositionService);
    authStore = TestBed.inject(AuthStore);
    authStore.applyUser(USER_A);
  });

  it('returns null for an unknown book', async () => {
    expect(await service.positionOf('file-1')).toBeNull();
  });

  it('saves and loads a CFI position with a legacy compatibility field', async () => {
    const locator = cfiLocator('epubcfi(/6/2!/4/2)');
    await service.save('file-1', locator, 0.42);
    const position = await service.positionOf('file-1');
    expect(position).toMatchObject({ locator, fraction: 0.42 });
    expect(position?.updatedAt).toBeTruthy();

    const raw = await createLocalCollection<PositionDoc>('readerPositions').findOne(
      { id: `${USER_A.id}:file-1` },
      { async: true },
    );
    expect(raw).toMatchObject({ locator, cfi: locator['cfi'] });
  });

  it('round-trips a page locator and removes a stale legacy CFI', async () => {
    await service.save('file-1', cfiLocator('cfi-old'), 0.1);
    const locator = { type: 'page', page: 12, section: 'chapter-2.xhtml', total: 300 };
    await service.save('file-1', locator, 0.04);

    expect(await service.positionOf('file-1')).toMatchObject({ locator, fraction: 0.04 });
    const raw = await createLocalCollection<PositionDoc>('readerPositions').findOne(
      { id: `${USER_A.id}:file-1` },
      { async: true },
    );
    expect(raw?.locator).toEqual(locator);
    expect(raw?.cfi).toBeUndefined();
  });

  it('reads a legacy CFI document as a typed locator', async () => {
    const collection = createLocalCollection<PositionDoc>('readerPositions');
    await collection.insert({
      id: `${USER_A.id}:file-legacy`,
      userId: USER_A.id,
      fileId: 'file-legacy',
      cfi: 'legacy-cfi',
      fraction: 0.3,
      updatedAt: '2026-12-01T10:00:00.000Z',
      deviceId: 'old-device',
    });

    expect(await service.positionOf('file-legacy')).toEqual({
      locator: { type: 'cfi', cfi: 'legacy-cfi' },
      fraction: 0.3,
      updatedAt: '2026-12-01T10:00:00.000Z',
    });
  });

  it('overwrites an existing position', async () => {
    await service.save('file-1', cfiLocator('cfi-1'), 0.1);
    await service.save('file-1', cfiLocator('cfi-2'), 0.9);
    expect((await service.positionOf('file-1'))?.locator).toEqual(cfiLocator('cfi-2'));
  });

  it('keeps the explicit LWW timestamp and dirty flag', async () => {
    const updatedAt = '2026-12-01T10:00:00.000Z';
    expect(
      (await service.save('file-1', cfiLocator('cfi'), 0.5, updatedAt, { dirty: true })).updatedAt,
    ).toBe(updatedAt);
    const raw = await createLocalCollection<PositionDoc>('readerPositions').findOne(
      { id: `${USER_A.id}:file-1` },
      { async: true },
    );
    expect(raw).toMatchObject({ updatedAt, dirty: true });
  });

  it('isolates positions between users', async () => {
    await service.save('file-1', cfiLocator('cfi-a'), 0.5);
    authStore.applyUser(USER_B);
    expect(await service.positionOf('file-1')).toBeNull();
    await service.save('file-1', cfiLocator('cfi-b'), 0.7);
    authStore.applyUser(USER_A);
    expect((await service.positionOf('file-1'))?.locator).toEqual(cfiLocator('cfi-a'));
  });
});
