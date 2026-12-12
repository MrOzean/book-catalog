import {
  ChangeDetectionStrategy,
  Component,
  DestroyRef,
  ElementRef,
  Signal,
  afterNextRender,
  computed,
  effect,
  forwardRef,
  inject,
  input,
  signal,
  viewChild
} from '@angular/core';
import { ControlValueAccessor, FormsModule, NG_VALUE_ACCESSOR } from '@angular/forms';
import { NzRadioComponent, NzRadioGroupComponent } from 'ng-zorro-antd/radio';

/** Вариант выбора в радиогруппе. */
export interface RadioGroupOption<T extends string | number = string> {
  value: T;
  label: string;
  disabled?: boolean;
}

/**
 * Переключатель на кнопках-радио (nz-radio-button, стиль solid) с единым
 * адаптивным поведением: пока варианты помещаются в одну строку, они идут
 * единым сегментом; при переносе на несколько строк разъединяются в чипы.
 * Раньше этот разъезд рамок патчился копипастой ::ng-deep под 576px в профиле,
 * чтении и публикации — и не работал в дровере читалки (360px) на планшете.
 *
 * ControlValueAccessor — ngModel работает как у обычного контрола.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-radio-group',
  providers: [{ provide: NG_VALUE_ACCESSOR, useExisting: forwardRef(() => RadioGroup), multi: true }],
  imports: [FormsModule, NzRadioComponent, NzRadioGroupComponent],
  templateUrl: './radio-group.html',
  styleUrl: './radio-group.scss'
})
export class RadioGroup<T extends string | number = string> implements ControlValueAccessor {
  readonly options = input.required<readonly RadioGroupOption<T>[]>();
  readonly size = input<'default' | 'small'>('default');
  readonly disabled = input(false);
  readonly ariaLabel = input('');

  // На компоненте zorro #group по умолчанию даёт экземпляр NzRadioGroupComponent,
  // поэтому DOM-элемент запрашиваем явно через read: ElementRef.
  private readonly groupRef = viewChild('group', { read: ElementRef }) as Signal<ElementRef<HTMLElement> | undefined>;

  protected readonly value = signal<T | null>(null);
  protected readonly formDisabled = signal(false);
  protected readonly isDisabled = computed(() => this.disabled() || this.formDisabled());
  /** Группа перенеслась на несколько строк — кнопки рисуются отдельными чипами. */
  protected readonly wrapped = signal(false);

  private onChange: (value: T) => void = () => {};
  private onTouched: () => void = () => {};
  private resizeObserver?: ResizeObserver;

  constructor() {
    // Смена опций, размера или подписей (например, при смене языка) меняет
    // ширину кнопок без ресайза контейнера. Замер — микротаской после CD,
    // когда Angular уже обновил DOM.
    effect(() => {
      this.options();
      this.size();
      this.groupRef();
      queueMicrotask(() => this.updateWrapped());
    });
    afterNextRender(() => {
      const el = this.groupRef()?.nativeElement;
      if (!el || typeof ResizeObserver === 'undefined') {
        return;
      }
      this.resizeObserver = new ResizeObserver(() => this.updateWrapped());
      this.resizeObserver.observe(el);
    });
    inject(DestroyRef).onDestroy(() => this.resizeObserver?.disconnect());
  }

  writeValue(value: T | null | undefined): void {
    this.value.set(value ?? null);
  }

  registerOnChange(fn: (value: T) => void): void {
    this.onChange = fn;
  }

  registerOnTouched(fn: () => void): void {
    this.onTouched = fn;
  }

  setDisabledState(disabled: boolean): void {
    this.formDisabled.set(disabled);
  }

  protected onValueChange(value: T): void {
    this.value.set(value);
    this.onChange(value);
  }

  /**
   * Сравниваем верх первой и последней кнопки: если последняя уехала на
   * следующую строку, соединённые рамки zorro выглядят сломанными.
   * Петли не возникает: чипы шире соединённой группы (зазоры + полные
   * рамки), поэтому раз перенёсшаяся группа в режиме чипов уже не поместится.
   */
  private updateWrapped(): void {
    const el = this.groupRef()?.nativeElement;
    if (!el) {
      return;
    }
    const buttons = el.querySelectorAll<HTMLElement>('.ant-radio-button-wrapper');
    const isWrapped =
      buttons.length > 1 &&
      buttons[buttons.length - 1].getBoundingClientRect().top >
        buttons[0].getBoundingClientRect().top + 1;
    if (isWrapped !== this.wrapped()) {
      this.wrapped.set(isWrapped);
    }
  }
}
