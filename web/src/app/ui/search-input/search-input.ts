import { ChangeDetectionStrategy, Component, effect, input, output } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormControl, ReactiveFormsModule } from '@angular/forms';
import { timer } from 'rxjs';
import { debounce, distinctUntilChanged } from 'rxjs/operators';

import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective, NzInputPrefixDirective, NzInputWrapperComponent } from 'ng-zorro-antd/input';

import { Input as BcInput } from '../input/input';

/**
 * Строка поиска с debounce: эмитит valueChange после паузы в вводе
 * и синхронизируется с внешним значением (например, из query-параметров URL).
 *
 * Опциональный label включает режим «плавающего лейбла» (обёртка bc-input):
 * лейбл в покое на месте плейсхолдера, при вводе встаёт на рамку. Лейбл
 * сдвинут вправо (--input-label-left), чтобы не налезать на иконку-префикс.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-search-input',
  imports: [
    ReactiveFormsModule,
    NzIconDirective,
    NzInputDirective,
    NzInputPrefixDirective,
    NzInputWrapperComponent,
    BcInput
  ],
  templateUrl: './search-input.html',
  styleUrl: './search-input.scss'
})
export class SearchInput {
  readonly value = input('');
  readonly placeholder = input('');
  readonly ariaLabel = input('');
  readonly debounceMs = input(400);
  /** Плавающий лейбл; задан — плейсхолдер не используется. */
  readonly label = input('');

  readonly valueChange = output<string>();

  protected readonly control = new FormControl('', { nonNullable: true });

  constructor() {
    effect(() => {
      const external = this.value();
      if (this.control.value !== external) {
        this.control.setValue(external, { emitEvent: false });
      }
    });

    this.control.valueChanges
      // debounce с фабрикой: актуальное значение input'а читается на каждое событие.
      .pipe(
        debounce(() => timer(this.debounceMs())),
        distinctUntilChanged(),
        takeUntilDestroyed()
      )
      .subscribe((value) => this.valueChange.emit(value));
  }
}
