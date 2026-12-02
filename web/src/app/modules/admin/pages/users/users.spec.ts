import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CloseOutline,
  ColumnHeightOutline,
  DeleteOutline,
  KeyOutline,
  LinkOutline,
  PlusOutline,
  ReloadOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import type { users_User } from '@app/api/generated/models/users_User';
import { AdminUsersPage } from './users';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const ADMIN: users_User = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'admin',
  role: 'admin',
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z'
};

const READER: users_User = {
  id: '22222222-2222-2222-2222-222222222222',
  login: 'reader',
  displayName: 'Plain Reader',
  role: 'reader',
  createdAt: '2026-11-02T10:00:00Z',
  updatedAt: '2026-11-02T10:00:00Z'
};

const OIDC_READER: users_User = {
  id: '33333333-3333-3333-3333-333333333333',
  login: 'oidc-reader',
  role: 'reader',
  identities: [
    { issuer: 'https://idp.example.com', subject: 'subject-1', createdAt: '2026-11-03T10:00:00Z' }
  ],
  createdAt: '2026-11-03T10:00:00Z',
  updatedAt: '2026-11-03T10:00:00Z'
};

describe('AdminUsersPage', () => {
  async function setup() {
    OpenAPI.BASE = '';

    await TestBed.configureTestingModule({
      imports: [
        AdminUsersPage,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzIcons([
          CloseOutline,
          ColumnHeightOutline,
          DeleteOutline,
          KeyOutline,
          LinkOutline,
          PlusOutline,
          ReloadOutline
        ])
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(AdminUsersPage);
    await fixture.whenStable();
    return fixture;
  }

  function flushUsers(http: HttpTestingController, items: users_User[] = [ADMIN, READER]): void {
    http.expectOne((r) => r.url === '/api/v1/users' && r.method === 'GET').flush({ items });
  }

  it('loads users into the table', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    flushUsers(http);
    await tick();
    fixture.detectChanges();

    expect(fixture.componentInstance['users']()).toEqual([ADMIN, READER]);
    const cell = (fixture.nativeElement as HTMLElement).querySelector('tbody td');
    expect(cell?.textContent).toContain('admin');
    http.verify();
  });

  it('creates a user and reloads the list', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    await tick();
    flushUsers(http, []);
    await tick();

    const page = fixture.componentInstance;
    page['openCreate']();
    page['createForm'].login = 'newbie';
    page['createForm'].password = 'newbie password';
    page['createForm'].displayName = 'New Bee';
    page['createForm'].role = 'reader';

    page['create']();
    await tick();
    const create = http.expectOne((r) => r.url === '/api/v1/users' && r.method === 'POST');
    expect(JSON.parse(create.request.body as string)).toEqual({
      login: 'newbie',
      password: 'newbie password',
      displayName: 'New Bee',
      role: 'reader'
    });
    create.flush(READER, { status: 201, statusText: 'Created' });
    await tick();

    expect(page['createOpen']()).toBe(false);
    flushUsers(http);
    await tick();
    expect(page['users']()).toEqual([ADMIN, READER]);
    http.verify();
  });

  it('shows a server error when login is taken', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    await tick();
    flushUsers(http, []);
    await tick();

    const page = fixture.componentInstance;
    page['openCreate']();
    page['createForm'].login = 'admin';
    page['createForm'].password = 'admin password';
    page['create']();

    await tick();
    http
      .expectOne((r) => r.url === '/api/v1/users' && r.method === 'POST')
      .flush({ error: 'login is already taken' }, { status: 409, statusText: 'Conflict' });
    await tick();

    expect(page['createError']()).toBe('login is already taken');
    expect(page['createOpen']()).toBe(true);
    http.verify();
  });

  it('changes a role', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    await tick();
    flushUsers(http);
    await tick();

    fixture.componentInstance['changeRole'](READER, 'admin');
    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/users/role' && r.method === 'POST');
    expect(JSON.parse(request.request.body as string)).toEqual({
      userId: READER.id,
      role: 'admin'
    });
    request.flush({ ok: true });
    await tick();

    expect(fixture.componentInstance['users']().find((u) => u.id === READER.id)?.role).toBe('admin');
    http.verify();
  });

  it('sets a new password for a user', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    await tick();
    flushUsers(http);
    await tick();

    const page = fixture.componentInstance;
    page['openPassword'](READER);
    page['newPassword'] = 'brand new password';
    page['savePassword']();

    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/users/password' && r.method === 'POST');
    expect(JSON.parse(request.request.body as string)).toEqual({
      userId: READER.id,
      password: 'brand new password'
    });
    request.flush({ ok: true });
    await tick();

    expect(page['passwordUser']()).toBeNull();
    http.verify();
  });

  it('relinks an OIDC identity to another user', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    await tick();
    flushUsers(http, [ADMIN, OIDC_READER]);
    await tick();

    const page = fixture.componentInstance;
    page['openIdentities'](OIDC_READER);
    page['relinkTargetId'] = ADMIN.id!;
    page['relink'](OIDC_READER.identities![0]);

    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/users/oidc/relink' && r.method === 'POST');
    expect(JSON.parse(request.request.body as string)).toEqual({
      userId: ADMIN.id,
      issuer: 'https://idp.example.com',
      subject: 'subject-1'
    });
    request.flush({ ok: true });
    await tick();

    expect(page['identitiesUser']()).toBeNull();
    flushUsers(http, [ADMIN, { ...OIDC_READER, identities: [] }]);
    await tick();
    http.verify();
  });

  it('unlinks an OIDC identity and updates the open drawer', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    await tick();
    flushUsers(http, [ADMIN, OIDC_READER]);
    await tick();

    const page = fixture.componentInstance;
    page['openIdentities'](OIDC_READER);
    page['unlinkIdentity'](OIDC_READER.identities![0]);

    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/users/oidc/unlink' && r.method === 'POST');
    expect(JSON.parse(request.request.body as string)).toEqual({
      userId: OIDC_READER.id,
      issuer: 'https://idp.example.com',
      subject: 'subject-1'
    });
    request.flush({ ok: true });
    await tick();

    expect(page['identitiesUser']()?.identities).toEqual([]);
    flushUsers(http, [ADMIN, { ...OIDC_READER, identities: [] }]);
    await tick();
    http.verify();
  });

  it('deletes a user and removes the row', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    await tick();
    flushUsers(http);
    await tick();

    fixture.componentInstance['remove'](READER);
    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/users/delete' && r.method === 'POST');
    expect(JSON.parse(request.request.body as string)).toEqual({ userId: READER.id });
    request.flush({ ok: true });
    await tick();

    expect(fixture.componentInstance['users']()).toEqual([ADMIN]);
    http.verify();
  });
});
