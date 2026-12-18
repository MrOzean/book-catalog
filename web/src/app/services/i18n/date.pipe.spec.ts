import { Component, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { BcDatePipe } from './date.pipe';
import { LanguageService } from './language.service';

@Component({
  imports: [BcDatePipe],
  template: `
    <span class="short">{{ date() | bcDate: 'short' }}</span>
    <span class="month">{{ date() | bcDate: 'dd MMM yyyy' }}</span>
    <span class="empty">{{ empty() | bcDate: 'short' }}</span>
  `
})
class HostComponent {
  readonly date = signal<string | null>('2026-12-18T10:05:00Z');
  readonly empty = signal<string | null>(null);
}

describe('BcDatePipe', () => {
  let fixture: ComponentFixture<HostComponent>;
  let language: LanguageService;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [
        HostComponent,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [provideNzI18n(ru_RU)]
    }).compileComponents();

    language = TestBed.inject(LanguageService);
    language.setLanguage('ru');
    fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
  });

  afterEach(() => {
    language.setLanguage('ru');
  });

  it('formats dates with Russian locale data', () => {
    const element = fixture.nativeElement as HTMLElement;
    // В ru локали месяц сокращается с точкой и завершающим «г.», без 12-часового AM/PM.
    expect(element.querySelector('.short')?.textContent).toContain('18.12.2026');
    expect(element.querySelector('.short')?.textContent).not.toMatch(/AM|PM/);
    expect(element.querySelector('.month')?.textContent).toBe('18 дек. 2026');
    expect(element.querySelector('.empty')?.textContent).toBe('');
  });

  it('re-formats already rendered dates when the UI language changes', () => {
    const element = fixture.nativeElement as HTMLElement;

    language.setLanguage('en');
    fixture.detectChanges();

    expect(element.querySelector('.short')?.textContent).toMatch(/12\/18\/26/);
    expect(element.querySelector('.short')?.textContent).toMatch(/AM|PM/);
    expect(element.querySelector('.month')?.textContent).toBe('18 Dec 2026');
  });
});
