import { ChangeDetectionStrategy, Component, input, output, signal } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzBadgeComponent } from 'ng-zorro-antd/badge';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';

/**
 * Единый узел фильтрации таблиц: кнопка «Фильтры» со счётчиком активных
 * и drawer с контролами фильтров через ng-content.
 * Чипы активных фильтров сюда НЕ передаются — их страница выводит
 * отдельным bc-filter-chips в слоте [dataTableFilters] под шапкой таблицы.
 *
 * Семантика «черновик + Применить»: контролы внутри правят черновик страницы,
 * «Применить» коммитит одним событием, «Сбросить» очищает и применяет сразу.
 * Страница по событию opened копирует применённые значения в черновик.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-filter-drawer',
  imports: [TranslocoPipe, NzBadgeComponent, NzButtonComponent, NzDrawerModule, NzIconDirective],
  templateUrl: './filter-drawer.html',
  styleUrl: './filter-drawer.scss'
})
export class FilterDrawer {
  /** Число активных фильтров — бейдж на кнопке. */
  readonly activeCount = input(0);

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
