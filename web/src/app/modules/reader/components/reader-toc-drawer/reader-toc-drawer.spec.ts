import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';

import { ReaderTocDrawer, ReaderTocEntry } from './reader-toc-drawer';

@Component({
  imports: [ReaderTocDrawer],
  template: `
    <bc-reader-toc-drawer
      [open]="true"
      [items]="items"
      currentHref="#child"
      (openChange)="openValues.push($event)"
      (goTo)="selected = $event"
    />
  `
})
class HostComponent {
  readonly items: ReaderTocEntry[] = [
    { label: 'Часть', href: '#part', subitems: [{ label: 'Глава', href: '#child' }] }
  ];
  readonly openValues: boolean[] = [];
  selected: ReaderTocEntry | null = null;
}

const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve));

describe('ReaderTocDrawer', () => {
  async function setup() {
    await TestBed.configureTestingModule({
      imports: [
        HostComponent,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ]
    }).compileComponents();

    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();
    return fixture;
  }

  it('renders nested entries and marks the current href', async () => {
    await setup();
    const items = document.querySelectorAll<HTMLButtonElement>('.reader__toc-item');

    expect(items.length).toBe(2);
    expect(items[0].classList.contains('reader__toc-item--active')).toBe(false);
    expect(items[1].classList.contains('reader__toc-item--active')).toBe(true);
    expect(items[1].style.paddingLeft).toBe('24px');
  });

  it('emits the selected entry and closes the drawer', async () => {
    const fixture = await setup();
    const child = document.querySelectorAll<HTMLButtonElement>('.reader__toc-item')[1];
    child.click();

    expect(fixture.componentInstance.selected?.href).toBe('#child');
    expect(fixture.componentInstance.openValues).toEqual([false]);
  });
});
