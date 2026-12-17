import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';

import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { NzOptionComponent, NzSelectComponent } from 'ng-zorro-antd/select';

import type { reading_Status } from '@app/api/generated/models/reading_Status';
import { RadioGroup, type RadioGroupOption } from '@app/ui/radio-group/radio-group';

type SwitchableStatus = Exclude<reading_Status, 'none'>;

const STATUS_LABEL_KEYS: Record<SwitchableStatus, string> = {
  want: 'reading.status.want',
  reading: 'reading.status.reading',
  done: 'reading.status.done'
};

/**
 * Переключатель статуса книги: на десктопе — сегмент из трёх кнопок,
 * на мобильном — компактный nz-select. Оба варианта показываются
 * CSS-медиазапросом; состояние и событие у них общие.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-reading-status-control',
  imports: [
    FormsModule,
    TranslocoPipe,
    NzOptionComponent,
    NzSelectComponent,
    RadioGroup
  ],
  templateUrl: './reading-status-control.html',
  styleUrl: './reading-status-control.scss'
})
export class ReadingStatusControl {
  private readonly transloco = inject(TranslocoService);
  private readonly language = toSignal(this.transloco.langChanges$, {
    initialValue: this.transloco.getActiveLang()
  });

  readonly value = input<reading_Status>('none');
  readonly valueChange = output<reading_Status>();

  protected readonly options = computed<RadioGroupOption<SwitchableStatus>[]>(() => {
    this.language();
    return (Object.keys(STATUS_LABEL_KEYS) as SwitchableStatus[]).map((value) => ({
      value,
      label: this.transloco.translate(STATUS_LABEL_KEYS[value])
    }));
  });

  protected onChange(status: reading_Status): void {
    if (status !== this.value()) {
      this.valueChange.emit(status);
    }
  }
}
