import { ChangeDetectionStrategy, Component, effect, input, output } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormControl, ReactiveFormsModule } from '@angular/forms';
import { timer } from 'rxjs';
import { debounce, distinctUntilChanged } from 'rxjs/operators';

import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzInputDirective, NzInputPrefixDirective, NzInputWrapperComponent } from 'ng-zorro-antd/input';

/**
 * Строка поиска с debounce: эмитит valueChange после паузы в вводе
 * и синхронизируется с внешним значением (например, из query-параметров URL).
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-search-input',
  imports: [ReactiveFormsModule, NzIconDirective, NzInputDirective, NzInputPrefixDirective, NzInputWrapperComponent],
  templateUrl: './search-input.html',
  styleUrl: './search-input.scss'
})
export class SearchInput {
  readonly value = input('');
  readonly placeholder = input('');
  readonly ariaLabel = input('');
  readonly debounceMs = input(400);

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
