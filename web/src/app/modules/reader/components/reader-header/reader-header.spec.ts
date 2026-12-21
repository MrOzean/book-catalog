import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CloseOutline,
  FlagFill,
  FlagOutline,
  HighlightOutline,
  LeftOutline,
  MenuOutline,
  RightOutline,
  SearchOutline,
  SettingOutline,
  UpOutline,
  ZoomInOutline
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { ReaderHeader, ReaderHeaderFooterMode, ReaderHeaderMode } from './reader-header';

@Component({
  imports: [ReaderHeader],
  template: `
    <bc-reader-header
      [headerMode]="headerMode()"
      [footerMode]="footerMode()"
      title="Название книги"
      [progress]="37"
      [backLink]="['/catalog', 'book-1']"
      [canGoBack]="true"
      [canGoForward]="true"
      [annotationsEnabled]="true"
      [bookmarked]="true"
      [searchAvailable]="true"
      [tocAvailable]="true"
      [headerPeek]="headerPeek()"
      (historyBack)="events.push('historyBack')"
      (historyForward)="events.push('historyForward')"
      (search)="events.push('search')"
      (bookmark)="events.push('bookmark')"
      (annotations)="events.push('annotations')"
      (toc)="events.push('toc')"
      (settings)="events.push('settings')"
      (headerPeekChange)="headerPeek.set($event)"
    />
  `
})
class HostComponent {
  readonly headerMode = signal<ReaderHeaderMode>('full');
  readonly footerMode = signal<ReaderHeaderFooterMode>('full');
  readonly headerPeek = signal(false);
  readonly events: string[] = [];
}

describe('ReaderHeader', () => {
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
      providers: [
        provideRouter([]),
        provideNzIcons([
          CloseOutline,
          FlagFill,
          FlagOutline,
          HighlightOutline,
          LeftOutline,
          MenuOutline,
          RightOutline,
          SearchOutline,
          SettingOutline,
          UpOutline,
          ZoomInOutline
        ])
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    return fixture;
  }

  it('renders the full bar and forwards all actions', async () => {
    const fixture = await setup();
    const host = fixture.nativeElement as HTMLElement;

    expect(host.querySelector('.reader__title')?.textContent?.trim()).toBe('Название книги');
    expect(host.querySelector('.reader__back-text')).not.toBeNull();
    expect(host.querySelector('.reader__bar-progress')).toBeNull();
    expect(host.querySelector('.reader__action--active')).not.toBeNull();

    const buttons = host.querySelectorAll<HTMLButtonElement>('.reader__bar button');
    buttons.forEach((button) => button.click());
    expect(fixture.componentInstance.events).toEqual([
      'historyBack',
      'historyForward',
      'search',
      'bookmark',
      'annotations',
      'toc',
      'settings'
    ]);
  });

  it('shows progress in the bar when the full footer is disabled', async () => {
    const fixture = await setup();
    fixture.componentInstance.footerMode.set('bar');
    fixture.componentInstance.headerMode.set('compact');
    fixture.detectChanges();

    const host = fixture.nativeElement as HTMLElement;
    expect(host.querySelector('.reader__bar--compact')).not.toBeNull();
    expect(host.querySelector('.reader__bar-progress')?.textContent?.trim()).toBe('37%');
    expect(host.querySelector('.reader__back-text')).toBeNull();
  });

  it('opens the hidden header from the hotzone and hides it on mouseleave', async () => {
    const fixture = await setup();
    fixture.componentInstance.headerMode.set('hidden');
    fixture.detectChanges();
    const host = fixture.nativeElement as HTMLElement;

    const hotzone = host.querySelector<HTMLElement>('.reader__hotzone');
    expect(hotzone).not.toBeNull();
    hotzone!.dispatchEvent(new Event('mouseenter'));
    expect(fixture.componentInstance.headerPeek()).toBe(true);
    fixture.detectChanges();

    const overlay = host.querySelector<HTMLElement>('.reader__bar--overlay');
    expect(overlay).not.toBeNull();
    overlay!.dispatchEvent(new Event('mouseleave'));
    expect(fixture.componentInstance.headerPeek()).toBe(false);
  });
});
