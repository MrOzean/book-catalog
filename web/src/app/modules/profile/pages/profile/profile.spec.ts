import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { CloseOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import type { users_User } from '@app/api/generated/models/users_User';
import { AuthStore } from '@app/services/auth/auth-store';
import { ProfilePage } from './profile';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const USER: users_User = {
  id: '11111111-1111-1111-1111-111111111111',
  login: 'reader',
  displayName: 'Plain Reader',
  role: 'reader',
  createdAt: '2026-11-01T10:00:00Z',
  updatedAt: '2026-11-01T10:00:00Z'
};

describe('ProfilePage', () => {
  async function setup(user: users_User | null = USER) {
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
        provideNzIcons([CloseOutline])
      ]
    }).compileComponents();

    if (user) {
      TestBed.inject(AuthStore).applyUser(user);
    }

    const fixture = TestBed.createComponent(ProfilePage);
    await fixture.whenStable();
    fixture.detectChanges();
    return fixture;
  }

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
});
