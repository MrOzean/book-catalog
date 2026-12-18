import { ChangeDetectionStrategy, Component, forwardRef, input, signal } from '@angular/core';
import { ControlValueAccessor, NG_VALUE_ACCESSOR } from '@angular/forms';

import { NzInputDirective, NzInputPasswordDirective, NzInputWrapperComponent } from 'ng-zorro-antd/input';

import { Input } from '@app/ui/input/input';

/**
 * Поле пароля с «плавающим» лейблом (bc-input) и кнопкой показа/скрытия
 * значения (штатный nz-input-password). Работает с ngModel через CVA.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-password-input',
  providers: [{ provide: NG_VALUE_ACCESSOR, useExisting: forwardRef(() => PasswordInput), multi: true }],
  imports: [NzInputDirective, NzInputPasswordDirective, NzInputWrapperComponent, Input],
  templateUrl: './password-input.html',
  styleUrl: './password-input.scss'
})
export class PasswordInput implements ControlValueAccessor {
  /** Подпись: в покое — псевдоплейсхолдер, после — мелкий лейбл на рамке. */
  readonly label = input.required<string>();
  readonly required = input(false);
  readonly name = input('');
  readonly autocomplete = input('current-password');
  readonly maxLength = input<number | null>(null);

  protected readonly value = signal('');
  protected readonly disabled = signal(false);
  protected readonly visible = signal(false);

  private onChange: (value: string) => void = () => {};
  private onTouched: () => void = () => {};

  writeValue(value: string | null | undefined): void {
    this.value.set(value ?? '');
  }

  registerOnChange(fn: (value: string) => void): void {
    this.onChange = fn;
  }

  registerOnTouched(fn: () => void): void {
    this.onTouched = fn;
  }

  setDisabledState(disabled: boolean): void {
    this.disabled.set(disabled);
  }

  protected onInput(event: Event): void {
    const value = (event.target as HTMLInputElement).value;
    this.value.set(value);
    this.onChange(value);
  }

  protected onBlur(): void {
    this.onTouched();
  }

  protected toggleVisible(): void {
    this.visible.update((shown) => !shown);
  }

  /** Программно показать значение (например, после генерации пароля). */
  show(): void {
    this.visible.set(true);
  }
}
