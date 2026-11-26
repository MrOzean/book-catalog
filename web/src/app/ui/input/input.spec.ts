import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';

import { Input } from './input';

describe('Input', () => {
  it('renders the floating label inside the field wrapper', async () => {
    await TestBed.configureTestingModule({
      imports: [
        Input,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(Input);
    fixture.componentRef.setInput('label', 'Название');
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.input')).not.toBeNull();
    const label = fixture.nativeElement.querySelector('.input__label');
    expect(label?.textContent).toContain('Название');
  });
});
