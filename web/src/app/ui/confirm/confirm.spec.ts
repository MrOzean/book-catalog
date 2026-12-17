import { Component, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { CloseOutline, QuestionCircleOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { ConfirmationMode, ConfirmationPrefs } from '@app/services/confirmation-prefs';
import { DeviceService } from '@app/services/device/device.service';
import { Confirm } from './confirm';

const tick = async (): Promise<void> => {
  for (let i = 0; i < 4; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

@Component({
  imports: [Confirm],
  template: `
    <bc-confirm
      [title]="title()"
      [message]="message()"
      [disabled]="disabled()"
      (confirm)="onConfirm()"
    >
      Удалить
    </bc-confirm>
  `,
})
class Host {
  readonly title = signal('Удалить элемент?');
  readonly message = signal('Действие необратимо.');
  readonly disabled = signal(false);
  confirmed = 0;

  onConfirm(): void {
    this.confirmed += 1;
  }
}

describe('Confirm', () => {
  async function setup(touch: boolean, mode: ConfirmationMode = 'auto') {
    TestBed.resetTestingModule();
    document.querySelectorAll('.cdk-overlay-container').forEach((el) => {
      el.innerHTML = '';
    });
    TestBed.configureTestingModule({
      imports: [
        Host,
        TranslocoTestingModule.forRoot({
          langs: { ru: { common: { confirmTitle: 'Подтверждение действия' } }, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' },
        }),
      ],
      providers: [
        provideNzI18n(ru_RU),
        provideNzIcons([CloseOutline, QuestionCircleOutline]),
        { provide: DeviceService, useValue: { id: 'dev', name: 'Test', touch, formFactor: touch ? 'tablet' : 'desktop' } },
      ],
    });
    const prefs = TestBed.inject(ConfirmationPrefs);
    prefs.setMode(mode);
    const fixture = TestBed.createComponent(Host);
    fixture.detectChanges();
    return { fixture, prefs };
  }

  function button(fixture: ComponentFixture<Host>): HTMLButtonElement {
    return fixture.nativeElement.querySelector('bc-confirm button') as HTMLButtonElement;
  }

  it('shows a popconfirm on a mouse device in auto mode and emits on confirm', async () => {
    const { fixture } = await setup(false);

    button(fixture).click();
    await tick();
    fixture.detectChanges();

    const popup = document.querySelector('.ant-popover');
    expect(popup).not.toBeNull();
    expect(document.querySelector('.ant-modal')).toBeNull();

    const ok = popup!.querySelector<HTMLButtonElement>('.ant-popover-buttons .ant-btn-primary');
    expect(ok).not.toBeNull();
    ok!.click();
    await tick();

    expect(fixture.componentInstance.confirmed).toBe(1);
  });

  it('shows a modal on a touch device in auto mode and emits on confirm', async () => {
    const { fixture } = await setup(true);

    button(fixture).click();
    await tick();
    fixture.detectChanges();

    const modal = document.querySelector('.ant-modal');
    expect(modal).not.toBeNull();
    expect(document.querySelector('.ant-popover')).toBeNull();
    expect(modal!.querySelector('.ant-modal-title')?.textContent).toContain('Подтверждение действия');
    expect(modal!.querySelector('.ant-modal-body')?.textContent).toContain('Удалить элемент?');
    expect(modal!.querySelector('.ant-modal-body')?.textContent).toContain('Действие необратимо.');

    const ok = modal!.querySelector<HTMLButtonElement>('.ant-modal-footer .ant-btn-primary');
    expect(ok).not.toBeNull();
    ok!.click();
    await tick();

    expect(fixture.componentInstance.confirmed).toBe(1);
  });

  it('honours forced modal and popup preferences regardless of the device', async () => {
    const mouseModal = await setup(false, 'modal');
    button(mouseModal.fixture).click();
    await tick();
    mouseModal.fixture.detectChanges();
    expect(document.querySelector('.ant-modal')).not.toBeNull();

    const touchPopup = await setup(true, 'popup');
    button(touchPopup.fixture).click();
    await tick();
    touchPopup.fixture.detectChanges();
    expect(document.querySelector('.ant-popover')).not.toBeNull();
  });

  it('does not open a confirmation when the trigger is disabled', async () => {
    const { fixture } = await setup(false);
    fixture.componentInstance.disabled.set(true);
    fixture.detectChanges();

    button(fixture).click();
    await tick();

    expect(document.querySelector('.ant-popover, .ant-modal')).toBeNull();
    expect(fixture.componentInstance.confirmed).toBe(0);
  });
});
