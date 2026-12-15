import { Component, signal } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';

import { Cover } from './cover';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

@Component({
  imports: [Cover],
  template: `
    <bc-cover [fileId]="fileId()" [alt]="'Обложка'" [eager]="eager()" (gone)="onGone()">
      <span class="host-placeholder">нет обложки</span>
    </bc-cover>
  `
})
class HostComponent {
  readonly fileId = signal<string | undefined>('file-1');
  readonly eager = signal(true);
  goneCount = 0;

  onGone(): void {
    this.goneCount++;
  }
}

/** IntersectionObserver, которым тест сам управляет видимостью. */
class FakeIntersectionObserver {
  static instances: FakeIntersectionObserver[] = [];

  readonly observe = vi.fn();
  readonly disconnect = vi.fn();
  readonly unobserve = vi.fn();

  constructor(private readonly callback: IntersectionObserverCallback) {
    FakeIntersectionObserver.instances.push(this);
  }

  intersect(): void {
    this.callback([{ isIntersecting: true } as IntersectionObserverEntry], this as never);
  }
}

describe('Cover', () => {
  let http: HttpTestingController;
  let createObjectURL: ReturnType<typeof vi.fn>;
  let revokeObjectURL: ReturnType<typeof vi.fn>;

  beforeEach(async () => {
    FakeIntersectionObserver.instances = [];
    createObjectURL = vi.fn(() => 'blob:cover-1');
    revokeObjectURL = vi.fn();
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver);
    // jsdom не реализует createObjectURL/revokeObjectURL.
    Object.defineProperty(URL, 'createObjectURL', { value: createObjectURL, configurable: true });
    Object.defineProperty(URL, 'revokeObjectURL', { value: revokeObjectURL, configurable: true });

    await TestBed.configureTestingModule({
      imports: [HostComponent],
      providers: [provideHttpClient(), provideHttpClientTesting()]
    }).compileComponents();
    http = TestBed.inject(HttpTestingController);
  });

  afterEach(() => {
    http.verify();
    vi.unstubAllGlobals();
  });

  function createHost() {
    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    return fixture;
  }

  it('loads the cover as blob and shows it via object URL', () => {
    const fixture = createHost();
    const compiled = fixture.nativeElement as HTMLElement;

    // Пока запрос не завершён — спиннер.
    expect(compiled.querySelector('img')).toBeNull();
    expect(compiled.querySelector('nz-spin')).not.toBeNull();

    http
      .expectOne('/api/v1/publications/cover?fileId=file-1')
      .flush(new Blob(['img'], { type: 'image/png' }));
    fixture.detectChanges();

    const image = compiled.querySelector('img')!;
    expect(image.getAttribute('src')).toBe('blob:cover-1');
    expect(image.getAttribute('alt')).toBe('Обложка');
    expect(compiled.querySelector('nz-spin')).toBeNull();
    expect(createObjectURL).toHaveBeenCalledTimes(1);
  });

  it('keeps the placeholder when the API answers 204 (no cover)', () => {
    const fixture = createHost();
    http
      .expectOne('/api/v1/publications/cover?fileId=file-1')
      .flush(null, { status: 204, statusText: 'No Content' });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('img')).toBeNull();
    expect(compiled.querySelector('nz-spin')).toBeNull();
    expect(compiled.querySelector('.host-placeholder')).not.toBeNull();
  });

  it('keeps the placeholder when the request fails', () => {
    const fixture = createHost();
    http
      .expectOne('/api/v1/publications/cover?fileId=file-1')
      .flush(new Blob(['boom']), { status: 500, statusText: 'Server Error' });
    fixture.detectChanges();

    expect((fixture.nativeElement as HTMLElement).querySelector('img')).toBeNull();
    expect(fixture.componentInstance.goneCount).toBe(0);
  });

  it('emits gone when the file is unavailable (410)', () => {
    const fixture = createHost();
    http
      .expectOne('/api/v1/publications/cover?fileId=file-1')
      .flush(new Blob(['gone']), { status: 410, statusText: 'Gone' });
    fixture.detectChanges();

    expect(fixture.componentInstance.goneCount).toBe(1);
    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('img')).toBeNull();
    expect(compiled.querySelector('.host-placeholder')).not.toBeNull();
  });

  it('cancels the pending request when destroyed (leaving the page)', () => {
    const fixture = createHost();
    const request = http.expectOne('/api/v1/publications/cover?fileId=file-1');

    fixture.destroy();

    expect(request.cancelled).toBe(true);
  });

  it('revokes the previous object URL when fileId changes', () => {
    const fixture = createHost();
    http
      .expectOne('/api/v1/publications/cover?fileId=file-1')
      .flush(new Blob(['img'], { type: 'image/png' }));
    fixture.detectChanges();

    fixture.componentInstance.fileId.set('file-2');
    fixture.detectChanges();

    expect(revokeObjectURL).toHaveBeenCalledWith('blob:cover-1');
    http
      .expectOne('/api/v1/publications/cover?fileId=file-2')
      .flush(new Blob(['img2'], { type: 'image/png' }));
  });

  it('keeps the loaded cover visible when switching to offline', async () => {
    const fixture = createHost();
    http
      .expectOne('/api/v1/publications/cover?fileId=file-1')
      .flush(new Blob(['img'], { type: 'image/png' }));
    fixture.detectChanges();

    const { NetworkStatus } = await import('@app/services/network-status.service');
    const network = TestBed.inject(NetworkStatus);
    network.online.set(false);
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('img')?.getAttribute('src')).toBe('blob:cover-1');
    expect(revokeObjectURL).not.toHaveBeenCalled();
  });

  it('reads a cover from CoverCache without HTTP when offline', async () => {
    const { CoverCache } = await import('./cover-cache');
    const { NetworkStatus } = await import('@app/services/network-status.service');
    TestBed.inject(NetworkStatus).online.set(false);
    vi.spyOn(TestBed.inject(CoverCache), 'get').mockResolvedValue(new Blob(['cached'], { type: 'image/png' }));

    const fixture = createHost();
    await tick();
    fixture.detectChanges();

    http.expectNone('/api/v1/publications/cover?fileId=file-1');
    expect((fixture.nativeElement as HTMLElement).querySelector('img')?.getAttribute('src')).toBe('blob:cover-1');
  });

  it('does not request until visible when not eager', () => {
    const fixture = TestBed.createComponent(HostComponent);
    fixture.componentInstance.eager.set(false);
    fixture.detectChanges();

    // Вне viewport: ни запроса, ни спиннера — только плейсхолдер.
    const compiled = fixture.nativeElement as HTMLElement;
    http.expectNone('/api/v1/publications/cover?fileId=file-1');
    expect(compiled.querySelector('nz-spin')).toBeNull();
    expect(compiled.querySelector('.host-placeholder')).not.toBeNull();
    expect(FakeIntersectionObserver.instances).toHaveLength(1);

    FakeIntersectionObserver.instances[0].intersect();
    fixture.detectChanges();

    http
      .expectOne('/api/v1/publications/cover?fileId=file-1')
      .flush(new Blob(['img'], { type: 'image/png' }));
  });
});
