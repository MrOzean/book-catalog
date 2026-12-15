import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { LeftOutline, RightOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { NzSliderComponent } from 'ng-zorro-antd/slider';

import { ReaderFooter, ReaderFooterMode } from './reader-footer';

@Component({
  imports: [ReaderFooter],
  template: `
    <bc-reader-footer
      [mode]="mode()"
      [progress]="42"
      (previous)="previousCount = previousCount + 1"
      (next)="nextCount = nextCount + 1"
      (seek)="seekValue = $event"
    />
  `
})
class HostComponent {
  readonly mode = signal<ReaderFooterMode>('full');
  previousCount = 0;
  nextCount = 0;
  seekValue = 0;
}

describe('ReaderFooter', () => {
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
      providers: [provideNzIcons([LeftOutline, RightOutline])]
    }).compileComponents();

    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    return fixture;
  }

  it('forwards page buttons and numeric seek', async () => {
    const fixture = await setup();
    const host = fixture.nativeElement as HTMLElement;
    const buttons = host.querySelectorAll<HTMLButtonElement>('.reader__footer button');

    buttons[0].click();
    buttons[1].click();
    fixture.debugElement.query(By.directive(NzSliderComponent)).triggerEventHandler('nzOnAfterChange', 63);

    expect(fixture.componentInstance.previousCount).toBe(1);
    expect(fixture.componentInstance.nextCount).toBe(1);
    expect(fixture.componentInstance.seekValue).toBe(63);
    expect(host.querySelector('.reader__progress')?.textContent?.trim()).toBe('42%');
  });

  it('renders only the selected compact representation', async () => {
    const fixture = await setup();
    fixture.componentInstance.mode.set('bar');
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.querySelector('.reader__footer')).toBeNull();
    expect((host.querySelector<HTMLElement>('.reader__progressbar-fill'))?.style.width).toBe('42%');

    fixture.componentInstance.mode.set('off');
    fixture.detectChanges();
    expect(host.querySelector('.reader__progressbar')).toBeNull();
  });
});
