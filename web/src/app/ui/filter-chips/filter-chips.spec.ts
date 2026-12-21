import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';

import { FilterChips } from './filter-chips';

describe('FilterChips', () => {
  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [
        FilterChips,
        TranslocoTestingModule.forRoot({
          langs: { ru: { filter: { author: 'Автор', genre: 'Жанр' } } },
          preloadLangs: true,
          translocoConfig: { defaultLang: 'ru', availableLangs: ['ru'] }
        })
      ]
    }).compileComponents();
  });

  it('renders translated chips and emits removed id', async () => {
    const fixture = TestBed.createComponent(FilterChips);
    fixture.componentRef.setInput('items', [
      { id: 'author', labelKey: 'filter.author', value: 'Лем Станислав' },
      { id: 'genre', labelKey: 'filter.genre', value: 'sci_fi' }
    ]);
    const removed: string[] = [];
    fixture.componentInstance.removed.subscribe((id: string) => removed.push(id));
    await fixture.whenStable();

    const compiled = fixture.nativeElement as HTMLElement;
    const tags = compiled.querySelectorAll('nz-tag');
    expect(tags.length).toBe(2);
    expect(tags[0].textContent).toContain('Автор: Лем Станислав');

    (tags[0].querySelector('.ant-tag-close-icon') as HTMLElement).click();
    expect(removed).toEqual(['author']);
  });

  it('renders boolean chips without a trailing colon or "true"', async () => {
    const fixture = TestBed.createComponent(FilterChips);
    fixture.componentRef.setInput('items', [
      { id: 'hideRead', labelKey: 'filter.author', value: '' }
    ]);
    await fixture.whenStable();

    const tag = (fixture.nativeElement as HTMLElement).querySelector('nz-tag');
    expect(tag?.textContent?.trim()).toBe('Автор');
  });
});
