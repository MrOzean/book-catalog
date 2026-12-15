import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { CloseCircleFill, InfoCircleFill, WarningFill } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { ReaderOverlayState, ReaderStateOverlay } from './reader-state-overlay';

@Component({
  imports: [ReaderStateOverlay],
  template: `<bc-reader-state-overlay [state]="state" (retry)="retryCount = retryCount + 1" />`
})
class HostComponent {
  state: ReaderOverlayState = 'loading';
  retryCount = 0;
}

describe('ReaderStateOverlay', () => {
  async function setup(state: ReaderOverlayState) {
    await TestBed.configureTestingModule({
      imports: [
        HostComponent,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [provideRouter([]), provideNzIcons([CloseCircleFill, InfoCircleFill, WarningFill])]
    }).compileComponents();

    const fixture = TestBed.createComponent(HostComponent);
    fixture.componentInstance.state = state;
    fixture.detectChanges();
    return fixture;
  }

  it('renders nothing for the ready state', async () => {
    const fixture = await setup('ready');
    expect((fixture.nativeElement as HTMLElement).querySelector('.reader__overlay')).toBeNull();
  });

  it('emits retry from the error state', async () => {
    const fixture = await setup('error');
    const button = (fixture.nativeElement as HTMLElement).querySelector<HTMLButtonElement>('.reader__overlay button');

    expect(button).not.toBeNull();
    button!.click();
    expect(fixture.componentInstance.retryCount).toBe(1);
  });

  it('links the offline state to downloaded books', async () => {
    const fixture = await setup('offline');
    const link = (fixture.nativeElement as HTMLElement).querySelector<HTMLAnchorElement>('.reader__overlay a');

    expect(link?.getAttribute('href')).toBe('/reading?tab=downloads');
  });
});
