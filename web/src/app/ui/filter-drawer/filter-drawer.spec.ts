import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { FilterOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { FilterDrawer } from './filter-drawer';

@Component({
  imports: [FilterDrawer],
  template: `
    <bc-filter-drawer
      [activeCount]="2"
      (opened)="openedCount = openedCount + 1"
      (apply)="appliedCount = appliedCount + 1"
      (reset)="resetCount = resetCount + 1"
    >
      <input class="host-control" />
    </bc-filter-drawer>
  `
})
class HostComponent {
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
      providers: [provideNzIcons([FilterOutline])]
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
});
