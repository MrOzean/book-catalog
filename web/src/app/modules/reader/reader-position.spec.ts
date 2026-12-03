import { TestBed } from '@angular/core/testing';

import { AuthStore } from '@app/services/auth/auth-store';
import { ReaderPositionService } from './reader-position';

const USER_A = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'a',
  role: 'reader' as const,
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z'
};
const USER_B = { ...USER_A, id: '22222222-2222-2222-2222-222222222222', login: 'b' };

describe('ReaderPositionService', () => {
  let service: ReaderPositionService;
  let authStore: AuthStore;

  beforeEach(() => {
    TestBed.configureTestingModule({});
    service = TestBed.inject(ReaderPositionService);
    authStore = TestBed.inject(AuthStore);
    authStore.applyUser(USER_A);
  });

  it('returns null for an unknown book', async () => {
    expect(await service.positionOf('file-1')).toBeNull();
  });

  it('saves and loads a position', async () => {
    await service.save('file-1', 'epubcfi(/6/2!/4/2)', 0.42);
    const position = await service.positionOf('file-1');
    expect(position).toMatchObject({ cfi: 'epubcfi(/6/2!/4/2)', fraction: 0.42 });
    expect(position?.updatedAt).toBeTruthy();
  });

  it('overwrites an existing position', async () => {
    await service.save('file-1', 'cfi-1', 0.1);
    await service.save('file-1', 'cfi-2', 0.9);
    expect((await service.positionOf('file-1'))?.cfi).toBe('cfi-2');
  });

  it('isolates positions between users', async () => {
    await service.save('file-1', 'cfi-a', 0.5);
    authStore.applyUser(USER_B);
    expect(await service.positionOf('file-1')).toBeNull();
    await service.save('file-1', 'cfi-b', 0.7);
    authStore.applyUser(USER_A);
    expect((await service.positionOf('file-1'))?.cfi).toBe('cfi-a');
  });
});
