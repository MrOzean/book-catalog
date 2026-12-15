import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { ColumnHeightOutline, LeftOutline, RightOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { NetworkStatus } from '@app/services/network-status.service';
import { DataTable } from './data-table';

interface Row {
  id: string;
  name: string;
}

@Component({
  imports: [DataTable],
  template: `
    <bc-data-table
      titleKey="t.title"
      emptyKey="t.empty"
      [items]="items"
      [error]="error"
      [total]="total"
      [hasMore]="hasMore"
      [page]="page"
      [pageSize]="10"
      (pageChange)="lastPageChange = $event"
    >
      <ng-template #head>
        <tr>
          <th>Name</th>
        </tr>
      </ng-template>
      <ng-template #row let-item>
        <td>{{ item.name }}</td>
      </ng-template>
    </bc-data-table>
  `
})
class HostComponent {
  items: Row[] = [];
  error = false;
  total: number | null = null;
  hasMore: boolean | null = null;
  page = 1;
  lastPageChange: number | null = null;
}

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('DataTable', () => {
  async function setup() {
    await TestBed.configureTestingModule({
      imports: [
        HostComponent,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [provideNzIcons([ColumnHeightOutline, LeftOutline, RightOutline])]
    }).compileComponents();

    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    return fixture;
  }

  /** nz-table перекладывает nzData в свой RxJS-конвейер — нужен второй цикл CD. */
  async function render(fixture: { detectChanges: () => void }): Promise<void> {
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();
  }

  function rows(fixture: { nativeElement: HTMLElement }): number {
    return fixture.nativeElement.querySelectorAll('tbody tr').length;
  }

  it('renders all rows beyond the nz-table default page size', async () => {
    const fixture = await setup();
    fixture.componentInstance.items = Array.from({ length: 15 }, (_, i) => ({ id: `${i}`, name: `Row ${i}` }));
    await render(fixture);

    expect(rows(fixture)).toBe(15);
  });

  it('shows full pagination when total is provided', async () => {
    const fixture = await setup();
    fixture.componentInstance.items = [{ id: '1', name: 'A' }];
    fixture.componentInstance.total = 25;
    await render(fixture);

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('nz-pagination')).not.toBeNull();
    expect(host.querySelector('.data-table__pager')).toBeNull();
  });

  it('shows prev/next pager when only hasMore is provided', async () => {
    const fixture = await setup();
    fixture.componentInstance.items = [{ id: '1', name: 'A' }];
    fixture.componentInstance.hasMore = true;
    await render(fixture);

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('nz-pagination')).toBeNull();
    const pager = host.querySelector('.data-table__pager');
    expect(pager).not.toBeNull();

    const buttons = pager!.querySelectorAll('button');
    expect((buttons[0] as HTMLButtonElement).disabled).toBe(true);
    (buttons[1] as HTMLButtonElement).click();
    expect(fixture.componentInstance.lastPageChange).toBe(2);
  });

  it('hides pagination for a single page', async () => {
    const fixture = await setup();
    fixture.componentInstance.items = [{ id: '1', name: 'A' }];
    fixture.componentInstance.total = 1;
    await render(fixture);

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('nz-pagination')).toBeNull();
    expect(host.querySelector('.data-table__pager')).toBeNull();
  });

  it('renders its own empty state below the table instead of the zorro placeholder', async () => {
    // Штатный плейсхолдер zorro скрыт стилем: его colspan не выставляется
    // (thead рендерится через ngTemplateOutlet и не попадает в content-query
    // NzTheadComponent), «пусто» жалось в первую колонку. Пустое состояние
    // рисует сам bc-data-table блоком под таблицей.
    const fixture = await setup();
    fixture.componentInstance.items = [];
    await render(fixture);

    const host = fixture.nativeElement as HTMLElement;
    const empty = host.querySelector('.data-table__empty');
    expect(empty).not.toBeNull();
    expect(empty?.querySelector('nz-empty')).not.toBeNull();
  });

  it('does not render the empty state when there are rows', async () => {
    const fixture = await setup();
    fixture.componentInstance.items = [{ id: '1', name: 'A' }];
    await render(fixture);

    expect(fixture.nativeElement.querySelector('.data-table__empty')).toBeNull();
  });

  it('shows an offline stub instead of the error/empty state when offline', async () => {
    const fixture = await setup();
    fixture.componentInstance.items = [{ id: '1', name: 'A' }];
    fixture.componentInstance.total = 25;
    fixture.componentInstance.error = true;
    await render(fixture);

    const network = TestBed.inject(NetworkStatus);
    const wasOnline = network.online();
    try {
      network.online.set(false);
      fixture.componentInstance.items = [];
      await render(fixture);

      const host = fixture.nativeElement as HTMLElement;
      expect(host.querySelector('.data-table__empty--offline')).not.toBeNull();
      expect(host.querySelector('.data-table__offline-title')?.textContent).toContain('common.offlineTitle');
      expect(host.querySelector('nz-alert')).toBeNull();
      expect(host.querySelector('nz-pagination')).toBeNull();

      // Возврат сети восстанавливает обычное состояние ошибки.
      network.online.set(true);
      await render(fixture);
      expect(host.querySelector('.data-table__empty--offline')).toBeNull();
      expect(host.querySelector('nz-alert')).not.toBeNull();
    } finally {
      network.online.set(wasOnline);
    }
  });
});
