import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CloseOutline,
  DeleteOutline,
  DownOutline,
  PlusOutline,
  QuestionCircleOutline,
  UpOutline,
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { AuthStore } from '@app/services/auth/auth-store';
import { ReadingStateService } from '@app/services/reading/reading.service';
import {
  ShelfDoc,
  ShelfItemDoc,
  ShelvesStore,
} from '@app/services/reading/shelves.service';
import { SyncGateway } from '@app/services/sync/sync-gateway.service';
import { ShelvesPanel } from './shelves-panel';

const tick = async (): Promise<void> => {
  for (let i = 0; i < 6; i += 1) {
    await new Promise((resolve) => setTimeout(resolve));
  }
};

const SHELF: ShelfDoc = {
  id: 'shelf-1',
  userId: 'user-1',
  name: 'Избранное',
  description: '',
  version: 0,
  createdAt: '2026-12-01T10:00:00Z',
  updatedAt: '2026-12-01T10:00:00Z',
  deviceId: 'dev-1',
  dirty: true,
};

function itemDoc(id: string, publicationId: string, position: string): ShelfItemDoc {
  return {
    id,
    userId: 'user-1',
    shelfId: SHELF.id,
    publicationId,
    position,
    addedAt: '2026-12-01T10:00:00Z',
    version: 0,
    updatedAt: '2026-12-01T10:00:00Z',
    deviceId: 'dev-1',
    dirty: true,
  };
}

describe('ShelvesPanel', () => {
  async function setup() {
    TestBed.resetTestingModule();
    document.querySelectorAll('.cdk-overlay-container').forEach((el) => {
      el.innerHTML = '';
    });
    let shelves = [SHELF];
    let items = [itemDoc('item-1', 'pub-1', '00000001'), itemDoc('item-2', 'pub-2', '00000002')];
    const deleteShelf = vi.fn(async (id: string) => {
      shelves = shelves.filter((shelf) => shelf.id !== id);
      items = items.filter((item) => item.shelfId !== id);
    });
    const removeFromShelf = vi.fn(async (id: string) => {
      items = items.filter((item) => item.id !== id);
    });
    const store = {
      listShelves: vi.fn(async () => shelves),
      listItems: vi.fn(async () => items),
      hydratePublications: vi.fn(async () => new Map()),
      deleteShelf,
      removeFromShelf,
      createShelf: vi.fn(),
      updateShelf: vi.fn(),
      reorderShelf: vi.fn(),
    };

    TestBed.configureTestingModule({
      imports: [
        ShelvesPanel,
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
          DownOutline,
          PlusOutline,
          QuestionCircleOutline,
          UpOutline,
        ]),
        { provide: ShelvesStore, useValue: store },
        { provide: ReadingStateService, useValue: { enabled: signal(true) } },
        { provide: AuthStore, useValue: { user: signal(null) } },
        { provide: SyncGateway, useValue: { onDidApply: () => () => undefined } },
      ],
    });
    return { store };
  }



  it('canonicalizes empty selection to URL and restores the selected shelf from input', async () => {
    const { store } = await setup();
    const fixture = TestBed.createComponent(ShelvesPanel);
    const changes: Array<{ id: string; replace: boolean }> = [];
    fixture.componentInstance.selectionChange.subscribe((event) => changes.push(event));
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    expect(changes).toContainEqual({ id: 'shelf-1', replace: true });
    expect(store.listItems).toHaveBeenCalledWith('shelf-1');
    const active = fixture.nativeElement.querySelector('.shelves-panel__shelf--active');
    expect(active?.textContent).toContain('Избранное');
  });

  it('confirms removal of a single shelf item via bc-confirm', async () => {
    const { store } = await setup();
    const fixture = TestBed.createComponent(ShelvesPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const row = fixture.nativeElement.querySelector('.shelves-panel__row');
    const trigger = row.querySelector('bc-confirm button') as HTMLButtonElement;
    expect(trigger).not.toBeNull();

    trigger.click();
    await tick();
    fixture.detectChanges();
    expect(store.removeFromShelf).not.toHaveBeenCalled();

    const ok = document.querySelector<HTMLButtonElement>(
      '.ant-popover-buttons .ant-btn-primary',
    );
    ok!.click();
    await tick();
    fixture.detectChanges();

    expect(store.removeFromShelf).toHaveBeenCalledWith('item-1');
    expect(fixture.componentInstance['rows']()).toHaveLength(1);
  });

  it('removes selected shelf items in bulk after confirmation', async () => {
    const { store } = await setup();
    const fixture = TestBed.createComponent(ShelvesPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    fixture.componentInstance['toggleAllItems'](true);
    fixture.detectChanges();
    expect(fixture.componentInstance['selectedItemCount']()).toBe(2);

    const bulkTrigger = fixture.nativeElement.querySelector(
      '.shelves-panel__bulk bc-confirm button',
    ) as HTMLButtonElement;
    expect(bulkTrigger).not.toBeNull();
    bulkTrigger.click();
    await tick();
    fixture.detectChanges();

    const ok = document.querySelector<HTMLButtonElement>(
      '.ant-popover-buttons .ant-btn-primary',
    );
    ok!.click();
    await tick();
    fixture.detectChanges();

    expect(store.removeFromShelf).toHaveBeenCalledWith('item-1');
    expect(store.removeFromShelf).toHaveBeenCalledWith('item-2');
    expect(fixture.componentInstance['rows']()).toEqual([]);
    expect(fixture.componentInstance['selectedItemCount']()).toBe(0);
  });

  it('confirms shelf deletion via bc-confirm', async () => {
    const { store } = await setup();
    const fixture = TestBed.createComponent(ShelvesPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const trigger = fixture.nativeElement.querySelector(
      '.shelves-panel__shelf bc-confirm button',
    ) as HTMLButtonElement;
    expect(trigger).not.toBeNull();
    trigger.click();
    await tick();
    fixture.detectChanges();

    const ok = document.querySelector<HTMLButtonElement>(
      '.ant-popover-buttons .ant-btn-primary',
    );
    ok!.click();
    await tick();
    fixture.detectChanges();

    expect(store.deleteShelf).toHaveBeenCalledWith(SHELF.id);
  });
});
