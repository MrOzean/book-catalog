import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzTagComponent } from 'ng-zorro-antd/tag';

/** Элемент блока фильтров: подпись — ключ перевода, значение — сырое значение фильтра. */
export interface FilterChipItem {
  id: string;
  labelKey: string;
  value: string;
  /** Ключ перевода значения (для перечислимых фильтров вроде статуса); приоритетнее value. */
  valueKey?: string;
}

/** Активные фильтры чипсами с кнопкой снятия; эмитит id снятого фильтра. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-filter-chips',
  imports: [TranslocoPipe, NzTagComponent],
  templateUrl: './filter-chips.html',
  styleUrl: './filter-chips.scss'
})
export class FilterChips {
  readonly items = input.required<FilterChipItem[]>();
  readonly removed = output<string>();

  protected onClose(event: Event, id: string): void {
    // Останавливаем закрытие самого тега: состав чипов контролирует родитель.
    event.preventDefault();
    this.removed.emit(id);
  }
}
