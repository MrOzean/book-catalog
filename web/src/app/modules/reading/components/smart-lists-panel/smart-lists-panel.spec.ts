import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CloseOutline,
  DeleteOutline,
  EditOutline,
  PlusOutline,
  QuestionCircleOutline,
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SmartListDoc, SmartListsStore } from '@app/services/reading/shelves.service';
import { ReadingPrefs } from '../../reading-prefs';
import { SmartListsPanel } from './smart-lists-panel';

const tick = async (): Promise<void> => {
  for (let i = 0; i < 6; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

function listDoc(id: string, name: string): SmartListDoc {
  return {
    id,
    userId: 'user-1',
    name,
    rule: {},
    version: 0,
    createdAt: '2026-12-01T10:00:00Z',
    updatedAt: '2026-12-01T10:00:00Z',
    deviceId: 'dev-1',
    dirty: true,
  };
}

describe('SmartListsPanel', () => {
  async function setup() {
    TestBed.resetTestingModule();
    document.querySelectorAll('.cdk-overlay-container').forEach((el) => {
      el.innerHTML = '';
    });
    let docs = [listDoc('list-1', 'Фантастика'), listDoc('list-2', 'История')];
    const remove = vi.fn(async (id: string) => {
      docs = docs.filter((doc) => doc.id !== id);
    });
    const store = {
      list: vi.fn(async () => docs),
      remove,
      loadResults: vi.fn(async () => ({ items: [], hasMore: false, fromCache: false })),
    };

    TestBed.configureTestingModule({
      imports: [
        SmartListsPanel,
        TranslocoTestingModule.forRoot({
          langs: { ru: {}, en: {} },
          preloadLangs: true,
          translocoConfig: { availableLangs: ['ru', 'en'], defaultLang: 'ru' },
        }),
      ],
      providers: [
        provideRouter([]),
        provideNzI18n(ru_RU),
        provideNzIcons([
          CloseOutline,
          DeleteOutline,
          EditOutline,
          PlusOutline,
          QuestionCircleOutline,
        ]),
        { provide: SmartListsStore, useValue: store },
        { provide: ReadingStateService, useValue: { enabled: signal(true) } },
        { provide: GenreDictionary, useValue: { nodes: signal([]) } },
      ],
    });
    return { store };
  }

  it('confirms deletion of a single smart list via bc-confirm', async () => {
    await setup();
    const fixture = TestBed.createComponent(SmartListsPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const card = fixture.nativeElement.querySelector('.smart-lists__card');
    const trigger = card.querySelector('bc-confirm button') as HTMLButtonElement;
    expect(trigger).not.toBeNull();
    expect(fixture.componentInstance['lists']()).toHaveLength(2);

    trigger.click();
    await tick();
    fixture.detectChanges();

    const ok = document.querySelector<HTMLButtonElement>(
      '.ant-popover-buttons .ant-btn-primary',
    );
    expect(ok).not.toBeNull();
    ok!.click();
    await tick();
    fixture.detectChanges();

    expect(fixture.componentInstance['lists']().map((doc: SmartListDoc) => doc.id)).toEqual(['list-2']);
  });

  it('deletes selected smart lists in bulk after confirmation', async () => {
    await setup();
    const fixture = TestBed.createComponent(SmartListsPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    fixture.componentInstance['toggleAllSelected'](true);
    fixture.detectChanges();
    expect(fixture.componentInstance['selectedCount']()).toBe(2);

    const bulkTrigger = fixture.nativeElement.querySelector(
      '.smart-lists__bulk bc-confirm button',
    ) as HTMLButtonElement;
    expect(bulkTrigger).not.toBeNull();
    bulkTrigger.click();
    await tick();
    fixture.detectChanges();
    expect(fixture.componentInstance['lists']()).toHaveLength(2);

    const ok = document.querySelector<HTMLButtonElement>(
      '.ant-popover-buttons .ant-btn-primary',
    );
    ok!.click();
    await tick();
    fixture.detectChanges();

    expect(fixture.componentInstance['lists']()).toEqual([]);
    expect(fixture.componentInstance['selectedCount']()).toBe(0);
  });

  it('emits URL query changes for selected list and page and restores them from inputs', async () => {
    const { store } = await setup();
    const fixture = TestBed.createComponent(SmartListsPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const changes: Array<{ id: string; page: number; replace: boolean }> = [];
    fixture.componentInstance.queryChange.subscribe((event) => changes.push(event));

    fixture.componentInstance['openList'](listDoc('list-2', 'История'), 2);
    expect(changes).toEqual([{ id: 'list-2', page: 2, replace: false }]);

    fixture.componentRef.setInput('listId', 'list-2');
    fixture.componentRef.setInput('listPage', 2);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    expect(store.loadResults).toHaveBeenCalledWith('list-2', 2, 20);
    const active = fixture.nativeElement.querySelector('.smart-lists__card--active');
    expect(active?.textContent).toContain('История');
  });

  it('clears an unknown list id from the URL', async () => {
    await setup();
    const fixture = TestBed.createComponent(SmartListsPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const changes: Array<{ id: string; page: number; replace: boolean }> = [];
    fixture.componentInstance.queryChange.subscribe((event) => changes.push(event));
    fixture.componentRef.setInput('listId', 'missing-list');
    fixture.detectChanges();
    await tick();

    expect(changes).toContainEqual({ id: '', page: 1, replace: true });
  });

  it('renders smart list results as compact cards with covers and annotations by default', async () => {
    await setup();
    const fixture = TestBed.createComponent(SmartListsPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    fixture.componentRef.setInput('listId', 'list-1');
    fixture.detectChanges();
    await tick();
    fixture.componentInstance['items'].set([
      {
        id: 'pub-1',
        title: 'Солярис',
        authors: [{ name: 'Лем Станислав' }],
        annotation: 'Краткая аннотация книги.',
      },
    ]);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('.reading-split__side')).not.toBeNull();
    expect(element.querySelector('.smart-lists__items--grid')).toBeNull();
    expect(element.querySelector('.card--compact')).not.toBeNull();
    expect(element.querySelector('.card__annotation')?.textContent).toContain('Краткая аннотация');
    expect(element.querySelector('bc-add-to-shelf')).not.toBeNull();

    TestBed.inject(ReadingPrefs).setSmartListsView('grid');
    fixture.detectChanges();

    expect(element.querySelector('.smart-lists__items--grid')).not.toBeNull();
    expect(element.querySelector('.card--compact')).toBeNull();
    expect(element.querySelector('.smart-lists__item bc-publication-card')).not.toBeNull();
    expect(element.querySelector('.smart-lists__item bc-add-to-shelf')).not.toBeNull();
  });
});
