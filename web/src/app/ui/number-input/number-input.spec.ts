import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { NumberInput } from './number-input';

// Хост с проекцией input: ngAfterViewInit обёртки ставит ему placeholder=" ".
@Component({
  imports: [NumberInput],
  template: `
    <bc-number-input label="Год от">
      <input />
    </bc-number-input>
  `
})
class Host {}

describe('NumberInput', () => {
  beforeEach(async () => {
    await TestBed.configureTestingModule({ imports: [Host] }).compileComponents();
  });

  it('renders the floating label inside the field wrapper', () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();

    expect(fixture.nativeElement.querySelector('.number-input')).not.toBeNull();
    const label = fixture.nativeElement.querySelector('.number-input__label');
    expect(label?.textContent).toContain('Год от');
  });

  it('sets a space placeholder on the projected input for :placeholder-shown detection', () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();

    const input = fixture.nativeElement.querySelector('input');
    expect(input?.getAttribute('placeholder')).toBe(' ');
  });

  it('asks the mobile browser for a numeric keyboard', () => {
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();

    const input = fixture.nativeElement.querySelector('input');
    expect(input?.getAttribute('inputmode')).toBe('numeric');
    expect(input?.getAttribute('pattern')).toBe('[0-9]*');
  });
});
