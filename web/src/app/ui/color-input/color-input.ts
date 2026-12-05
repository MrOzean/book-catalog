import { ChangeDetectionStrategy, Component, forwardRef, input, signal } from '@angular/core';
import { ControlValueAccessor, NG_VALUE_ACCESSOR } from '@angular/forms';

/**
 * Нативный color-picker с причёсанной внешностью. Без стилей псевдоэлементов
 * свотча Windows/Chrome рисует серую скруглённую кнопку с прямоугольным
 * блоком цвета внутри — компонент запирает эти стили (::‑webkit‑color‑swatch*,
 * ::‑moz‑color‑swatch) в одном месте: раньше одинаковый блок дублировался
 * в профиле (custom-тема) и читалке (custom-тема и цвета панелей).
 *
 * ControlValueAccessor — на местах использования работает обычный ngModel.
 * Подпись — input label либо произвольный хвост через ng-content (у
 * chrome-цветов читалки рядом с подписью стоит кнопка «Авто»).
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-color-input',
  providers: [
    { provide: NG_VALUE_ACCESSOR, useExisting: forwardRef(() => ColorInput), multi: true }
  ],
  templateUrl: './color-input.html',
  styleUrl: './color-input.scss'
})
export class ColorInput implements ControlValueAccessor {
  /** Подпись после свотча. */
  readonly label = input('');

  protected readonly value = signal('#000000');
  protected readonly disabled = signal(false);

  private onChange: (value: string) => void = () => {};
  private onTouched: () => void = () => {};

  writeValue(value: string | null | undefined): void {
    this.value.set(value || '#000000');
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
}
