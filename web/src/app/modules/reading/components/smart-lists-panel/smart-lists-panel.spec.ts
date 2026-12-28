import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';

import { TranslocoTestingModule } from '@jsverse/transloco';
import {
  CheckOutline,
  ClearOutline,
  CloseOutline,
  ColumnWidthOutline,
  DeleteOutline,
  DownOutline,
  EditOutline,
  MinusOutline,
  PlusOutline,
  QuestionCircleOutline,
  SearchOutline,
} from '@ant-design/icons-angular/icons';
import { provideNzIcons } from 'ng-zorro-antd/icon';
import { provideNzI18n, ru_RU } from 'ng-zorro-antd/i18n';

import { GenreDictionary } from '@app/services/genres/genre-dictionary';
import { PublicationFacetValues } from '@app/services/publication-filters/publication-facet-values';
import { ReadingStateService } from '@app/services/reading/reading.service';
import { SmartListDoc, SmartListsStore } from '@app/services/reading/shelves.service';
import { ReadingPrefs } from '../../reading-prefs';
import { SmartListsFeedCache } from '../../smart-lists-feed-cache';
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
  async function setup(initialDocs?: SmartListDoc[]) {
    TestBed.resetTestingModule();
    document.querySelectorAll('.cdk-overlay-container').forEach((el) => {
      el.innerHTML = '';
    });
    let docs = initialDocs ?? [listDoc('list-1', 'Фантастика'), listDoc('list-2', 'История')];
    const remove = vi.fn(async (id: string) => {
      docs = docs.filter((doc) => doc.id !== id);
    });
    const store = {
      list: vi.fn(async () => docs),
      cachedLists: vi.fn((): SmartListDoc[] | null => null),
      remove,
      update: vi.fn(async () => undefined),
      create: vi.fn(async (name: string, rule: SmartListDoc['rule']) => ({
        ...listDoc('created', name),
        rule,
      })),
      loadResults: vi.fn<
        (
          id: string,
          page: number,
          pageSize: number,
          cursor?: string,
        ) => Promise<{
          items: Array<{ id: string; title: string }>;
          hasMore: boolean;
          nextCursor?: string;
          fromCache: boolean;
        }>
      >(async () => ({ items: [], hasMore: false, fromCache: false })),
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
        provideHttpClient(),
        provideHttpClientTesting(),
        provideNzI18n(ru_RU),
        provideNzIcons([
          CheckOutline,
          ClearOutline,
          CloseOutline,
          ColumnWidthOutline,
          DeleteOutline,
          DownOutline,
          EditOutline,
          MinusOutline,
          PlusOutline,
          QuestionCircleOutline,
          SearchOutline,
        ]),
        { provide: SmartListsStore, useValue: store },
        { provide: ReadingStateService, useValue: { enabled: signal(true) } },
        {
          provide: GenreDictionary,
          useValue: { nodes: signal([]), name: (code: string) => code },
        },
        {
          provide: PublicationFacetValues,
          useValue: {
            libraries: vi.fn(async (kind: string) =>
              kind === 'comics' ? [{ id: 'lib-comics', name: 'Комиксная библиотека', kind: 'comics' }] : [],
            ),
            languages: vi.fn(async () => []),
          },
        },
      ],
    });
    TestBed.inject(ReadingPrefs).setInfiniteScroll(false);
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

  it('accumulates smart list results by cursor in the infinite feed mode', async () => {
    const { store } = await setup();
    const first = { id: 'pub-1', title: 'Солярис' };
    const second = { id: 'pub-2', title: 'Пикник на обочине' };
    store.loadResults.mockImplementation(async (_id, _page, _size, cursor) => {
      if (cursor === 'cursor-1') {
        return { items: [second], hasMore: false, fromCache: false };
      }
      return { items: [first], hasMore: true, nextCursor: 'cursor-1', fromCache: false };
    });
    TestBed.inject(ReadingPrefs).setInfiniteScroll(true);
    const fixture = TestBed.createComponent(SmartListsPanel);
    const counted: number[] = [];
    fixture.componentInstance.loadedItemsChange.subscribe((count) => counted.push(count));
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    fixture.componentRef.setInput('listId', 'list-1');
    // В бесконечном режиме номер страницы из URL не используется.
    fixture.componentRef.setInput('listPage', 3);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    expect(store.loadResults).toHaveBeenCalledWith('list-1', 1, 20);
    expect(fixture.componentInstance['items']()).toHaveLength(1);
    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('.smart-lists__pager')).toBeNull();
    expect(element.querySelector('.smart-lists__sentinel')).not.toBeNull();

    fixture.componentInstance['loadMore']();
    await tick();
    fixture.detectChanges();

    expect(store.loadResults).toHaveBeenCalledWith('list-1', 1, 20, 'cursor-1');
    expect(fixture.componentInstance['items']()).toHaveLength(2);
    expect(fixture.componentInstance['hasMore']()).toBe(false);
    expect(counted).toEqual([1, 2]);
  });

  it('restores loaded infinite items in large chunks before reporting contentReady', async () => {
    const { store } = await setup();
    const first = Array.from({ length: 100 }, (_, index) => ({
      id: `pub-${index + 1}`,
      title: `Книга ${index + 1}`,
    }));
    const second = Array.from({ length: 20 }, (_, index) => ({
      id: `pub-${index + 101}`,
      title: `Книга ${index + 101}`,
    }));
    store.loadResults
      .mockResolvedValueOnce({
        items: first,
        hasMore: true,
        nextCursor: 'c100',
        fromCache: false,
      })
      .mockResolvedValueOnce({
        items: second,
        hasMore: false,
        nextCursor: '',
        fromCache: false,
      });
    TestBed.inject(ReadingPrefs).setInfiniteScroll(true);
    const fixture = TestBed.createComponent(SmartListsPanel);
    let ready = 0;
    const counted: number[] = [];
    fixture.componentInstance.loadedItemsChange.subscribe((count) => counted.push(count));
    fixture.componentInstance.contentReady.subscribe(() => {
      ready += 1;
    });
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    ready = 0;
    counted.length = 0;
    fixture.componentRef.setInput('listId', 'list-1');
    fixture.componentRef.setInput('restoreItems', 120);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    expect(store.loadResults).toHaveBeenNthCalledWith(1, 'list-1', 1, 100);
    expect(store.loadResults).toHaveBeenNthCalledWith(2, 'list-1', 1, 20, 'c100');
    expect(fixture.componentInstance['items']()).toHaveLength(120);
    expect(counted).toEqual([100, 120]);
    expect(ready).toBe(1);
    const cache = TestBed.inject(SmartListsFeedCache);
    expect(cache.getFeed('list-1')?.items).toHaveLength(120);
  });

  it('renders cached lists and results immediately while lists reload is pending', async () => {
    const { store } = await setup();
    TestBed.inject(ReadingPrefs).setInfiniteScroll(true);
    store.cachedLists.mockReturnValue([listDoc('list-1', 'Фантастика')]);
    store.list.mockReturnValue(new Promise(() => undefined));
    TestBed.inject(SmartListsFeedCache).appendFeedChunk('list-1', {
      requestedSize: 100,
      items: [{ id: 'pub-1', title: 'Солярис' }],
      hasMore: false,
      nextCursor: '',
    });

    const fixture = TestBed.createComponent(SmartListsPanel);
    fixture.componentRef.setInput('listId', 'list-1');
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelector('.smart-lists__card--active')?.textContent).toContain('Фантастика');
    expect(element.querySelector('.smart-lists__items')?.textContent).toContain('Солярис');
    expect(store.loadResults).not.toHaveBeenCalled();
  });

  it('renders the form with bc-input and shared filter controls and builds the full rule', async () => {
    await setup();
    const fixture = TestBed.createComponent(SmartListsPanel);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    fixture.componentInstance['startCreate']();
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const element = fixture.nativeElement as HTMLElement;
    expect(element.querySelectorAll('.smart-lists__form bc-input')).toHaveLength(2);
    expect(element.querySelector('.smart-lists__form bc-publication-filter-fields')).not.toBeNull();
    expect(element.querySelectorAll('.smart-lists__form bc-publication-filter-control')).toHaveLength(14);

    // Подсказки bc-suggest-input (автор/серия/ключевые слова) стартуют сразу.
    const http = TestBed.inject(HttpTestingController);
    for (const field of ['authors', 'series', 'keywords']) {
      http
        .expectOne(
          (r) => r.url.includes('/api/v1/search/filters') && r.url.includes(`field=${field}`),
        )
        .flush({ items: [] });
    }

    fixture.componentInstance['onQueryChange']('Солярис');
    fixture.componentInstance['onFiltersChange']({
      libraryId: ['lib-1'],
      format: ['fb2'],
      availability: 'available',
      language: ['ru'],
      author: ['Лем'],
      series: ['КиБ'],
      genre: ['sf'],
      keyword: ['космос'],
      isbn: ['978-5-17'],
      yearMin: 1990,
      yearMax: 2000,
      ratingMin: 8,
      hideDuplicates: true,
      hideRead: true,
      readingStatus: ['reading'],
    });

    expect(fixture.componentInstance['buildRule']()).toEqual({
      query: 'Солярис',
      libraryId: ['lib-1'],
      format: ['fb2'],
      availability: 'available',
      language: ['ru'],
      author: ['Лем'],
      series: ['КиБ'],
      genre: ['sf'],
      keyword: ['космос'],
      isbn: ['978-5-17'],
      yearMin: 1990,
      yearMax: 2000,
      ratingMin: 8,
      hideDuplicates: true,
      hideRead: true,
      readingStatus: ['reading'],
    });
  });

  it('restores smart list results from memory cache without network requests', async () => {
    const { store } = await setup();
    TestBed.inject(ReadingPrefs).setInfiniteScroll(true);
    TestBed.inject(SmartListsFeedCache).appendFeedChunk('list-1', {
      requestedSize: 100,
      items: [
        { id: 'pub-1', title: 'Солярис' },
        { id: 'pub-2', title: 'Пикник на обочине' },
      ],
      hasMore: false,
      nextCursor: '',
    });
    const fixture = TestBed.createComponent(SmartListsPanel);
    let ready = 0;
    fixture.componentInstance.contentReady.subscribe(() => {
      ready += 1;
    });
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    ready = 0;
    fixture.componentRef.setInput('listId', 'list-1');
    fixture.componentRef.setInput('restoreItems', 2);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    expect(store.loadResults).not.toHaveBeenCalled();
    expect(fixture.componentInstance['items']()).toHaveLength(2);
    expect(ready).toBe(1);
  });

  it('shows comic tag, links to /comics/issues and preserves kind/comic on edit', async () => {
    const comicList: SmartListDoc = {
      ...listDoc('list-comics', 'Манга от Kodansha'),
      rule: {
        kind: 'comics',
        comic: { mediums: ['manga'], publishers: ['Kodansha'] },
        libraryId: ['lib-comics'],
        sort: 'title',
        order: 'asc',
      },
    };
    const { store } = await setup([comicList]);
    const facetValues = TestBed.inject(PublicationFacetValues);
    const fixture = TestBed.createComponent(SmartListsPanel);
    fixture.componentRef.setInput('listId', 'list-comics');
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    const card = fixture.nativeElement.querySelector('.smart-lists__card') as HTMLElement;
    expect(card.querySelector('nz-tag')?.textContent).toContain('reading.smartLists.kindComics');
    const headerLink = fixture.nativeElement.querySelector('.smart-lists__results-head a') as HTMLAnchorElement;
    expect(headerLink.textContent).toContain('reading.smartLists.openInComics');
    expect(headerLink.getAttribute('href')).toContain('/comics/issues');
    expect(headerLink.getAttribute('href')).toContain('medium=manga');

    fixture.componentInstance['startEdit'](comicList);
    fixture.detectChanges();
    await tick();
    fixture.detectChanges();

    expect(fixture.componentInstance['formRuleKind']()).toBe('comics');
    expect(facetValues.libraries).toHaveBeenCalledWith('comics');
    expect(fixture.componentInstance['formLibraries']()).toEqual([
      { id: 'lib-comics', name: 'Комиксная библиотека', kind: 'comics' },
    ]);
    expect(fixture.nativeElement.textContent).toContain('reading.smartLists.comicRuleHint');

    fixture.componentInstance['onQueryChange']('Атака');
    await fixture.componentInstance['saveForm']();
    expect(store.update).toHaveBeenCalledWith(
      'list-comics',
      expect.objectContaining({
        rule: expect.objectContaining({
          kind: 'comics',
          query: 'Атака',
          comic: { mediums: ['manga'], publishers: ['Kodansha'] },
          libraryId: ['lib-comics'],
          sort: 'title',
          order: 'asc',
        }),
      }),
    );

    // Закрытая форма книжного списка сбрасывает вид формы обратно на книги.
    fixture.componentInstance['startCreate']();
    expect(fixture.componentInstance['formRuleKind']()).toBe('books');
  });
});
