import { Component, input, output } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzTagComponent } from 'ng-zorro-antd/tag';

/** Элемент блока фильтров: подпись — ключ перевода, значение — сырое значение фильтра. */
export interface FilterChipItem {
  id: string;
  labelKey: string;
  value: string;
}

/** Активные фильтры чипсами с кнопкой снятия; эмитит id снятого фильтра. */
@Component({
  selector: 'app-filter-chips',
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
