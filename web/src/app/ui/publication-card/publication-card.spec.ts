import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';

import { OpenAPI } from '@app/api/generated';
import { GenreDictionary } from '@app/services/genres/genre-dictionary';

import { PublicationCard } from './publication-card';

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

const TEST_LANGS = {
  ru: {
    card: {
      coverAlt: 'Обложка: {{title}}',
      noTitle: 'Без названия',
      missing: 'нет файла',
      seriesNumber: '№{{number}}'
    }
  }
};

describe('PublicationCard', () => {
  let http: HttpTestingController;

  beforeEach(async () => {
    OpenAPI.BASE = '';
    // Эти тесты проверяют карточку, а не lazy-загрузку: без observer bc-cover
    // запрашивает обложку сразу независимо от окружения и порядка тестовых файлов.
    vi.stubGlobal('IntersectionObserver', undefined);
    await TestBed.configureTestingModule({
      imports: [
        PublicationCard,
        TranslocoTestingModule.forRoot({
          langs: TEST_LANGS,
          preloadLangs: true,
          translocoConfig: { defaultLang: 'ru', availableLangs: ['ru'] }
        })
      ],
      providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting()]
    }).compileComponents();
    http = TestBed.inject(HttpTestingController);
    TestBed.inject(GenreDictionary);
    await tick();
    http.expectOne('/api/v1/genres').flush({
      languages: ['ru'],
      groups: [
        {
          id: 'group:sf',
          code: 'sf',
          names: { ru: 'Фантастика' },
          genres: [{ id: 'sf_action', code: 'sf_action', names: { ru: 'Боевая фантастика' } }]
        }
      ]
    });
    await tick();
  });

  afterEach(() => {
    http.verify();
    vi.unstubAllGlobals();
  });

  it('renders title, authors, series and format', async () => {
    const fixture = TestBed.createComponent(PublicationCard);
    fixture.componentRef.setInput('publication', {
      id: 'pub-1',
      title: 'Солярис',
      authors: [{ name: 'Лем Станислав' }],
      seriesName: 'Миры Лема',
      seriesNumber: '3',
      year: 1961,
      file: { id: 'file-1', format: 'fb2', availability: 'available' }
    });
    fixture.detectChanges();
    http
      .expectOne('/api/v1/publications/cover?fileId=file-1')
      .flush(null, { status: 204, statusText: 'No Content' });
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.card__title')?.textContent).toContain('Солярис');
    expect(compiled.querySelector('.card__authors')?.textContent).toContain('Лем Станислав');
    expect(compiled.querySelector('.card__series')?.textContent).toContain('Миры Лема');
    expect(compiled.querySelector('.card__series')?.textContent).toContain('№3');
    expect(compiled.querySelector('.card__badge')?.textContent).toContain('FB2');
    expect(compiled.querySelector('a')?.getAttribute('href')).toBe('/catalog/pub-1?returnTo=%2F');
  });

  it('shows placeholder initials when there is no file', async () => {
    const fixture = TestBed.createComponent(PublicationCard);
    fixture.componentRef.setInput('publication', { id: 'pub-2', title: 'Солярис' });
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    http.expectNone((request) => request.url.includes('/publications/cover'));
    expect(compiled.querySelector('img')).toBeNull();
    expect(compiled.querySelector('.card__placeholder')?.textContent).toContain('С');
  });

  it('shows the missing badge and keeps the placeholder when there is no cover (204)', async () => {
    const fixture = TestBed.createComponent(PublicationCard);
    fixture.componentRef.setInput('publication', {
      id: 'pub-3',
      title: 'Солярис',
      file: { id: 'file-3', availability: 'missing' }
    });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.card__badge--missing')?.textContent).toContain('нет файла');

    http
      .expectOne('/api/v1/publications/cover?fileId=file-3')
      .flush(null, { status: 204, statusText: 'No Content' });
    await fixture.whenStable();

    expect(compiled.querySelector('img')).toBeNull();
    expect(compiled.querySelector('.card__placeholder')).not.toBeNull();
  });

  it('shows the missing badge when the cover answers 410 Gone', async () => {
    const fixture = TestBed.createComponent(PublicationCard);
    fixture.componentRef.setInput('publication', {
      id: 'pub-4',
      title: 'Солярис',
      file: { id: 'file-4', availability: 'available' }
    });
    fixture.detectChanges();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.card__badge--missing')).toBeNull();

    http
      .expectOne('/api/v1/publications/cover?fileId=file-4')
      .flush(new Blob(['gone']), { status: 410, statusText: 'Gone' });
    await fixture.whenStable();

    expect(compiled.querySelector('.card__badge--missing')?.textContent).toContain('нет файла');
  });

  it('renders genres and annotation in the list layout', async () => {
    const fixture = TestBed.createComponent(PublicationCard);
    fixture.componentRef.setInput('layout', 'list');
    fixture.componentRef.setInput('publication', {
      id: 'pub-5',
      title: 'Солярис',
      genres: ['sf_action', 'unknown_genre'],
      annotation: 'Первый абзац.\nВторой абзац.',
      file: { id: 'file-5', format: 'fb2', availability: 'available' }
    });
    fixture.detectChanges();
    http
      .expectOne('/api/v1/publications/cover?fileId=file-5')
      .flush(null, { status: 204, statusText: 'No Content' });
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('a')?.classList).toContain('card--list');
    // Известный код жанра локализуется справочником, неизвестный — как есть.
    expect(compiled.querySelector('.card__genres')?.textContent).toContain('Боевая фантастика');
    expect(compiled.querySelector('.card__genres')?.textContent).toContain('unknown_genre');
    expect(compiled.querySelector('.card__annotation')?.textContent).toContain('Первый абзац.');
  });

  it('renders a compact row with annotation', async () => {
    const fixture = TestBed.createComponent(PublicationCard);
    fixture.componentRef.setInput('layout', 'compact');
    fixture.componentRef.setInput('publication', {
      id: 'pub-compact',
      title: 'Солярис',
      genres: ['sf_action'],
      annotation: 'Краткая аннотация книги.',
      file: { id: 'file-compact', format: 'fb2', availability: 'available' }
    });
    fixture.detectChanges();
    http
      .expectOne('/api/v1/publications/cover?fileId=file-compact')
      .flush(null, { status: 204, statusText: 'No Content' });
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('a')?.classList).toContain('card--compact');
    expect(compiled.querySelector('.card__title')?.textContent).toContain('Солярис');
    expect(compiled.querySelector('.card__genres')?.textContent).toContain('Боевая фантастика');
    expect(compiled.querySelector('.card__badge')?.textContent).toContain('FB2');
    expect(compiled.querySelector('.card__annotation')?.textContent).toContain('Краткая аннотация');
  });

  it('shows genres and annotation in the grid layout too', async () => {
    const fixture = TestBed.createComponent(PublicationCard);
    fixture.componentRef.setInput('publication', {
      id: 'pub-6',
      title: 'Солярис',
      genres: ['sf_action'],
      annotation: 'Аннотация',
      file: { id: 'file-6', format: 'fb2', availability: 'available' }
    });
    fixture.detectChanges();
    http
      .expectOne('/api/v1/publications/cover?fileId=file-6')
      .flush(null, { status: 204, statusText: 'No Content' });
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('a')?.classList).not.toContain('card--list');
    expect(compiled.querySelector('.card__genres')?.textContent).toContain('Боевая фантастика');
    expect(compiled.querySelector('.card__annotation')?.textContent).toContain('Аннотация');
  });
});
