import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CheckOutline,
  CloseOutline,
  DeleteOutline,
  DownloadOutline,
  DownOutline,
  PlusOutline,
  QuestionCircleOutline,
  ReadOutline,
  UpOutline,
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { AuthStore } from '@app/services/auth/auth-store';
import { DownloadManager } from '@app/services/books/download-manager.service';
import { NetworkStatus } from '@app/services/network-status.service';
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
  async function setup(options: { withPublications?: boolean; items?: ShelfItemDoc[]; hydrateSeriesEmpty?: boolean } = {}) {
    TestBed.resetTestingModule();
    document.querySelectorAll('.cdk-overlay-container').forEach((el) => {
      el.innerHTML = '';
    });
    let shelves = [SHELF];
    let items = options.items ?? [itemDoc('item-1', 'pub-1', '00000001'), itemDoc('item-2', 'pub-2', '00000002')];
    const deleteShelf = vi.fn(async (id: string) => {
      shelves = shelves.filter((shelf) => shelf.id !== id);
      items = items.filter((item) => item.shelfId !== id);
    });
    const removeFromShelf = vi.fn(async (id: string) => {
      items = items.filter((item) => item.id !== id);
    });
    const online = signal(true);
    const localFiles = new Set<string>();
    const store = {
      listShelves: vi.fn(async () => shelves),
      listItems: vi.fn(async () => items),
      hydratePublications: vi.fn(async (ids: string[]) =>
        options.withPublications
          ? new Map(
              ids.map((id) => [
                id,
                {
                  id,
                  title: id === 'pub-1' ? 'Batman #12' : `Book ${id}`,
                  seriesName: id === 'pub-1' ? 'Batman' : undefined,
                  seriesNumber: id === 'pub-1' ? '12' : undefined,
                  comic: id === 'pub-1' ? { number: '12' } : undefined,
                  authors: [],
                  file: { id: `file-${id}`, format: id === 'pub-1' ? 'cbz' : 'fb2', availability: 'available' },
                },
              ]),
            )
          : new Map(),
      ),
      hydrateSeries: vi.fn(async (ids: string[]) =>
        options.hydrateSeriesEmpty
          ? new Map()
          : new Map(
              ids.map((id) => [
                id,
                { id, name: `Series ${id}`, medium: 'manga', publisher: 'Shueisha' },
              ]),
            ),
      ),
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
          CheckOutline,
          CloseOutline,
          DeleteOutline,
          DownloadOutline,
          DownOutline,
          PlusOutline,
          QuestionCircleOutline,
          ReadOutline,
          UpOutline,
        ]),
        { provide: ShelvesStore, useValue: store },
        { provide: ReadingStateService, useValue: { enabled: signal(true) } },
        { provide: AuthStore, useValue: { user: signal(null) } },
        {
          provide: DownloadManager,
          useValue: {
            items: signal([]),
            ready: vi.fn(async () => undefined),
            checkLocal: vi.fn(async () => new Set(localFiles)),
          },
        },
        { provide: NetworkStatus, useValue: { online } },
        { provide: SyncGateway, useValue: { onDidApply: () => () => undefined } },
      ],
    });
    return { store, online, localFiles };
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

  it('renders comic meta line and read availability offline', async () => {
    const { online, localFiles } = await setup({ withPublications: true });
    const fixture = TestBed.createComponent(ShelvesPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const firstRow = fixture.nativeElement.querySelector('.shelves-panel__row') as HTMLElement;
    expect(firstRow.querySelector('.shelves-panel__meta')?.textContent).toContain('Batman · #12');
    const readAnchor = firstRow.querySelector('.shelves-panel__actions a[nztype="primary"]') as HTMLAnchorElement;
    expect(readAnchor?.getAttribute('href')).toContain('/read/');

    // Офлайн без локального файла — заблокированная кнопка с подсказкой.
    online.set(false);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();
    const disabled = firstRow.querySelector('.shelves-panel__actions button[nztype="primary"][disabled]') as HTMLButtonElement;
    expect(disabled).not.toBeNull();

    // Файл на устройстве — кнопка чтения активна и офлайн.
    localFiles.add('file-pub-1');
    fixture.componentInstance['refreshLocalAvailability']();
    await tick();
    fixture.detectChanges();
    expect(firstRow.querySelector('.shelves-panel__actions button[nztype="primary"][disabled]')).toBeNull();
  });

  it('renders series rows with badge and series link and removes them without read controls', async () => {
    const seriesItem: ShelfItemDoc = {
      id: 'series-item-1',
      userId: 'user-1',
      shelfId: SHELF.id,
      seriesId: 'series-1',
      position: '00000002',
      addedAt: '2026-12-01T10:00:00Z',
      version: 0,
      updatedAt: '2026-12-01T10:00:00Z',
      deviceId: 'dev-1',
      dirty: true,
    };
    const { store } = await setup({
      withPublications: true,
      items: [itemDoc('item-1', 'pub-1', '00000001'), seriesItem],
    });
    const fixture = TestBed.createComponent(ShelvesPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const rows = fixture.nativeElement.querySelectorAll('.shelves-panel__row') as NodeListOf<HTMLElement>;
    expect(rows.length).toBe(2);
    const row = rows[1];
    expect(row.getAttribute('data-publication-id')).toBe('series-1');
    expect(row.querySelector('nz-tag')?.textContent).toContain('filter.series');
    const link = row.querySelector('a.shelves-panel__title') as HTMLAnchorElement;
    expect(link.getAttribute('href')).toContain('/comics/series/series-1');
    expect(link.textContent).toContain('Series series-1');
    expect(row.textContent).toContain('Shueisha');
    // У строки серии нет кнопок чтения файла и сохранения выпуска.
    expect(row.querySelector('bc-save-offline-button')).toBeNull();
    expect(row.querySelector('bc-add-to-shelf')).toBeNull();

    // Перестановка вверх работает и перезагружает смешанный состав.
    (row.querySelectorAll('button.shelves-panel__move')[0] as HTMLButtonElement).click();
    await tick();
    fixture.detectChanges();
    expect(store.reorderShelf).toHaveBeenCalledWith(SHELF.id, ['series-item-1', 'item-1']);

    // Удаление серии из полки по ID строки (после реальной перестановки порядок в rows не менялся).
    const confirmTrigger = row.querySelector('bc-confirm button') as HTMLButtonElement;
    confirmTrigger.click();
    await tick();
    fixture.detectChanges();
    const ok = document.querySelector<HTMLButtonElement>('.ant-popover-buttons .ant-btn-primary');
    ok!.click();
    await tick();
    fixture.detectChanges();
    expect(store.removeFromShelf).toHaveBeenCalledWith('series-item-1');
  });

  it('uses local seriesName hint fallback when series hydration returns nothing (offline)', async () => {
    const seriesItem: ShelfItemDoc = {
      id: 'series-item-offline',
      userId: 'user-1',
      shelfId: SHELF.id,
      seriesId: 'series-offline',
      seriesName: 'Offline Series',
      position: '00000001',
      addedAt: '2026-12-01T10:00:00Z',
      version: 0,
      updatedAt: '2026-12-01T10:00:00Z',
      deviceId: 'dev-1',
      dirty: true,
    };
    await setup({ items: [seriesItem], hydrateSeriesEmpty: true });
    const fixture = TestBed.createComponent(ShelvesPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const row = fixture.nativeElement.querySelector('.shelves-panel__row') as HTMLElement;
    expect(row.querySelector('.shelves-panel__info--missing')).toBeNull();
    expect(row.querySelector('a.shelves-panel__title')?.textContent).toContain('Offline Series');
    expect(row.querySelector('a.shelves-panel__title')?.getAttribute('href')).toContain(
      '/comics/series/series-offline',
    );
  });
});
