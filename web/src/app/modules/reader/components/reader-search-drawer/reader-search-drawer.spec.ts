import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { TranslocoTestingModule } from '@jsverse/transloco';
import { CloseCircleFill, CloseOutline, SearchOutline } from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';

import { toLocator } from '@app/services/reading/reader-locator';
import type { ReaderSearchErrorCode, ReaderSearchMatch, ReaderSearchSettings } from '../../reader-contract';
import { readerLocatorKey } from '../../reader-contract';
import type { ReaderSearchGroup, ReaderSearchStatus } from '../../reader-search-session';
import { ReaderSearchDrawer } from './reader-search-drawer';

const FIRST: ReaderSearchMatch = {
  locator: toLocator('/6/0!/4/1'),
  sectionIndex: 0,
  fraction: 0.37,
  excerpt: { pre: 'Первый ', match: 'мир', post: ' и ещё' }
};
const SECOND: ReaderSearchMatch = {
  locator: toLocator('/6/1!/4/2'),
  sectionIndex: 1,
  fraction: 0.82,
  excerpt: { pre: '', match: 'мир', post: '' }
};

@Component({
  imports: [ReaderSearchDrawer],
  template: `
    <bc-reader-search-drawer
      [open]="open()"
      [focusTick]="focusTick()"
      [query]="query()"
      [settings]="settings()"
      [status]="status()"
      [error]="error()"
      [groups]="groups()"
      [total]="total()"
      [progress]="progress()"
      [activeKey]="activeKey()"
      (queryChange)="queryEvents.push($event)"
      (settingsChange)="settingsEvents.push($event)"
      (goTo)="selected = $event"
      (next)="events.push('next')"
      (prev)="events.push('prev')"
      (close)="events.push('close')"
    />
  `
})
class HostComponent {
  readonly open = signal(true);
  readonly focusTick = signal(0);
  readonly query = signal('мир');
  readonly settings = signal<ReaderSearchSettings>({
    mode: 'text',
    scope: 'book',
    matchCase: false,
    matchWholeWords: false,
    matchDiacritics: false
  });
  readonly status = signal<ReaderSearchStatus>('done');
  readonly error = signal<ReaderSearchErrorCode | null>(null);
  readonly groups = signal<ReaderSearchGroup[]>([
    { key: 'section-0', sectionIndex: 0, label: 'Глава 1', items: [FIRST] },
    { key: 'section-1', sectionIndex: 1, label: '', items: [SECOND] }
  ]);
  readonly total = signal(2);
  readonly progress = signal({ scanned: 1, total: 2 });
  readonly activeKey = signal<string | null>(readerLocatorKey(FIRST.locator));
  readonly queryEvents: string[] = [];
  readonly settingsEvents: Partial<ReaderSearchSettings>[] = [];
  readonly events: string[] = [];
  selected: ReaderSearchMatch | null = null;
}

const tick = async (): Promise<void> => {
  for (let i = 0; i < 3; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

const translations = {
  reader: {
    search: {
      title: 'Поиск по книге',
      open: 'Поиск по книге',
      inputAria: 'Текст для поиска',
      placeholder: 'Найти в книге',
      clear: 'Очистить',
      scopeAria: 'Область поиска',
      scopeBook: 'Вся книга',
      scopeSection: 'Текущая глава',
      regex: 'Регулярное выражение',
      matchCase: 'Учитывать регистр',
      matchWholeWords: 'Только целые слова',
      matchDiacritics: 'Учитывать диакритику',
      searching: 'Поиск…',
      progress: 'Проверено глав: {{scanned}} из {{total}}',
      found: 'Найдено: {{count}}',
      empty: 'Ничего не найдено.',
      section: 'Раздел {{index}}',
      error: {
        'invalid-regex': 'Некорректное регулярное выражение',
        'search-failed': 'Не удалось выполнить поиск.'
      }
    }
  }
};

describe('ReaderSearchDrawer', () => {
  async function setup() {
    await TestBed.configureTestingModule({
      imports: [
        HostComponent,
        TranslocoTestingModule.forRoot({
          langs: { ru: translations, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' }
        })
      ],
      providers: [provideNzIcons([CloseCircleFill, CloseOutline, SearchOutline])]
    }).compileComponents();

    const fixture = TestBed.createComponent(HostComponent);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();
    return fixture;
  }

  it('renders grouped results with snippets, book percentages and active item', async () => {
    const fixture = await setup();
    const groups = document.querySelectorAll('.search__group');
    expect(groups).toHaveLength(2);
    expect(groups[0].querySelector('.search__group-title')?.textContent?.trim()).toBe('Глава 1');
    expect(groups[1].querySelector('.search__group-title')?.textContent?.trim()).toBe('Раздел 2');
    const snippets = document.querySelectorAll('.search__snippet');
    expect(snippets[0].querySelector('mark')?.textContent).toBe('мир');
    expect(snippets[0].textContent).toContain('Первый мир и ещё');
    const positions = Array.from(document.querySelectorAll('.search__position')).map((el) =>
      el.textContent?.trim()
    );
    expect(positions).toEqual(['37%', '82%']);
    expect(document.querySelectorAll('.search__item')[0].classList.contains('search__item--active')).toBe(true);
    expect(document.querySelector('.search__count')?.textContent).toContain('2');
  });

  it('keeps a long chapter title out of the group heading layout via ellipsis + title', async () => {
    const fixture = await setup();
    const longLabel = `Очень длинное название главы ${'слово '.repeat(120)}`;
    fixture.componentInstance.groups.set([
      { key: 'section-0', sectionIndex: 0, label: longLabel, items: [FIRST] }
    ]);
    fixture.detectChanges();
    await tick();
    const title = document.querySelector<HTMLElement>('.search__group-title');
    expect(title?.textContent?.trim()).toBe(longLabel.trim());
    expect(title?.getAttribute('title')).toBe(longLabel);
  });

  it('emits the clicked match and forwards input keyboard shortcuts', async () => {
    const fixture = await setup();
    const items = document.querySelectorAll<HTMLButtonElement>('.search__item');
    items[1].click();
    expect(fixture.componentInstance.selected).toEqual(SECOND);

    const host = fixture.componentInstance;
    const input = document.querySelector<HTMLInputElement>('.search__field input')!;
    input.value = 'новый';
    input.dispatchEvent(new Event('input'));
    await tick();
    expect(host.queryEvents).toEqual(['новый']);

    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', shiftKey: true, bubbles: true }));
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    expect(host.events).toEqual(['next', 'prev', 'close']);
  });

  it('emits option changes and disables word/diacritics toggles in regex mode', async () => {
    const fixture = await setup();
    const checkboxes = document.querySelectorAll<HTMLInputElement>('.search__options input[type="checkbox"]');
    checkboxes[0].click();
    await tick();
    expect(fixture.componentInstance.settingsEvents).toContainEqual({ mode: 'regex' });

    fixture.componentInstance.settings.set({
      mode: 'regex',
      scope: 'book',
      matchCase: false,
      matchWholeWords: false,
      matchDiacritics: false
    });
    fixture.detectChanges();
    await tick();
    const updated = document.querySelectorAll<HTMLInputElement>('.search__options input[type="checkbox"]');
    expect(updated[2].disabled).toBe(true);
    expect(updated[3].disabled).toBe(true);

    const radio = document.querySelectorAll<HTMLElement>('bc-radio-group .ant-radio-button-wrapper');
    radio[1].click();
    await tick();
    expect(fixture.componentInstance.settingsEvents).toContainEqual({ scope: 'section' });
  });

  it('shows error and empty states', async () => {
    const fixture = await setup();
    fixture.componentInstance.groups.set([]);
    fixture.componentInstance.total.set(0);
    fixture.componentInstance.error.set('invalid-regex');
    fixture.componentInstance.status.set('error');
    fixture.detectChanges();
    await tick();
    expect(document.querySelector('.search__error')?.textContent).toContain('Некорректное');

    fixture.componentInstance.error.set(null);
    fixture.componentInstance.status.set('empty');
    fixture.detectChanges();
    await tick();
    expect(document.querySelector('.search__empty')?.textContent).toContain('Ничего');
  });
});
