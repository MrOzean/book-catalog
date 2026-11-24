import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';

import { PublicationCard } from './publication-card';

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
  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [
        PublicationCard,
        TranslocoTestingModule.forRoot({
          langs: TEST_LANGS,
          preloadLangs: true,
          translocoConfig: { defaultLang: 'ru', availableLangs: ['ru'] }
        })
      ],
      providers: [provideRouter([])]
    }).compileComponents();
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
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.card__title')?.textContent).toContain('Солярис');
    expect(compiled.querySelector('.card__authors')?.textContent).toContain('Лем Станислав');
    expect(compiled.querySelector('.card__series')?.textContent).toContain('Миры Лема');
    expect(compiled.querySelector('.card__series')?.textContent).toContain('№3');
    expect(compiled.querySelector('.card__badge')?.textContent).toContain('FB2');
    expect(compiled.querySelector('a')?.getAttribute('href')).toBe('/catalog/pub-1');
  });

  it('shows placeholder initials when there is no file', async () => {
    const fixture = TestBed.createComponent(PublicationCard);
    fixture.componentRef.setInput('publication', { id: 'pub-2', title: 'Солярис' });
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('img')).toBeNull();
    expect(compiled.querySelector('.card__placeholder')?.textContent).toContain('С');
  });

  it('shows the missing badge and falls back to placeholder on cover error', async () => {
    const fixture = TestBed.createComponent(PublicationCard);
    fixture.componentRef.setInput('publication', {
      id: 'pub-3',
      title: 'Солярис',
      file: { id: 'file-3', availability: 'missing' }
    });
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    expect(compiled.querySelector('.card__badge--missing')?.textContent).toContain('нет файла');

    const image = compiled.querySelector('img')!;
    expect(image.getAttribute('src')).toContain('fileId=file-3');
    image.dispatchEvent(new Event('error'));
    await fixture.whenStable();

    expect(compiled.querySelector('img')).toBeNull();
    expect(compiled.querySelector('.card__placeholder')).not.toBeNull();
  });
});
