import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';

/** Пункт оглавления с произвольной глубиной вложенности. */
export interface ReaderTocEntry {
  label?: string;
  href?: string;
  subitems?: ReaderTocEntry[];
}

/** Дровер рекурсивного оглавления книги. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-toc-drawer',
  imports: [NgTemplateOutlet, TranslocoPipe, NzDrawerModule],
  templateUrl: './reader-toc-drawer.html',
  styleUrl: './reader-toc-drawer.scss'
})
export class ReaderTocDrawer {
  readonly open = input(false);
  readonly items = input<ReaderTocEntry[]>([]);
  readonly currentHref = input('');

  readonly openChange = output<boolean>();
  readonly goTo = output<ReaderTocEntry>();

  /** Переход имеет смысл только для пункта с адресом; дровер после него закрывается. */
  protected select(item: ReaderTocEntry): void {
    if (!item.href) {
      return;
    }
    this.goTo.emit(item);
    this.openChange.emit(false);
  }
}
