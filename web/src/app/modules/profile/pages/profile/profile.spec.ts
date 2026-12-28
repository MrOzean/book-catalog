import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CloseOutline,
  CopyOutline,
  DisconnectOutline,
  EyeInvisibleOutline,
  EyeOutline,
  KeyOutline,
  LinkOutline,
  QrcodeOutline,
  ReloadOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import type { users_User } from '@app/api/generated/models/users_User';
import { AuthStore } from '@app/services/auth/auth-store';
import { ConfirmationPrefs } from '@app/services/confirmation-prefs';
import { ViewStateService } from '@app/services/navigation/view-state.service';
import { ReadingPrefs } from '@app/modules/reading/reading-prefs';
import { ProfilePage } from './profile';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const USER: users_User = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'reader',
  displayName: 'Plain Reader',
  role: 'reader',
  hasPassword: true,
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z'
};

const OIDC_USER: users_User = {
  ...USER,
  hasPassword: false,
  identities: [
    { issuer: 'https://idp.example.com', subject: 'subject-1', createdAt: '2026-11-01T10:00:00Z' }
  ]
};

describe('ProfilePage', () => {
  async function setup(
    user: users_User | null = USER,
    methods: {
      password?: boolean;
      oidc?: boolean;
      opds?: boolean;
      opdsPasswordPolicy?: string;
      kosync?: boolean;
      kosyncPasswordPolicy?: string;
    } = {
      password: true,
      oidc: true
    },
    credentials: Array<{ id: string; name: string; createdAt: string }> = [],
    kosyncCredentials: Array<{ id: string; name: string; createdAt: string }> = []
  ) {
    OpenAPI.BASE = '';

    await TestBed.configureTestingModule({
      imports: [
        ProfilePage,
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
          CopyOutline,
          DisconnectOutline,
          EyeInvisibleOutline,
          EyeOutline,
          KeyOutline,
          LinkOutline,
          QrcodeOutline,
          ReloadOutline
        ])
      ]
    }).compileComponents();

    if (user) {
      TestBed.inject(AuthStore).applyUser(user);
    }

    const fixture = TestBed.createComponent(ProfilePage);
    const http = TestBed.inject(HttpTestingController);
    await tick();
    http.expectOne('/api/v1/auth/methods').flush(methods);
    await tick();
    if (methods.opds && user && user.id !== '00000000-0000-0000-0000-000000000000') {
      http.expectOne('/api/v1/profile/opds-credentials').flush({ items: credentials });
    }
    if (methods.kosync && user && user.id !== '00000000-0000-0000-0000-000000000000') {
      http.expectOne('/api/v1/profile/kosync-credentials').flush({ items: kosyncCredentials });
    }
    await fixture.whenStable();
    fixture.detectChanges();
    return fixture;
  }

  it('updates the smart list results layout preference', async () => {
    const fixture = await setup();

    fixture.componentInstance['onSmartListsViewChange']('grid');

    expect(TestBed.inject(ReadingPrefs).smartListsView()).toBe('grid');
  });

  it('updates the comics view state mode independently from the book catalog', async () => {
    const fixture = await setup();
    const viewState = TestBed.inject(ViewStateService);

    fixture.componentInstance['onViewStateModeChange']('comics', 'menu');

    expect(viewState.modeFor('comics')).toBe('menu');
    expect(viewState.modeFor('catalog')).toBe('always');
  });

  it('shows account facts and the current display name', async () => {
    const fixture = await setup();
    const element = fixture.nativeElement as HTMLElement;

    expect(element.textContent).toContain('reader');
    expect(fixture.componentInstance['displayName']).toBe('Plain Reader');
  });

  it('saves a new display name and updates the store', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    const page = fixture.componentInstance;
    page['displayName'] = 'Renamed Reader';
    page['saveName']();

    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/profile' && r.method === 'PATCH');
    expect(JSON.parse(request.request.body as string)).toEqual({ displayName: 'Renamed Reader' });
    request.flush({ ...USER, displayName: 'Renamed Reader' });
    await tick();

    expect(TestBed.inject(AuthStore).user()?.displayName).toBe('Renamed Reader');
    http.verify();
  });

  it('changes the password and clears the form', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    const page = fixture.componentInstance;
    page['currentPassword'] = 'old password';
    page['newPassword'] = 'new password';
    page['confirmPassword'] = 'new password';
    page['changePassword']();

    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/profile/password' && r.method === 'POST');
    expect(JSON.parse(request.request.body as string)).toEqual({
      currentPassword: 'old password',
      newPassword: 'new password'
    });
    request.flush({ ok: true });
    await tick();
    // После смены пароля профиль перезагружается (hasPassword изменился).
    http.expectOne('/api/v1/auth/me').flush(USER);
    await tick();

    expect(page['currentPassword']).toBe('');
    expect(page['passwordError']()).toBe('');
    http.verify();
  });

  it('maps a wrong current password to a localized error', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    const page = fixture.componentInstance;
    page['currentPassword'] = 'wrong';
    page['newPassword'] = 'new password';
    page['confirmPassword'] = 'new password';
    page['changePassword']();

    await tick();
    http
      .expectOne((r) => r.url === '/api/v1/profile/password' && r.method === 'POST')
      .flush({ error: 'current password is incorrect' }, { status: 400, statusText: 'Bad Request' });
    await tick();

    expect(page['passwordError']()).toBe('profile.errorCurrentPassword');
    http.verify();
  });

  it('does not submit when passwords do not match', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    const page = fixture.componentInstance;
    page['currentPassword'] = 'old password';
    page['newPassword'] = 'new password';
    page['confirmPassword'] = 'different';
    page['changePassword']();

    await tick();
    http.expectNone((r) => r.url === '/api/v1/profile/password');
    http.verify();
  });

  it('shows an open-mode hint instead of forms for the synthetic user', async () => {
    const fixture = await setup({
      id: '00000000-0000-0000-0000-000000000000',
      login: 'open-mode',
      role: 'admin',
      createdAt: '2026-11-01T10:00:00Z',
      updatedAt: '2026-11-01T10:00:00Z'
    });
    const element = fixture.nativeElement as HTMLElement;

    expect(element.querySelector('form')).toBeNull();
    TestBed.inject(HttpTestingController).verify();
  });

  it('shows sign-in methods: password status and OIDC identities', async () => {
    const fixture = await setup(OIDC_USER);
    const element = fixture.nativeElement as HTMLElement;

    expect(element.querySelectorAll('.profile__method').length).toBe(2);
    expect(element.textContent).toContain('idp.example.com');
    expect(element.textContent).toContain('subject-1');
    // OIDC-only без пароля: предупреждение и форма установки первого пароля
    // без поля текущего пароля.
    expect(element.querySelector('input[name="currentPassword"]')).toBeNull();
  });

  it('sets the initial password without the current one for OIDC-only users', async () => {
    const fixture = await setup(OIDC_USER);
    const http = TestBed.inject(HttpTestingController);

    const page = fixture.componentInstance;
    page['newPassword'] = 'first password';
    page['confirmPassword'] = 'first password';
    expect(page['canChangePassword'](OIDC_USER)).toBe(true);
    page['changePassword']();

    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/profile/password' && r.method === 'POST');
    expect(JSON.parse(request.request.body as string)).toEqual({
      currentPassword: '',
      newPassword: 'first password'
    });
    request.flush({ ok: true });
    await tick();
    http.expectOne('/api/v1/auth/me').flush({ ...OIDC_USER, hasPassword: true });
    await tick();
    http.verify();
  });

  it('unlinks an OIDC identity and reloads the profile', async () => {
    const fixture = await setup({ ...OIDC_USER, hasPassword: true });
    const http = TestBed.inject(HttpTestingController);

    fixture.componentInstance['unlink'](OIDC_USER.identities![0]);

    await tick();
    const request = http.expectOne((r) => r.url === '/api/v1/profile/oidc/unlink' && r.method === 'POST');
    expect(JSON.parse(request.request.body as string)).toEqual({
      issuer: 'https://idp.example.com',
      subject: 'subject-1'
    });
    request.flush({ ok: true });
    await tick();
    http.expectOne('/api/v1/auth/me').flush({ ...OIDC_USER, hasPassword: true, identities: [] });
    await tick();
    http.verify();
  });

  it('disables unlink for the last sign-in method', async () => {
    const fixture = await setup(OIDC_USER);
    const element = fixture.nativeElement as HTMLElement;

    const button = element.querySelector<HTMLButtonElement>('.profile__method button');
    expect(button?.disabled).toBe(true);
  });

  it('creates and revokes named OPDS credentials', async () => {
    const fixture = await setup(
      USER,
      { password: true, oidc: false, opds: true, opdsPasswordPolicy: 'strict' },
      [{ id: '22222222-2222-2222-2222-222222222222', name: 'Old client', createdAt: '2026-11-01T10:00:00Z' }]
    );
    const http = TestBed.inject(HttpTestingController);
    const page = fixture.componentInstance;
    const element = fixture.nativeElement as HTMLElement;

    expect(element.textContent).toContain('/opds/');
    expect(element.textContent).toContain('/opds/v2/');
    expect(element.textContent).toContain('Old client');

    page['opdsName'] = 'KOReader';
    page['opdsPassword'] = 'opds secret';
    page['createOPDSCredential']();
    await tick();
    const create = http.expectOne((r) => r.url === '/api/v1/profile/opds-credentials' && r.method === 'POST');
    expect(JSON.parse(create.request.body as string)).toEqual({ name: 'KOReader', password: 'opds secret' });
    create.flush({ id: '33333333-3333-3333-3333-333333333333', name: 'KOReader', createdAt: '2026-12-01T10:00:00Z' });
    await tick();
    expect(page['opdsCredentials']().map((c) => c.name)).toEqual(['Old client', 'KOReader']);
    expect(page['opdsPassword']).toBe('');

    page['revokeOPDSCredential']({ id: '22222222-2222-2222-2222-222222222222', name: 'Old client' });
    await tick();
    const revoke = http.expectOne((r) => r.url === '/api/v1/profile/opds-credentials/delete' && r.method === 'POST');
    expect(JSON.parse(revoke.request.body as string)).toEqual({ credentialId: '22222222-2222-2222-2222-222222222222' });
    revoke.flush({ ok: true });
    await tick();
    expect(page['opdsCredentials']().map((c) => c.name)).toEqual(['KOReader']);
    http.verify();
  });

  it('creates and revokes named KOSync device passwords', async () => {
    const fixture = await setup(
      USER,
      { password: true, oidc: false, kosync: true, kosyncPasswordPolicy: 'standard' },
      [],
      [{ id: '22222222-2222-2222-2222-222222222222', name: 'Kindle Oasis', createdAt: '2026-11-01T10:00:00Z' }]
    );
    const http = TestBed.inject(HttpTestingController);
    const page = fixture.componentInstance;
    const element = fixture.nativeElement as HTMLElement;

    expect(element.textContent).toContain('/kosync');
    expect(element.textContent).toContain('Kindle Oasis');
    expect(page['kosyncAddress']().endsWith('/')).toBe(false);

    page['kosyncName'] = 'Kobo Clara';
    page['kosyncPassword'] = 'kosync secret pass';
    page['createKOSyncCredential']();
    await tick();
    const create = http.expectOne((r) => r.url === '/api/v1/profile/kosync-credentials' && r.method === 'POST');
    expect(JSON.parse(create.request.body as string)).toEqual({ name: 'Kobo Clara', password: 'kosync secret pass' });
    create.flush({ id: '33333333-3333-3333-3333-333333333333', name: 'Kobo Clara', createdAt: '2026-12-01T10:00:00Z' });
    await tick();
    expect(page['kosyncCredentials']().map((c) => c.name)).toEqual(['Kindle Oasis', 'Kobo Clara']);
    expect(page['kosyncPassword']).toBe('');

    page['revokeKOSyncCredential']({ id: '22222222-2222-2222-2222-222222222222', name: 'Kindle Oasis' });
    await tick();
    const revoke = http.expectOne((r) => r.url === '/api/v1/profile/kosync-credentials/delete' && r.method === 'POST');
    expect(JSON.parse(revoke.request.body as string)).toEqual({ credentialId: '22222222-2222-2222-2222-222222222222' });
    revoke.flush({ ok: true });
    await tick();
    expect(page['kosyncCredentials']().map((c) => c.name)).toEqual(['Kobo Clara']);
    http.verify();
  });

  it('shows KOSync server address in open mode without password forms', async () => {
    const fixture = await setup(
      {
        id: '00000000-0000-0000-0000-000000000000',
        login: 'open-mode',
        role: 'admin',
        createdAt: '2026-11-01T10:00:00Z',
        updatedAt: '2026-11-01T10:00:00Z'
      },
      { password: false, oidc: false, kosync: true }
    );
    const element = fixture.nativeElement as HTMLElement;
    expect(element.textContent).toContain('profile.kosyncOpenModeHint');
    expect(element.textContent).toContain('/kosync');
    expect(element.textContent).not.toContain('profile.kosyncCredentials');
    expect(element.querySelector('input[name="kosyncName"]')).toBeNull();
    expect(element.querySelector('input[name="kosyncPassword"]')).toBeNull();
    TestBed.inject(HttpTestingController).verify();
  });

  it('shows OPDS links and QR codes in open mode while hiding the password block', async () => {
    const fixture = await setup(
      {
        id: '00000000-0000-0000-0000-000000000000',
        login: 'open-mode',
        role: 'admin',
        createdAt: '2026-11-01T10:00:00Z',
        updatedAt: '2026-11-01T10:00:00Z'
      },
      { password: false, oidc: false, opds: true }
    );
    const element = fixture.nativeElement as HTMLElement;

    expect(element.textContent).toContain('profile.opdsOpenModeHint');
    expect(element.textContent).toContain('/opds/');
    expect(element.textContent).toContain('/opds/v2/');
    expect(element.textContent).not.toContain('profile.opdsCredentials');
    expect(element.querySelector('input[name="opdsName"]')).toBeNull();
    expect(element.querySelector('input[name="opdsPassword"]')).toBeNull();

    fixture.componentInstance['openOPDSQr']('v2');
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const modal = document.querySelector('.ant-modal');
    expect(modal?.textContent).toContain('profile.opdsQrTitle');
    expect(modal?.querySelector('nz-qrcode')).not.toBeNull();
    expect(modal?.querySelector('.profile__opds-qr-url')?.textContent).toContain('/opds/v2/');

    fixture.componentInstance['closeOPDSQr']();
    fixture.detectChanges();
    await tick();
    TestBed.inject(HttpTestingController).verify();
  });

  it('copies OPDS address, generates a password and toggles its visibility', async () => {
    const writeText = vi.fn(async () => undefined);
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true });
    const fixture = await setup(USER, { password: true, oidc: false, opds: true, opdsPasswordPolicy: 'strict' });
    const element = fixture.nativeElement as HTMLElement;
    const page = fixture.componentInstance;

    await page['copyOPDSAddress']('v1');
    expect(writeText).toHaveBeenCalledWith(page['opdsAddress']('v1'));

    const generateButtons = element.querySelectorAll<HTMLButtonElement>('.profile__opds-generators button');
    generateButtons[0]?.click();
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(page['opdsPassword']).toHaveLength(20);
    const passwordInput = element.querySelector('input[name="opdsPassword"]') as HTMLInputElement;
    expect(passwordInput.value).toBe(page['opdsPassword']);
    expect(passwordInput.type).toBe('text');

    generateButtons[1]?.click();
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(passwordInput.value).toBe(page['opdsPassword']);
    expect(passwordInput.value).toMatch(/^(?:[A-Z][a-z]+){7}[2-9]$/);

    const toggle = element.querySelector<HTMLElement>('bc-password-input[name="opdsPassword"] .ant-input-password-icon');
    toggle?.click();
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();
    expect(passwordInput.type).toBe('password');
    vi.unstubAllGlobals();
  });

  it('changes the confirmation presentation mode from the interface settings', async () => {
    const fixture = await setup();
    const prefs = TestBed.inject(ConfirmationPrefs);

    expect(prefs.mode()).toBe('auto');
    fixture.componentInstance['onConfirmationModeChange']('modal');
    expect(prefs.mode()).toBe('modal');
    fixture.componentInstance['onConfirmationModeChange']('popup');
    expect(prefs.mode()).toBe('popup');
  });
});
