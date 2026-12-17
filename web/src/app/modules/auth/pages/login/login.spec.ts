import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, convertToParamMap, provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { CloseOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { OpenAPI } from '@app/api/generated';
import { LoginPage } from './login';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('LoginPage', () => {
  async function setup(queryParams: Record<string, string> = {}) {
    OpenAPI.BASE = '';

    await TestBed.configureTestingModule({
      imports: [
        LoginPage,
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
        provideNzIcons([CloseOutline]),
        {
          provide: ActivatedRoute,
          useValue: { snapshot: { queryParamMap: convertToParamMap(queryParams) } }
        }
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(LoginPage);
    return fixture;
  }

  it('stays for a guest and hides the OIDC button when the provider is off', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne('/api/v1/auth/me').flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    http.expectOne('/api/v1/auth/methods').flush({ password: true, oidc: false });
    await tick();
    fixture.detectChanges();

    expect(fixture.componentInstance['oidcEnabled']()).toBe(false);
    expect((fixture.nativeElement as HTMLElement).querySelector('.login__oidc')).toBeNull();
    http.verify();
  });

  it('shows the OIDC button when the provider is configured', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);

    await tick();
    http.expectOne('/api/v1/auth/me').flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    http.expectOne('/api/v1/auth/methods').flush({ password: true, oidc: true });
    await tick();
    fixture.detectChanges();

    expect((fixture.nativeElement as HTMLElement).querySelector('.login__oidc')).not.toBeNull();
    http.verify();
  });

  it('redirects an authenticated user (including open mode) to returnUrl', async () => {
    const router = { navigateByUrl: vi.fn().mockResolvedValue(true) };
    OpenAPI.BASE = '';
    await TestBed.configureTestingModule({
      imports: [
        LoginPage,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzIcons([CloseOutline]),
        { provide: Router, useValue: router },
        {
          provide: ActivatedRoute,
          useValue: { snapshot: { queryParamMap: convertToParamMap({ returnUrl: '/catalog' }) } }
        }
      ]
    }).compileComponents();

    TestBed.createComponent(LoginPage);
    await tick();
    const http = TestBed.inject(HttpTestingController);
    http
      .expectOne('/api/v1/auth/me')
      .flush({ id: '00000000-0000-0000-0000-000000000000', login: 'open-mode', role: 'admin' });
    http.expectOne('/api/v1/auth/methods').flush({ password: true, oidc: false });
    await tick();

    expect(router.navigateByUrl).toHaveBeenCalledWith('/catalog');
    http.verify();
  });

  it('shows an error when the OIDC callback bounced back with ?error=oidc', async () => {
    const fixture = await setup({ error: 'oidc' });
    const http = TestBed.inject(HttpTestingController);

    expect(fixture.componentInstance['errorKey']()).toBe('login.errorOidc');

    await tick();
    http.expectOne('/api/v1/auth/me').flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    http.expectOne('/api/v1/auth/methods').flush({ password: true, oidc: true });
    await tick();
    http.verify();
  });

  it('restarts sync pull after a successful password login', async () => {
    const fixture = await setup();
    const http = TestBed.inject(HttpTestingController);
    await tick();
    http.expectOne('/api/v1/auth/me').flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    http.expectOne('/api/v1/auth/methods').flush({ password: true, oidc: false });
    await tick();

    fixture.componentInstance['login'] = 'reader';
    fixture.componentInstance['password'] = 'secret-pass';
    const submitting = fixture.componentInstance['submit']();
    await tick();
    http
      .expectOne('/api/v1/auth/login')
      .flush({ id: 'u1', login: 'reader', role: 'reader' });
    await tick();
    http
      .expectOne('/api/v1/auth/me')
      .flush({ id: 'u1', login: 'reader', role: 'reader' });
    await tick();
    http
      .expectOne((r) => r.url.startsWith('/api/v1/sync/pull'))
      .flush({ changes: [], nextCursor: 0, hasMore: false });
    await submitting;
    http.verify();
  });

  it('shows a linking hint when the OIDC login conflicts with an existing user', async () => {
    const fixture = await setup({ error: 'oidc_login_taken' });
    const http = TestBed.inject(HttpTestingController);

    expect(fixture.componentInstance['errorKey']()).toBe('login.errorOidcLoginTaken');

    await tick();
    http.expectOne('/api/v1/auth/me').flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    http.expectOne('/api/v1/auth/methods').flush({ password: true, oidc: true });
    await tick();
    http.verify();
  });
});
