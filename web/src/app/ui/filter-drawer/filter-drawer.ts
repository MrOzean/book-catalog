import { ChangeDetectionStrategy, Component, input, output, signal } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzBadgeComponent } from 'ng-zorro-antd/badge';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';

import { FilterChipItem, FilterChips } from '../filter-chips/filter-chips';

/**
 * Единый узел фильтрации таблиц: кнопка «Фильтры» со счётчиком активных,
 * чипы активных фильтров (снятие — мгновенное, output chipRemove) и drawer
 * с контролами фильтров через ng-content.
 *
 * Семантика «черновик + Применить»: контролы внутри правят черновик страницы,
 * «Применить» коммитит одним событием, «Сбросить» очищает и применяет сразу.
 * Страница по событию opened копирует применённые значения в черновик.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-filter-drawer',
  imports: [TranslocoPipe, NzBadgeComponent, NzButtonComponent, NzDrawerModule, NzIconDirective, FilterChips],
  templateUrl: './filter-drawer.html',
  styleUrl: './filter-drawer.scss'
})
export class FilterDrawer {
  /** Число активных фильтров — бейдж на кнопке. */
  readonly activeCount = input(0);
  readonly chips = input<FilterChipItem[]>([]);

  /** Снятие чипа вне drawer — применяется мгновенно. */
  readonly chipRemove = output<string>();
  /** Drawer открыт: страница синхронизирует черновик с применёнными значениями. */
  readonly opened = output<void>();
  readonly apply = output<void>();
  readonly reset = output<void>();

  protected readonly visible = signal(false);

  protected open(): void {
    this.visible.set(true);
    this.opened.emit();
  }

  protected close(): void {
    this.visible.set(false);
  }

  protected onApply(): void {
    this.apply.emit();
    this.close();
  }

  protected onReset(): void {
    this.reset.emit();
    this.close();
  }
}
