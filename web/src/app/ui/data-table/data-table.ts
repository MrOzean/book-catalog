import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, TemplateRef, computed, contentChild, inject, input, output } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzAlertComponent } from 'ng-zorro-antd/alert';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzEmptyComponent } from 'ng-zorro-antd/empty';
import { NzPaginationComponent } from 'ng-zorro-antd/pagination';
import { NzTableModule } from 'ng-zorro-antd/table';

import { NetworkStatus } from '@app/services/network-status.service';

/**
 * Единая таблица приложения: заголовок с действиями, состояния error/empty,
 * слот фильтров и пагинация трёх режимов (плотность переключается в профиле,
 * секция «Интерфейс», применяется через data-density на <html>):
 *  - total != null → полный nz-pagination (номера страниц, переход на последнюю);
 *  - только hasMore → компактный «Назад/Вперёд» (для списков, где count дорог);
 *  - ни того ни другого → без пагинации.
 *
 * Дефолты nz-table (nzFrontPagination=false — иначе таблица молча режет данные
 * до nzPageSize=10) зашиты здесь и больше нигде не дублируются.
 *
 * Использование:
 *   <bc-data-table titleKey="..." emptyKey="..." [items]="..." ...>
 *     <div dataTableActions>…кнопки…</div>
 *     <div dataTableFilters>…чипы/фильтры…</div>
 *     <ng-template #head><tr><th>…</th></tr></ng-template>
 *     <ng-template #row let-item><td>{{ item.name }}</td></ng-template>
 *   </bc-data-table>
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-data-table',
  imports: [
    NgTemplateOutlet,
    TranslocoPipe,
    NzAlertComponent,
    NzButtonComponent,
    NzEmptyComponent,
    NzPaginationComponent,
    NzTableModule
  ],
  templateUrl: './data-table.html',
  styleUrl: './data-table.scss'
})
export class DataTable<T> {
  private readonly network = inject(NetworkStatus);

  /** При офлайне вместо ошибки/пустого списка показываем офлайн-заглушку. */
  protected readonly online = this.network.online;

  readonly titleKey = input.required<string>();
  readonly headingLevel = input<1 | 2>(2);
  readonly items = input.required<T[]>();
  readonly loading = input(false);
  readonly error = input(false);
  readonly emptyKey = input.required<string>();
  /** Ключ строки для @for; по умолчанию — сам объект (стабильная ссылка). */
  readonly trackBy = input<(item: T) => unknown>((item) => item);

  readonly page = input(1);
  readonly pageSize = input(10);
  /** Общее число записей; null — backend его не отдаёт. */
  readonly total = input<number | null>(null);
  /** Признак следующей страницы; null — backend его не отдаёт. */
  readonly hasMore = input<boolean | null>(null);

  readonly pageChange = output<number>();
  readonly retry = output<void>();

  protected readonly headTpl = contentChild.required<TemplateRef<unknown>>('head');
  protected readonly rowTpl = contentChild.required<TemplateRef<unknown>>('row');

  protected readonly paginationMode = computed<'total' | 'more' | 'none'>(() => {
    const total = this.total();
    if (total !== null) {
      return total > this.pageSize() ? 'total' : 'none';
    }
    if (this.hasMore() !== null) {
      return this.hasMore() || this.page() > 1 ? 'more' : 'none';
    }
    return 'none';
  });

  protected key(item: T): unknown {
    return this.trackBy()(item);
  }

  protected rowContext(item: T): { $implicit: T } {
    return { $implicit: item };
  }
}
