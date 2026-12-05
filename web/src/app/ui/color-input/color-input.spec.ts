import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { FormsModule } from '@angular/forms';

import { ColorInput } from './color-input';

// Хост с ngModel: компонент — ControlValueAccessor, потребители работают
// с ним как с обычным контролом формы.
@Component({
  imports: [ColorInput, FormsModule],
  template: `
    <bc-color-input label="Фон" [(ngModel)]="color">
      <button type="button" class="host-extra">Авто</button>
    </bc-color-input>
  `
})
class Host {
  color = '#aabbcc';
}

describe('ColorInput', () => {
  beforeEach(async () => {
    await TestBed.configureTestingModule({ imports: [Host] }).compileComponents();
  });

  it('renders the swatch input with the label and projected content', () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();

    const input: HTMLInputElement = fixture.nativeElement.querySelector('input[type="color"]');
    expect(input).not.toBeNull();
    expect(fixture.nativeElement.querySelector('.color-input__label')?.textContent).toContain('Фон');
    expect(fixture.nativeElement.querySelector('.host-extra')?.textContent).toContain('Авто');
  });

  it('writes the ngModel value into the native input', async () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    const input: HTMLInputElement = fixture.nativeElement.querySelector('input[type="color"]');
    expect(input.value).toBe('#aabbcc');
  });

  it('propagates input events back to ngModel', async () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    await fixture.whenStable();
    fixture.detectChanges();

    const input: HTMLInputElement = fixture.nativeElement.querySelector('input[type="color"]');
    input.value = '#112233';
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();
    await fixture.whenStable();

    expect(fixture.componentInstance.color).toBe('#112233');
  });
});
