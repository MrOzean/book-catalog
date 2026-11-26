import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';

import { Select } from './select';

describe('Select', () => {
  it('renders the floating label inside the field wrapper', async () => {
    await TestBed.configureTestingModule({
      imports: [
        Select,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(Select);
    fixture.componentRef.setInput('label', 'Статус');
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.select')).not.toBeNull();
    const label = fixture.nativeElement.querySelector('.select__label');
    expect(label?.textContent).toContain('Статус');
  });
});
