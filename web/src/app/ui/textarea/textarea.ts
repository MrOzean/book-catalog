import {
  ChangeDetectionStrategy,
  Component,
  ElementRef,
  afterNextRender,
  computed,
  forwardRef,
  input,
  output,
  signal,
  viewChild
} from '@angular/core';
import { ControlValueAccessor, NG_VALUE_ACCESSOR } from '@angular/forms';
import { NzInputDirective } from 'ng-zorro-antd/input';

/**
 * Многострочное поле ввода с плавающим лейблом (как bc-input), авторостом
 * высоты по тексту (без дёргания скроллбара на коротких заметках), счётчиком
 * символов и сохранением по Ctrl/Cmd+Enter. Работает с ngModel через CVA.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-textarea',
  providers: [{ provide: NG_VALUE_ACCESSOR, useExisting: forwardRef(() => Textarea), multi: true }],
  imports: [NzInputDirective],
  templateUrl: './textarea.html',
  styleUrl: './textarea.scss'
})
export class Textarea implements ControlValueAccessor {
  readonly label = input.required<string>();
  /** Пробел по умолчанию: нужен для :placeholder-shown (детект заполнения). */
  readonly placeholder = input(' ');
  readonly maxLength = input(4000);
  readonly minRows = input(4);
  readonly maxRows = input(12);
  readonly hint = input('');
  readonly submitShortcut = input(true);
  readonly submitted = output<void>();

  private readonly field = viewChild<ElementRef<HTMLTextAreaElement>>('field');

  protected readonly value = signal('');
  protected readonly disabled = signal(false);
  protected readonly focused = signal(false);
  protected readonly length = computed(() => this.value().length);

  private onChange: (value: string) => void = () => {};
  private onTouched: () => void = () => {};

  constructor() {
    // В модалке контент монтируется уже с заполненным ngModel — подгоняем высоту после рендера.
    afterNextRender(() => this.autosize());
  }

  writeValue(value: string | null | undefined): void {
    this.value.set(value ?? '');
    queueMicrotask(() => this.autosize());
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
    const value = (event.target as HTMLTextAreaElement).value;
    this.value.set(value);
    this.onChange(value);
    this.autosize();
  }

  protected onFocus(): void {
    this.focused.set(true);
  }

  protected onBlur(): void {
    this.focused.set(false);
    this.onTouched();
  }

  protected onKeydown(event: KeyboardEvent): void {
    if (this.submitShortcut() && event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      this.submitted.emit();
    }
  }

  /** Высота по scrollHeight в пределах minRows..maxRows; дальше — внутренний скролл. */
  private autosize(): void {
    const el = this.field()?.nativeElement;
    if (!el) {
      return;
    }
    const style = getComputedStyle(el);
    const lineHeight = parseFloat(style.lineHeight) || 22;
    const paddingY = (parseFloat(style.paddingTop) || 0) + (parseFloat(style.paddingBottom) || 0);
    const borderY = el.offsetHeight - el.clientHeight;
    const minHeight = lineHeight * this.minRows() + paddingY + borderY;
    const maxHeight = lineHeight * this.maxRows() + paddingY + borderY;
    el.style.height = 'auto';
    const contentHeight = el.scrollHeight + borderY;
    el.style.height = `${Math.max(minHeight, Math.min(contentHeight, maxHeight))}px`;
    el.style.overflowY = contentHeight > maxHeight ? 'auto' : 'hidden';
  }
}
