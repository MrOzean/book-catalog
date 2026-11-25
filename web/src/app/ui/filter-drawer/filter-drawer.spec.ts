import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { CloseOutline, FilterOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { FilterDrawer } from './filter-drawer';

@Component({
  imports: [FilterDrawer],
  template: `
    <bc-filter-drawer
      [activeCount]="2"
      [chips]="[{ id: 'status', labelKey: 't.status', value: 'running' }]"
      (chipRemove)="removedChip = $event"
      (opened)="openedCount = openedCount + 1"
      (apply)="appliedCount = appliedCount + 1"
      (reset)="resetCount = resetCount + 1"
    >
      <input class="host-control" />
    </bc-filter-drawer>
  `
})
class HostComponent {
  removedChip = '';
  openedCount = 0;
  appliedCount = 0;
  resetCount = 0;
}

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('FilterDrawer', () => {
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
      providers: [provideNzIcons([CloseOutline, FilterOutline])]
    }).compileComponents();

    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();
    return fixture;
  }

  function drawerButton(host: HTMLElement): HTMLButtonElement {
    return host.querySelector('.filter-drawer button') as HTMLButtonElement;
  }

  it('opens the drawer with projected controls and emits opened', async () => {
    const fixture = await setup();
    const host = fixture.nativeElement as HTMLElement;

    drawerButton(host).click();
    fixture.detectChanges();
    await tick();

    expect(fixture.componentInstance.openedCount).toBe(1);
    expect(document.querySelector('.ant-drawer-open .filter-drawer__body .host-control')).not.toBeNull();
  });

  it('applies and closes from the footer', async () => {
    const fixture = await setup();
    const host = fixture.nativeElement as HTMLElement;

    drawerButton(host).click();
    fixture.detectChanges();
    await tick();

    const buttons = document.querySelectorAll<HTMLButtonElement>('.filter-drawer__footer button');
    buttons[1].click();
    fixture.detectChanges();
    await tick();

    expect(fixture.componentInstance.appliedCount).toBe(1);
    expect(fixture.componentInstance.resetCount).toBe(0);
  });

  it('resets from the footer', async () => {
    const fixture = await setup();
    const host = fixture.nativeElement as HTMLElement;

    drawerButton(host).click();
    fixture.detectChanges();
    await tick();

    const buttons = document.querySelectorAll<HTMLButtonElement>('.filter-drawer__footer button');
    buttons[0].click();
    fixture.detectChanges();
    await tick();

    expect(fixture.componentInstance.resetCount).toBe(1);
  });

  it('re-emits chip removal', async () => {
    const fixture = await setup();
    const host = fixture.nativeElement as HTMLElement;

    const close = host.querySelector('.ant-tag .ant-tag-close-icon') as HTMLElement;
    expect(close).not.toBeNull();
    close.click();

    expect(fixture.componentInstance.removedChip).toBe('status');
  });
});
