import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { DownOutline, LogoutOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { OpenAPI } from './api/generated';
import { App } from './app';

/** Сгенерированный клиент отправляет HTTP-запрос после резолва промисов — даём микротаску выполниться. */
const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const TEST_LANGS = {
  ru: {
    nav: { home: 'Главная', catalog: 'Каталог' },
    action: { login: 'Войти', logout: 'Выйти' },
    topbar: { mainNav: 'Основная навигация', language: 'Язык интерфейса' }
  }
};

describe('App', () => {
  let http: HttpTestingController;

  beforeEach(async () => {
    OpenAPI.BASE = '';
    await TestBed.configureTestingModule({
      imports: [
        App,
        TranslocoTestingModule.forRoot({
          langs: TEST_LANGS,
          preloadLangs: true,
          translocoConfig: { defaultLang: 'ru', availableLangs: ['ru'] }
        })
      ],
      providers: [
        provideRouter([]),
        provideHttpClient(),
        provideHttpClientTesting(),
        // Без зарегистрированных иконок NzIconService дёргает HTTP за svg-файлами.
        provideNzIcons([DownOutline, LogoutOutline]),
        provideNzI18n(ru_RU)
      ]
    }).compileComponents();

    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('should create the app and load the current user', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    const request = http.expectOne('/api/v1/auth/me');
    expect(request.request.method).toBe('GET');
    request.flush({ id: '1', login: 'admin', displayName: 'Админ', role: 'admin' });
    await fixture.whenStable();

    expect(fixture.componentInstance).toBeTruthy();
  });

  it('should render navigation and the user name', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    http.expectOne('/api/v1/auth/me').flush({ id: '1', login: 'admin', displayName: 'Админ' });
    await tick();
    await fixture.whenStable();
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.topbar__brand')?.textContent).toContain('Book Catalog');
    expect(compiled.querySelector('.topbar__nav')?.textContent).toContain('Каталог');
    expect(compiled.querySelector('.topbar__username')?.textContent).toContain('Админ');
  });

  it('should hide logout for the synthetic open-mode user', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    http
      .expectOne('/api/v1/auth/me')
      .flush({ id: '00000000-0000-0000-0000-000000000000', login: 'open-mode', role: 'admin' });
    await tick();
    await fixture.whenStable();
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.topbar__username')).toBeNull();
    expect(compiled.querySelector('.topbar__user button')).toBeNull();
    expect(compiled.querySelector('.topbar__login')).toBeNull();
  });

  it('should show a login link when the session is missing', async () => {
    const fixture = TestBed.createComponent(App);
    await tick();
    http
      .expectOne('/api/v1/auth/me')
      .flush({ error: 'unauthorized' }, { status: 401, statusText: 'Unauthorized' });
    await tick();
    await fixture.whenStable();
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.topbar__login')?.textContent).toContain('Войти');
  });
});
