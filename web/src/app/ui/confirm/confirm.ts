import {
  ChangeDetectionStrategy,
  Component,
  TemplateRef,
  computed,
  inject,
  input,
  output,
  viewChild,
} from '@angular/core';

import { TranslocoService } from '@jsverse/transloco';
import { NzButtonModule, NzButtonSize, NzButtonType } from 'ng-zorro-antd/button';
import { NzModalModule, NzModalService } from 'ng-zorro-antd/modal';
import { NzPopconfirmDirective, NzPopconfirmModule } from 'ng-zorro-antd/popconfirm';

import { ConfirmationPrefs, resolveConfirmationPresentation } from '@app/services/confirmation-prefs';
import { DeviceService } from '@app/services/device/device.service';

/**
 * Единая кнопка подтверждения деструктивного действия.
 *
 * На устройствах с мышкой показывает popconfirm, на сенсорных — модальный
 * диалог; пользователь может принудительно выбрать режим в профиле
 * (ConfirmationPrefs). Сырые nz-popconfirm/самодельные подтверждающие
 * модалки в компонентах не используем — только bc-confirm.
 */
@Component({
  changeDetection: ChangeDetectionStrategy.OnPush,
  selector: 'bc-confirm',
  imports: [NzButtonModule, NzModalModule, NzPopconfirmModule],
  templateUrl: './confirm.html',
  styleUrl: './confirm.scss',
})
export class Confirm {
  private readonly modal = inject(NzModalService);
  private readonly prefs = inject(ConfirmationPrefs);
  private readonly device = inject(DeviceService);
  private readonly transloco = inject(TranslocoService);

  /** Вопрос подтверждения (заголовок popconfirm; в модалке — тело). */
  readonly title = input.required<string>();
  /** Заголовок модального диалога; по умолчанию — «Подтверждение действия». */
  readonly modalTitle = input<string | null>(null);
  /** Необязательное пояснение под вопросом. */
  readonly message = input('');
  readonly okText = input<string | null>(null);
  readonly cancelText = input<string | null>(null);
  readonly danger = input(true);
  readonly disabled = input(false);
  readonly loading = input(false);
  readonly buttonType = input<NzButtonType>('default');
  readonly size = input<NzButtonSize>('default');
  readonly ariaLabel = input('');
  readonly placement = input('top');

  readonly confirm = output<void>();

  private readonly contentTemplate = viewChild.required<TemplateRef<unknown>>('confirmContent');

  protected readonly presentation = computed(() =>
    resolveConfirmationPresentation(this.prefs.mode(), this.device.touch),
  );

  protected onTriggerClick(popconfirm: NzPopconfirmDirective, event: MouseEvent): void {
    event.stopPropagation();
    if (this.disabled() || this.loading()) {
      return;
    }
    if (this.presentation() === 'popup') {
      popconfirm.show();
      return;
    }
    this.openModal();
  }

  protected onConfirmed(): void {
    this.confirm.emit();
  }

  private openModal(): void {
    this.modal.create<void>({
      nzTitle: this.modalTitle() ?? this.transloco.translate('common.confirmTitle'),
      nzContent: this.contentTemplate(),
      nzOkText: this.okText() ?? undefined,
      nzCancelText: this.cancelText() ?? undefined,
      nzOkDanger: this.danger(),
      nzCentered: true,
      nzMaskClosable: false,
      nzOnOk: () => {
        this.confirm.emit();
      },
    });
  }
}
