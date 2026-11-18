import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { App } from './app';

describe('App', () => {
  let http: HttpTestingController;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [App],
      providers: [provideHttpClient(), provideHttpClientTesting()]
    }).compileComponents();

    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => http.verify());

  it('should create the app and check backend health', () => {
    const fixture = TestBed.createComponent(App);
    const request = http.expectOne('/api/v1/health');
    expect(request.request.method).toBe('GET');
    request.flush({ status: 'ok' });

    expect(fixture.componentInstance).toBeTruthy();
  });

  it('should render title and successful backend status', async () => {
    const fixture = TestBed.createComponent(App);
    http.expectOne('/api/v1/health').flush({ status: 'ok' });
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('h1')?.textContent).toContain('Book Catalog');
    expect(compiled.querySelector('.status h2')?.textContent).toContain('Backend на связи');
  });

  it('should show an error when backend is unavailable', async () => {
    const fixture = TestBed.createComponent(App);
    http.expectOne('/api/v1/health').flush('Unavailable', { status: 503, statusText: 'Unavailable' });
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.status h2')?.textContent).toContain('Backend недоступен');
  });
});
