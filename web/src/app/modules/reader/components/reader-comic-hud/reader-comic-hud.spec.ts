import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { LeftOutline, MinusOutline, PlusOutline, RightOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { ReaderComicHud } from './reader-comic-hud';

@Component({
  imports: [ReaderComicHud],
  template: `
    <bc-reader-comic-hud
      [zoomVisible]="zoomVisible()"
      [zoom]="zoom()"
      [previousIssueVisible]="prevVisible()"
      [nextIssueVisible]="nextVisible()"
      (zoomIn)="events.push('in')"
      (zoomOut)="events.push('out')"
      (zoomReset)="events.push('reset')"
      (previousIssue)="events.push('prev')"
      (nextIssue)="events.push('next')"
    />
  `
})
class HostComponent {
  readonly zoomVisible = signal(true);
  readonly zoom = signal(1.25);
  readonly prevVisible = signal(true);
  readonly nextVisible = signal(true);
  readonly events: string[] = [];
}

describe('ReaderComicHud', () => {
  it('renders zoom percentage and forwards HUD actions', async () => {
    await TestBed.configureTestingModule({
      imports: [
        HostComponent,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [provideNzIcons([LeftOutline, MinusOutline, PlusOutline, RightOutline])]
    }).compileComponents();

    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('.comic-hud__zoom-reset')?.textContent?.trim()).toBe('125%');
    expect(host.querySelectorAll('.comic-hud__issue-btn')).toHaveLength(2);

    host.querySelectorAll<HTMLButtonElement>('.comic-hud__zoom button').forEach((btn) => btn.click());
    host.querySelectorAll<HTMLButtonElement>('.comic-hud__issue-btn').forEach((btn) => btn.click());
    expect(fixture.componentInstance.events).toEqual(['out', 'reset', 'in', 'prev', 'next']);

    fixture.componentInstance.zoomVisible.set(false);
    fixture.componentInstance.prevVisible.set(false);
    fixture.componentInstance.nextVisible.set(false);
    fixture.detectChanges();
    expect(host.querySelector('.comic-hud__zoom')).toBeNull();
    expect(host.querySelector('.comic-hud__issues')).toBeNull();
  });
});
