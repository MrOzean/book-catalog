import { DecimalPipe } from '@angular/common';
import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzDrawerModule } from 'ng-zorro-antd/drawer';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzRadioComponent, NzRadioGroupComponent } from 'ng-zorro-antd/radio';

import { AnnotationGroup, HIGHLIGHT_COLORS, ReaderAnnotationItem } from '../annotation-types';

/** Дровер списка аннотаций: группировка по главам или сортировка по дате. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-annotations-drawer',
  imports: [
    DecimalPipe,
    FormsModule,
    TranslocoPipe,
    NzButtonComponent,
    NzDrawerModule,
    NzIconDirective,
    NzRadioComponent,
    NzRadioGroupComponent
  ],
  templateUrl: './annotations-drawer.html',
  styleUrl: './annotations-drawer.scss'
})
export class ReaderAnnotationsDrawer {
  readonly open = input(false);
  readonly groups = input<AnnotationGroup[]>([]);
  readonly isEmpty = input(true);
  readonly sort = input<'book' | 'date'>('book');
  readonly sectionCount = input(0);

  readonly openChange = output<boolean>();
  readonly sortChange = output<'book' | 'date'>();
  readonly goTo = output<ReaderAnnotationItem>();
  readonly edit = output<ReaderAnnotationItem>();
  readonly remove = output<ReaderAnnotationItem>();

  protected readonly highlightColors = HIGHLIGHT_COLORS;
}
