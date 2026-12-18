import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { FormsModule } from '@angular/forms';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { EyeInvisibleOutline, EyeOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { PasswordInput } from './password-input';

@Component({
  imports: [PasswordInput, FormsModule],
  template: `<bc-password-input label="Пароль" name="secret" [ngModel]="secret()" (ngModelChange)="secret.set($event)" />`
})
class Host {
  readonly secret = signal('initial-password');
}

describe('PasswordInput', () => {
  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [
        Host,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [provideNzIcons([EyeOutline, EyeInvisibleOutline])]
    }).compileComponents();
  });

  it('hides the password by default and toggles visibility on button click', async () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    const input = fixture.nativeElement.querySelector('input[name="secret"]') as HTMLInputElement;
    const toggle = fixture.nativeElement.querySelector('.ant-input-password-icon') as HTMLElement;
    expect(input.type).toBe('password');
    expect(input.value).toBe('initial-password');

    toggle.click();
    fixture.detectChanges();
    expect(input.type).toBe('text');

    toggle.click();
    fixture.detectChanges();
    expect(input.type).toBe('password');
  });

  it('propagates typed text to ngModel and shows it programmatically via show()', async () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    const input = fixture.nativeElement.querySelector('input[name="secret"]') as HTMLInputElement;
    input.value = 'generated-password';
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    await fixture.whenStable();

    expect(fixture.componentInstance.secret()).toBe('generated-password');

    fixture.debugElement.children[0].componentInstance.show();
    fixture.detectChanges();
    expect(input.type).toBe('text');

    fixture.componentInstance.secret.set('programmatic-update');
    fixture.detectChanges();
    await new Promise((resolve) => setTimeout(resolve));
    fixture.detectChanges();
    expect(input.value).toBe('programmatic-update');
  });
});
