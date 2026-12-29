import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe } from '@jsverse/transloco';
import { NzButtonComponent } from 'ng-zorro-antd/button';
import { NzIconDirective } from 'ng-zorro-antd/icon';
import { NzSliderComponent } from 'ng-zorro-antd/slider';

export type ReaderFooterMode = 'full' | 'bar' | 'off';

/** Нижняя панель читалки: полный seek-контрол или тонкая полоса прогресса. */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reader-footer',
  imports: [FormsModule, TranslocoPipe, NzButtonComponent, NzIconDirective, NzSliderComponent],
  templateUrl: './reader-footer.html',
  styleUrl: './reader-footer.scss'
})
export class ReaderFooter {
  readonly mode = input<ReaderFooterMode>('full');
  readonly progress = input(0);
  /** Постраничная подпись («Стр. 12 / 340») для PDF — рядом с процентом. */
  readonly positionLabel = input('');

  readonly previous = output<void>();
  readonly next = output<void>();
  readonly seek = output<number>();

  /** В диапазонном режиме слайдер возвращает массив; у читалки одно значение. */
  protected onSeek(value: number | number[]): void {
    if (typeof value === 'number') {
      this.seek.emit(value);
    }
  }
}
