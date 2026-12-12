import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { OpenAPI } from '@app/api/generated';
import { AuthStore } from '@app/services/auth/auth-store';
import { ReaderAnnotationsStore, newLocalId } from './reader-annotations';
import { toLocator } from '@app/services/reading/reading.service';

const tick = async (): Promise<void> => {
  for (let i = 0; i < 4; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

const USER_A = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'a',
  role: 'reader' as const,
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z'
};
const USER_B = { ...USER_A, id: '22222222-2222-2222-2222-222222222222', login: 'b' };

describe('ReaderAnnotationsStore', () => {
  let store: ReaderAnnotationsStore;
  let http: HttpTestingController;
  let authStore: AuthStore;

  beforeEach(() => {
    OpenAPI.BASE = '';
    TestBed.configureTestingModule({
      providers: [provideHttpClient(), provideHttpClientTesting()]
    });
    store = TestBed.inject(ReaderAnnotationsStore);
    http = TestBed.inject(HttpTestingController);
    authStore = TestBed.inject(AuthStore);
    authStore.state.set('authenticated');
    authStore.applyUser(USER_A);
  });

  it('generates valid unique local UUIDs', () => {
    const a = newLocalId();
    const b = newLocalId();
    expect(a).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
    expect(a).not.toBe(b);
  });

  it('queues an offline create, syncs it later and upgrades a highlight to a note', async () => {
    const doc = await store.create({ fileId: 'file-1', kind: 'highlight', locator: toLocator('/6/2'), color: '#ffcc00', excerpt: 'текст' });
    expect(doc?.synced).toBe(false);
    await tick();

    const post = http.expectOne('/api/v1/reading/annotations');
    post.flush({
      annotation: {
        id: 'srv-1',
        fileId: 'file-1',
        kind: 'highlight',
        locator: { type: 'cfi', cfi: '/6/2' },
        color: '#ffcc00',
        excerpt: 'текст',
        createdAt: '2026-12-09T10:00:00.000Z',
        updatedAt: '2026-12-09T10:00:00.000Z'
      }
    });
    await tick();
    expect((await store.listLocal('file-1')).map((item) => item.id)).toEqual(['srv-1']);

    // Добавление текста к выделению локально делает его заметкой.
    const updated = await store.update('srv-1', { body: 'комментарий' });
    expect(updated?.kind).toBe('note');
    await tick();
    const patch = http.expectOne('/api/v1/reading/annotations');
    expect(JSON.parse(patch.request.body as string)).toMatchObject({ annotationId: 'srv-1', body: 'комментарий' });
    patch.flush({
      annotation: {
        id: 'srv-1',
        fileId: 'file-1',
        kind: 'note',
        locator: { type: 'cfi', cfi: '/6/2' },
        color: '#ffcc00',
        body: 'комментарий',
        version: 2,
        createdAt: '2026-12-09T10:00:00.000Z',
        updatedAt: '2026-12-09T10:05:00.000Z'
      }
    });
    await tick();
    expect((await store.listLocal('file-1'))[0]).toMatchObject({ kind: 'note', body: 'комментарий', dirty: false });
  });

  it('keeps offline edits when the server is unreachable and isolates users', async () => {
    const pending = store.reconcile('file-1');
    await tick();
    http.expectOne((req) => req.url.startsWith('/api/v1/reading/annotations')).flush({ error: 'offline' }, { status: 0, statusText: 'Offline' });
    expect(await pending).toEqual([]);

    await store.create({ fileId: 'file-1', kind: 'bookmark', locator: toLocator('/6/4'), excerpt: 'метка' });
    await tick();
    http.expectOne('/api/v1/reading/annotations').flush({ error: 'offline' }, { status: 0, statusText: 'Offline' });
    await tick();

    authStore.applyUser(USER_B);
    expect(await store.listLocal('file-1')).toEqual([]);
    authStore.applyUser(USER_A);
    const restored = await store.listLocal('file-1');
    expect(restored).toHaveLength(1);
    expect(restored[0].dirty).toBe(true);
  });
});
